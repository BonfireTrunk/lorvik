import { computed, type ComputedRef } from 'vue'
import { useRoute, useRouter, type LocationQuery } from 'vue-router'
import { BARE_FLAG } from '../lib/panelLinks'

export interface CardPanelState {
  slug: ComputedRef<string>
  number: ComputedRef<number>
  open: (slug: string, number: number, replace?: boolean, bare?: boolean) => void
  close: () => void
}

/**
 * The query that opens card `n` of project `target` in a panel over a page
 * whose own project is `pageSlug` (none on Stories and Decisions): `card`,
 * plus `cardProject` unless the card is the page's own.
 */
export function panelQuery(current: LocationQuery, target: string, n: number, pageSlug?: string, bare = false): LocationQuery {
  const { cardProject: _, [BARE_FLAG]: __, ...rest } = current
  const query = { ...rest, card: String(n), ...(bare ? { [BARE_FLAG]: '1' } : {}) }
  return target === pageSlug ? query : { ...query, cardProject: target }
}

/**
 * The card panel's URL state: `?card=N`, plus `?cardProject=slug` when the card
 * is not in the page's own project. Pages without a project (Stories,
 * Decisions) pass no `pageSlug` and always carry `cardProject`. A page that
 * stays mounted while its project changes passes a getter, so the default
 * project is the one the route has now.
 */
export function useCardPanel(pageSlug?: string | (() => string | undefined)): CardPanelState {
  const route = useRoute()
  const router = useRouter()
  const page = (): string | undefined => (typeof pageSlug === 'function' ? pageSlug() : pageSlug)

  const number = computed(() => {
    const n = Number(route.query.card)
    return Number.isInteger(n) && n > 0 ? n : 0
  })
  const slug = computed(() => {
    const p = route.query.cardProject
    return typeof p === 'string' && p ? p : (page() ?? '')
  })

  function open(target: string, n: number, replace = false, bare = false): void {
    const to = { query: panelQuery(route.query, target, n, page(), bare) }
    void (replace ? router.replace(to) : router.push(to))
  }

  // Replace, not push: closing must not add an entry that Back would reopen.
  function close(): void {
    const { card: _card, cardProject: _project, [BARE_FLAG]: _bare, ...rest } = route.query
    void router.replace({ query: rest })
  }

  return {
    slug,
    number: computed(() => (slug.value ? number.value : 0)),
    open,
    close,
  }
}
