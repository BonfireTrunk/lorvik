/**
 * Drops answers that arrive after the thing they were asked for has changed. `begin()` starts a read that supersedes
 * every earlier one and returns a check that stays true only while it is the newest; `drop()` makes every read on its
 * way stale (the scope changed or the view was left); `now()` is a check for a read that supersedes nothing.
 */
export function newestOnly() {
  let n = 0
  const check = (mine: number) => (): boolean => mine === n
  return {
    begin: (): (() => boolean) => check(++n),
    drop: (): void => void n++,
    now: (): (() => boolean) => check(n),
  }
}
