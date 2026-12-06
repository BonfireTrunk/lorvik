import { reactive } from 'vue'
import { clearActors, record } from './actors'
import { clearCardCache } from './cardCache'
import { resetInbox, useOrg } from './inbox'
import { returnPath } from './returnPath'
import { readStored, removeStored, storedKeys, writeStored } from './storage'
import type { Me } from './types'
import { resetWorking } from './working'

export const SESSION_KEY = 'lorvik.session'
// The key of the first dashboards, which held the token alone. It is not read: it is removed, so no secret stays behind.
removeStored('lorvik.token')

/**
 * The one stored session value: the token and whose it is, "<org id>/<actor id>", written together. A tab compares it
 * with its own to learn whether another tab signed in as someone else, without asking the server. A value that does
 * not parse counts as no value.
 */
interface StoredSession {
  token: string
  who: string
}

/** The stored session; null when there is none; undefined when storage cannot be read, which is not the same as none. */
function readSession(): StoredSession | null | undefined {
  let raw: string | null
  try {
    raw = window.localStorage.getItem(SESSION_KEY)
  } catch {
    return undefined
  }
  if (!raw) return null
  try {
    const v = JSON.parse(raw) as Partial<StoredSession>
    return typeof v.token === 'string' && v.token && typeof v.who === 'string' && v.who ? { token: v.token, who: v.who } : null
  } catch {
    return null
  }
}

// Storage that cannot be used (reads throw, or a write does not read back) leaves an in-memory session: the tab then
// neither follows other tabs nor takes an absent value for a sign-out.
function storageWorks(): boolean {
  try {
    const probe = 'lorvik.probe'
    window.localStorage.setItem(probe, '1')
    const ok = window.localStorage.getItem(probe) === '1'
    window.localStorage.removeItem(probe)
    return ok
  } catch {
    return false
  }
}

let persistent = storageWorks()

function writeSession(token: string, who: string): void {
  if (!persistent) return
  const raw = JSON.stringify({ token, who })
  writeStored(SESSION_KEY, raw)
  if (readSession()?.token !== token) persistent = false
}

const first = readSession()
/**
 * `session` counts sessions: it goes up when one starts or ends (setSession, endSession) and stays the same when the
 * token of the same owner is replaced. Whatever is done later with an answer, or goes on with several writes, takes
 * the number at the start and stops when it has changed.
 */
export const auth = reactive<{ token: string; who: string; session: number; me: Me | null }>({
  token: first?.token ?? '',
  who: first?.who ?? '',
  session: 0,
  me: null,
})

function whoOf(me: Me): string {
  return `${me.org.id}/${me.actor.id}`
}

// The storage key for a per-org setting of this browser; project slugs and the choices made on them are unique only inside an org.
// Empty while the org is not known (GET /me failed): a value kept then would sit where every org reads it.
function orgKey(name: string): string {
  const id = auth.me?.org.id
  return id ? `lorvik.${id}.${name}` : ''
}

/** A per-org setting of this browser, or '' when it is not set or the org is not known. */
export function readOrgStored(name: string): string {
  const key = orgKey(name)
  return key ? readStored(key) : ''
}

/** Keeps a per-org setting of this browser; dropped while the org is not known. */
export function writeOrgStored(name: string, value: string): void {
  const key = orgKey(name)
  if (key) writeStored(key, value)
}

const UNSCOPED = ['lorvik.project', 'lorvik.board.hidden']
const UNSCOPED_PREFIXES = ['lorvik.view.', 'lorvik.map.filters.']

/** Before orgs, these keys were shared by every org; the first org signed in to takes the values. */
function adoptUnscopedKeys(orgId: string): void {
  const old = [...UNSCOPED, ...UNSCOPED_PREFIXES.flatMap((p) => storedKeys(p))]
  for (const key of old) {
    const value = readStored(key)
    if (!value) continue
    const scoped = `lorvik.${orgId}.${key.slice('lorvik.'.length)}`
    if (!readStored(scoped)) writeStored(scoped, value)
    removeStored(key)
  }
}

function takeProfile(me: Me): void {
  adoptUnscopedKeys(me.org.id)
  auth.me = me
  auth.who = whoOf(me)
  useOrg(me.org.id)
  record({ users: me.user ? [me.user] : [], agents: me.agent ? [me.agent] : [] })
}

/** Signs in on purpose: this tab's session and the stored value become `token` and its owner. */
export function setSession(token: string, me: Me): void {
  auth.session++
  auth.token = token
  takeProfile(me)
  writeSession(token, auth.who)
}

/** The profile of the session numbered `session` was read; it is applied only if that session is still this tab's. */
export function adoptProfile(me: Me, session: number): void {
  if (session === auth.session) takeProfile(me)
}

const HANDOFF_COOKIE = 'lorvik_handoff'
// Over https the server names it __Host-, which only this exact host can set. The plain name is then
// ignored: a sibling subdomain could have planted it to sign the visitor in to its own account.
const HANDOFF_HOST_COOKIE = '__Host-' + HANDOFF_COOKIE

/** The token secret the GitHub callback left in the handoff cookie, or '' when there is none. */
export function parseHandoff(cookies: string, secure: boolean): string {
  const wanted = secure ? HANDOFF_HOST_COOKIE : HANDOFF_COOKIE
  for (const part of cookies.split(';')) {
    const [name, ...value] = part.trim().split('=')
    if (name === wanted) return decodeURIComponent(value.join('='))
  }
  return ''
}

/** Reads the handoff cookie and expires it. */
export function takeHandoff(): string {
  const secure = window.location.protocol === 'https:'
  const secret = parseHandoff(document.cookie, secure)
  if (secret)
    document.cookie = secure
      ? `${HANDOFF_HOST_COOKIE}=; Path=/; Max-Age=0; Secure; SameSite=Strict`
      : `${HANDOFF_COOKIE}=; Path=/login; Max-Age=0; SameSite=Strict`
  return secret
}

/** Ends this tab's session in memory. The stored value is shared with the other tabs and is left alone. */
export function endSession(): void {
  auth.session++
  auth.token = ''
  auth.who = ''
  auth.me = null
  resetInbox()
  resetWorking()
  clearActors()
  clearCardCache()
}

/** Signs out on purpose: ends this tab's session and forgets the stored value, which signs the other tabs out. */
export function clearSession(): void {
  endSession()
  removeStored(SESSION_KEY)
}

/** An account was deleted: its stored session goes, and this tab's session with it, but nobody else's. */
export function endSessionOf(who: string): void {
  if (readSession()?.who === who) removeStored(SESSION_KEY)
  if (auth.who === who) endSession()
}

let leaving = false

// Another account or org took the browser's session: nothing more is sent, and the page starts over, a tab on the
// sign-in page at the address it was asked to return to (replacing that history entry, which is obsolete now).
function leave(): void {
  if (leaving) return
  leaving = true
  if (window.location.pathname.startsWith('/login')) window.location.replace(returnPath(new URLSearchParams(window.location.search).get('next')))
  else window.location.reload()
}

/**
 * Compares the stored session with this tab's, in one synchronous step, and says whether this tab may send with its
 * token now. It runs right before every request or stream that uses the session token and on storage, visibility and
 * pageshow events, so an old token is never sent first and nothing is sent under another account.
 * - storage cannot be read: this tab's session stays in memory as it is;
 * - same token: fine;
 * - another token of the same owner (a rotation): taken up in memory, nothing is asked, nothing reloads;
 * - another owner: the page starts over and nothing is sent;
 * - nothing stored: another tab signed out, so this tab's session ends and nothing is sent.
 */
export function syncSession(): boolean {
  if (leaving) return false
  if (!persistent) return true
  const stored = readSession()
  if (stored === undefined) return true
  if (!stored) {
    if (!auth.token) return true
    endSession()
    return false
  }
  if (stored.token === auth.token) return true
  if (stored.who === auth.who) {
    auth.token = stored.token
    return true
  }
  leave()
  return false
}

/** A page restored from the back/forward cache comes back with the state it left; it compares afresh. */
export function resumeSession(): void {
  leaving = false
  syncSession()
}

/** The server replaced `sent` with `next`. It is stored only if the stored value still holds `sent`; else the tabs sort it out. */
export function tokenRotated(sent: string, next: string): void {
  const stored = persistent ? readSession() : undefined
  if (stored === undefined) {
    if (auth.token === sent) auth.token = next
    return
  }
  if (stored?.token === sent) {
    writeSession(next, stored.who)
    if (auth.token === sent) auth.token = next
  } else syncSession()
}

/** The server refused `sent`. It is forgotten only if the stored value still holds it; else the tabs sort it out. */
export function tokenRefused(sent: string): void {
  const stored = persistent ? readSession() : undefined
  if (stored === undefined) {
    if (auth.token === sent) endSession()
    return
  }
  if (stored?.token === sent) clearSession()
  else syncSession()
}
