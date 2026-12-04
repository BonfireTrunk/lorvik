import { TOKEN_KEY, syncSession } from './auth'

/** Follows a sign-in, a rotation or a sign-out made in another tab: the stored session is compared on each event. */
export function followOtherTabs(): void {
  window.addEventListener('storage', (e) => {
    if (e.storageArea === window.localStorage && (e.key === null || e.key === TOKEN_KEY)) syncSession()
  })
  document.addEventListener('visibilitychange', () => {
    if (document.visibilityState === 'visible') syncSession()
  })
  window.addEventListener('pageshow', (e) => {
    if (e.persisted) syncSession()
  })
}
