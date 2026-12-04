/**
 * The address a sign-in returns to, from a `next` value. Only a path of this dashboard's own origin qualifies, after
 * the browser has resolved it (so `//host` and `/\host` do not); anything else is the home page.
 */
export function returnPath(raw: unknown): string {
  if (typeof raw !== 'string' || !raw.startsWith('/')) return '/'
  try {
    const url = new URL(raw, window.location.origin)
    return url.origin === window.location.origin ? url.pathname + url.search + url.hash : '/'
  } catch {
    return '/'
  }
}
