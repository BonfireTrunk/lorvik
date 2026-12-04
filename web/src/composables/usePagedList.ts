import { computed, onMounted, ref, watch, type Ref, type WatchSource } from 'vue'
import { newestOnly } from '../lib/newest'
import type { Page } from '../lib/types'

const PAGE = 50

interface PagedListOptions {
  autoLoad?: boolean
  source?: WatchSource | WatchSource[]
}

/**
 * A keyset-paged list. `fetchPage` gets the page size and the cursor (unset for
 * the first page); `load()` replaces the list, `load(true)` appends the next page,
 * `reload()` rereads every page already shown, `remove()` takes one row away, and `clear()` empties it for another list.
 */
export function usePagedList<T extends { id: string }>(fetchPage: (limit: number, cursor?: string) => Promise<Page<T>>, options: PagedListOptions = {}) {
  const items = ref<T[]>([]) as Ref<T[]>
  const next = ref('')
  const remaining = ref(0)
  const loading = ref(true)
  const error = ref<unknown>(null)
  const hasMore = computed(() => next.value !== '' && remaining.value > 0)

  // A page answered after a newer load started belongs to a list no longer shown.
  const reads = newestOnly()

  function load(more = false): Promise<void> {
    return read(async () => {
      const page = await fetchPage(PAGE, more ? next.value : undefined)
      return { ...page, items: more ? [...items.value, ...page.items] : page.items }
    })
  }

  function reload(): Promise<void> {
    const shown = new Set(items.value.map((t) => t.id))
    // New rows push the shown ones down, so the list is read that much further.
    const wanted = (rows: T[]): number => {
      const end = rows.map((t) => shown.has(t.id)).lastIndexOf(true)
      return shown.size + rows.slice(0, end < 0 ? rows.length : end).filter((t) => !shown.has(t.id)).length
    }
    return read(async (live) => {
      let page = await fetchPage(PAGE)
      let rows = page.items
      while (live() && rows.length < wanted(rows) && page.next && page.remaining > 0) {
        page = await fetchPage(Math.min(PAGE, wanted(rows) - rows.length), page.next)
        rows = [...rows, ...page.items]
      }
      return { ...page, items: rows }
    })
  }

  // A read on its way may still hold the row, so it is dropped.
  function remove(id: string): void {
    reads.drop()
    loading.value = false
    items.value = items.value.filter((t) => t.id !== id)
  }

  function clear(): void {
    reads.drop()
    loading.value = false
    error.value = null
    items.value = []
    next.value = ''
    remaining.value = 0
  }

  async function read(pages: (live: () => boolean) => Promise<Page<T>>): Promise<void> {
    const live = reads.begin()
    loading.value = true
    try {
      const got = await pages(live)
      if (!live()) return
      items.value = got.items
      next.value = got.next ?? ''
      remaining.value = got.remaining
      error.value = null
    } catch (e) {
      if (live()) error.value = e
    } finally {
      if (live()) loading.value = false
    }
  }

  if (options.autoLoad) onMounted(() => void load())
  // A list that cannot be read under the new filter must not keep the old one's rows or its place for "load more".
  if (options.source) {
    watch(options.source, () => {
      clear()
      void load()
    })
  }

  return { items, remaining, loading, error, hasMore, load, reload, remove, clear }
}
