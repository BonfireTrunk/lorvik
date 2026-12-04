import { computed, ref, type Ref } from 'vue'
import type { HistoryQuery } from '../lib/types'

const PAGE = 50

/**
 * A newest-first comment or revision list, read a page at a time. These lists
 * carry no cursor or count, so one row more than a page is asked for: a full
 * page then knows whether older rows exist. `refresh()` rereads the newest page
 * and keeps the older rows already loaded, so an event does not fold the list
 * back to one page.
 */
export function useHistoryList<T>(fetch: (q: HistoryQuery) => Promise<T[]>, key: (t: T) => string) {
  const items = ref<T[]>([]) as Ref<T[]>
  // The before value of the next older page; empty when the oldest is loaded.
  const older = ref('')
  const refreshes = ref(0)
  const readingOlder = ref(false)
  const loading = computed(() => refreshes.value > 0 || readingOlder.value)
  // Each kind of read keeps its own error, so a refresh that works does not hide an older page that failed.
  const newestError = ref<unknown>(null)
  const olderError = ref<unknown>(null)
  const error = computed(() => newestError.value ?? olderError.value)
  const olderFailed = computed(() => !newestError.value && !!olderError.value)
  // Counts resets: a read answered after one belongs to a list no longer shown.
  let current = 0

  async function page(before?: string): Promise<{ rows: T[]; next: string }> {
    const got = await fetch({ before, limit: PAGE + 1 })
    const rows = got.length > PAGE ? got.slice(0, PAGE) : got
    return { rows, next: got.length > PAGE ? key(rows[rows.length - 1]!) : '' }
  }

  async function refresh(): Promise<void> {
    const mine = current
    refreshes.value++
    try {
      const { rows, next } = await page()
      if (mine !== current) return
      const seam = next ? items.value.findIndex((t) => key(t) === next) : -1
      if (seam >= 0) {
        items.value = [...rows, ...items.value.slice(seam + 1)]
      } else {
        items.value = rows
        older.value = next
        olderError.value = null
      }
      newestError.value = null
    } catch (e) {
      if (mine === current) newestError.value = e
    } finally {
      if (mine === current) refreshes.value--
    }
  }

  // One at a time: a second call for the same page would append its rows twice. A refresh that starts the list over
  // moves `older`, and the page asked for before it no longer follows the rows shown.
  async function loadOlder(): Promise<void> {
    if (readingOlder.value) return
    const mine = current
    const from = older.value
    const stale = (): boolean => mine !== current || from !== older.value
    readingOlder.value = true
    try {
      const { rows, next } = await page(from)
      if (stale()) return
      items.value = [...items.value, ...rows]
      older.value = next
      olderError.value = null
    } catch (e) {
      if (!stale()) olderError.value = e
    } finally {
      if (mine === current) readingOlder.value = false
    }
  }

  function reset(): void {
    current++
    items.value = []
    older.value = ''
    refreshes.value = 0
    readingOlder.value = false
    newestError.value = null
    olderError.value = null
  }

  return { items, loading, error, olderFailed, hasOlder: computed(() => older.value !== ''), refresh, loadOlder, reset }
}
