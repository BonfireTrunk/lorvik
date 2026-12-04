<script setup lang="ts">
import { computed, onMounted, ref, watch } from 'vue'
import CardLink from '../components/card/CardLink.vue'
import CardPanel from '../components/card/CardPanel.vue'
import ErrorBanner from '../components/ErrorBanner.vue'
import LoadMore from '../components/LoadMore.vue'
import LoadState from '../components/LoadState.vue'
import ScopeSelect from '../components/ScopeSelect.vue'
import StatusBadge from '../components/StatusBadge.vue'
import TimeAgo from '../components/TimeAgo.vue'
import { useAction } from '../composables/useAction'
import { useCardPanel } from '../composables/useCardPanel'
import { useEventRefresh } from '../composables/useEventRefresh'
import FoldFields from '../components/card/FoldFields.vue'
import { foldBody, useFoldForm } from '../composables/useFoldForm'
import { usePagedList } from '../composables/usePagedList'
import { api } from '../lib/api'
import { auth } from '../lib/auth'
import { isClosed } from '../lib/cards'
import { useListScope } from '../composables/useListScope'
import { projects } from '../lib/projects'
import { canIn } from '../lib/roles'
import type { CardBrief } from '../lib/types'

type StateFilter = 'open' | 'done' | 'dropped' | 'all'

const STATES: { value: StateFilter; label: string }[] = [
  { value: 'open', label: 'Open' },
  { value: 'done', label: 'Done' },
  { value: 'dropped', label: 'Dropped' },
  { value: 'all', label: 'All' },
]

const panel = useCardPanel()
const state = ref<StateFilter>('open')
const scope = useListScope()

const { items, remaining, loading, error, hasMore, load } = usePagedList((limit, cursor) =>
  api.allCards({
    kind: 'story',
    project: scope.value === 'project' ? projects.current : 'all',
    open: state.value === 'open' || undefined,
    status: state.value === 'done' || state.value === 'dropped' ? state.value : undefined,
    limit,
    cursor,
  }),
  { autoLoad: true, source: [state, scope, () => projects.current] },
)

function open(c: CardBrief): void {
  panel.open(c.project ?? '', c.number)
}

function foldLabel(c: CardBrief): string {
  if (c.fold) return c.fold.into ? `folded into ${c.fold.into}` : 'folded, no contract change'
  return isClosed(c.status) ? 'not folded' : ''
}

const picked = ref<number[]>([])
const { fields: foldFields, reset: resetFold } = useFoldForm(() => false)
const { busy, error: foldError, run } = useAction()
const {
  items: unfolded,
  remaining: unfoldedRemaining,
  loading: unfoldedLoading,
  error: unfoldedError,
  hasMore: unfoldedHasMore,
  load: loadUnfolded,
  reload: reloadUnfolded,
  remove: removeUnfolded,
  clear: clearUnfolded,
} = usePagedList((limit, cursor) => {
  const slug = scope.value === 'project' ? projects.current : ''
  return slug ? api.unfolded(slug, limit, cursor) : Promise.resolve({ items: [], remaining: 0 })
})

const chosen = computed(() => unfolded.value.filter((c) => picked.value.includes(c.number)).map((c) => c.number))
const allPicked = computed({
  get: () => unfolded.value.length > 0 && chosen.value.length === unfolded.value.length,
  set: (on: boolean) => (picked.value = on ? unfolded.value.map((c) => c.number) : []),
})

// The unfolded list carries no version, so each card is read first. A folded card leaves the list at once, so a retry
// after a failure starts at the one that failed. Numbers repeat across projects: after a switch the rows are another's.
async function foldPicked(): Promise<void> {
  const slug = projects.current
  const f = foldBody(foldFields.value)
  if (!f) return
  const here = (): boolean => projects.current === slug && scope.value === 'project'
  // The slug and numbers belong to this session: after a sign-out and another sign-in nothing more is read or written.
  const session = auth.session
  const ok = await run(async () => {
    for (const n of chosen.value) {
      if (auth.session !== session) return
      const full = await api.card(slug, n)
      if (auth.session !== session) return
      await api.foldCard(slug, n, { version: full.version, ...f })
      if (!here()) continue
      removeUnfolded(full.id)
      picked.value = picked.value.filter((p) => p !== n)
    }
  })
  if (!here() || auth.session !== session) return
  if (ok) resetFold()
  await reloadUnfolded()
}

onMounted(() => void loadUnfolded())
watch([scope, () => projects.current], () => {
  picked.value = []
  resetFold()
  clearUnfolded()
  void loadUnfolded()
})
useEventRefresh({
  slug: () => '',
  source: () => [],
  match: (e) => e.type.startsWith('card.'),
  reload: () => {
    void load()
    void reloadUnfolded()
  },
  delay: 400,
})
</script>

<template>
  <div class="page">
    <h1 class="page-title">Stories</h1>
    <p class="meta">Requirement stories, each with the state it is in and whether its work is folded into the contract.</p>
    <div class="toolbar">
      <ScopeSelect v-model="scope" />
      <div class="cells" role="group" aria-label="State">
        <button
          v-for="o in STATES"
          :key="o.value"
          type="button"
          class="cell"
          :aria-pressed="state === o.value"
          @click="state = o.value"
        >
          {{ o.label }}
        </button>
      </div>
    </div>
    <ErrorBanner :error="error" :retry="() => load()" />
    <LoadState :loading="loading && !items.length" :empty="!loading && !items.length && !error" empty-text="No stories here." />
    <ul v-if="items.length" class="list">
      <li v-for="c in items" :key="c.id">
        <CardLink :slug="c.project ?? ''" :number="c.number" class="list-row flex-wrap" @open="open(c)">
          <span class="ident w-10 shrink-0">#{{ c.number }}</span>
          <span class="min-w-0 flex-1 basis-48 truncate font-medium">{{ c.title }}</span>
          <span v-if="c.lane" class="badge font-mono" title="Lane">{{ c.lane }}</span>
          <span class="meta w-40 truncate">{{ foldLabel(c) }}</span>
          <span class="meta w-24 truncate font-mono">{{ c.project }}</span>
          <TimeAgo class="meta w-16 text-right" :at="c.updated_at" />
          <span class="w-20 shrink-0"><StatusBadge :status="c.status" /></span>
        </CardLink>
      </li>
    </ul>
    <LoadMore :has-more="hasMore" :loading="loading" :remaining="remaining" @load="load(true)" />

    <p v-if="scope === 'all'" class="meta">Pick a project in the switcher to see its unfolded work.</p>
    <section v-else class="space-y-2" aria-label="Unfolded">
      <h2 class="h2">Unfolded in {{ projects.current }}</h2>
      <p class="meta">Finished cards with no story and no fold. Tick the ones that belong to the same requirements document, or that changed none, and fold them together.</p>
      <ErrorBanner :error="unfoldedError" :retry="loadUnfolded" />
      <ErrorBanner :error="foldError" />
      <LoadState :loading="unfoldedLoading && !unfolded.length" :empty="!unfolded.length && !unfoldedError" empty-text="Nothing waiting to be folded." />
      <form v-if="unfolded.length && canIn(projects.current, 'member')" class="flex flex-wrap items-end gap-x-4 gap-y-2 px-1 py-2" @submit.prevent="foldPicked">
        <fieldset class="contents" :disabled="busy">
          <label class="flex h-8 items-center gap-3 text-sm"><input v-model="allPicked" type="checkbox" :indeterminate="chosen.length > 0 && !allPicked" /> All shown</label>
          <FoldFields v-model="foldFields" id-prefix="unfolded" inline />
        </fieldset>
        <button type="submit" class="btn" :disabled="busy || !chosen.length || !foldBody(foldFields)">Fold {{ chosen.length || '' }} {{ chosen.length === 1 ? 'card' : 'cards' }}</button>
      </form>
      <ul v-if="unfolded.length" class="list">
        <li v-for="c in unfolded" :key="c.id" class="list-row">
          <input v-if="canIn(projects.current, 'member')" v-model="picked" type="checkbox" class="self-center" :value="c.number" :disabled="busy" :aria-label="`Select #${c.number}`" />
          <span class="ident w-10 shrink-0">#{{ c.number }}</span>
          <router-link class="lnk min-w-0 flex-1 basis-48 truncate font-medium" :to="{ name: 'card', params: { slug: projects.current, number: c.number } }">{{ c.title }}</router-link>
          <TimeAgo v-if="c.closed_at" class="meta shrink-0" :at="c.closed_at" />
        </li>
      </ul>
      <LoadMore :has-more="unfoldedHasMore" :loading="unfoldedLoading" :remaining="unfoldedRemaining" @load="loadUnfolded(true)" />
    </section>
    <CardPanel v-if="panel.number.value" :slug="panel.slug.value" :number="panel.number.value" @close="panel.close()" />
  </div>
</template>
