import { api } from './api'
import { TOKEN_KEY, auth, clearSession, setSession } from './auth'

/**
 * Follows a sign-in or sign-out made in another tab of this browser. A sign-out ends this tab's session too; a
 * different token is adopted, and the page reloads when it belongs to another account or org so that no view or cache
 * of the earlier one stays on screen.
 */
export function followOtherTabs(): void {
  window.addEventListener('storage', (e) => {
    if (e.storageArea !== window.localStorage || (e.key !== null && e.key !== TOKEN_KEY)) return
    const next = e.key === null ? '' : (e.newValue ?? '')
    if (next === auth.token) return
    if (!next) {
      clearSession()
      return
    }
    const known = auth.me
    if (!auth.token || !known) return
    auth.token = next
    void api.me().then(
      (me) => {
        if (me.actor.id === known.actor.id && me.org.id === known.org.id) setSession(auth.token, me)
        else window.location.reload()
      },
      () => {
        if (auth.token) window.location.reload()
      },
    )
  })
}
