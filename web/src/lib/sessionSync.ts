import { ApiError, api } from './api'
import { TOKEN_KEY, auth, endSession, setSession, tokenGate } from './auth'
import { readStored, writeStored } from './storage'
import { router } from '../router'

let latest = 0
let retryLater = false

/**
 * Brings this tab in line with the token the browser holds, which another tab may have changed. This tab keeps its own
 * token and screens until the stored one has been identified with `GET /me`, then the stored value is read again: when
 * it moved meanwhile the check starts over. The same person and org adopt it quietly; anything else, a tab that was
 * signed out or still loading its profile included, reloads so that the route guard takes the new session in.
 */
async function follow(): Promise<void> {
  const mine = ++latest
  retryLater = false
  const stored = readStored(TOKEN_KEY)
  if (stored === auth.token) return
  if (!stored) {
    endSession()
    return
  }
  let found
  try {
    found = await api.signIn(stored)
  } catch (e) {
    // A 401 says the stored token is not usable; nothing changes. Any other failure is tried again later.
    if (!(e instanceof ApiError && e.status === 401)) retryLater = true
    return
  }
  if (mine !== latest) return
  if (readStored(TOKEN_KEY) !== stored) return void follow()
  const known = auth.me
  if (known && auth.token && found.me.actor.id === known.actor.id && found.me.org.id === known.org.id) {
    setSession(found.token, found.me)
    return
  }
  // The probe may have rotated the token: keep the one the server will accept.
  if (found.token !== stored) writeStored(TOKEN_KEY, found.token)
  const here = router.currentRoute.value
  if (here.name === 'login') {
    const next = here.query.next
    window.location.assign(typeof next === 'string' && next.startsWith('/') ? next : '/')
  } else window.location.reload()
}

/** A tab that wakes up checks before it sends anything: its requests wait only while the stored token differs. */
function wake(): void {
  if (readStored(TOKEN_KEY) === auth.token || tokenGate.pending) return
  const p = follow().finally(() => {
    if (tokenGate.pending === p) tokenGate.pending = null
  })
  tokenGate.pending = p
}

/** Follows a sign-in or sign-out made in another tab of this browser. */
export function followOtherTabs(): void {
  window.addEventListener('storage', (e) => {
    if (e.storageArea === window.localStorage && (e.key === null || e.key === TOKEN_KEY)) void follow()
  })
  document.addEventListener('visibilitychange', () => {
    if (document.visibilityState !== 'visible') return
    if (retryLater) void follow()
    else wake()
  })
  window.addEventListener('pageshow', (e) => {
    if (e.persisted) wake()
  })
}
