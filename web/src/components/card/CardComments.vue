<script setup lang="ts">
import { onMounted, ref, watch } from 'vue'
import { useAction, useCanSubmit } from '../../composables/useAction'
import { useEventRefresh } from '../../composables/useEventRefresh'
import { useHistoryList } from '../../composables/useHistoryList'
import { api } from '../../lib/api'
import { canIn } from '../../lib/roles'
import { sendOnModEnter } from '../../lib/sendKey'
import type { Comment } from '../../lib/types'
import ActorName from '../ActorName.vue'
import ErrorBanner from '../ErrorBanner.vue'
import LoadMore from '../LoadMore.vue'
import LoadState from '../LoadState.vue'
import NoteBody from '../NoteBody.vue'
import TimeAgo from '../TimeAgo.vue'
import MarkdownHint from '../MarkdownHint.vue'

const props = defineProps<{ slug: string; number: number }>()

const text = ref('')
const { busy, error, run } = useAction()
const canSubmit = useCanSubmit(busy, text)
const list = useHistoryList(
  (q) => api.comments(props.slug, props.number, q),
  (c: Comment) => c.id,
)
const { items, loading, error: loadError, hasOlder } = list
// Which read ran last, so its error shows where the reader is: above the list, or at Load more.
const readOlder = ref(false)

function load(): Promise<void> {
  readOlder.value = false
  return list.refresh()
}

function loadOlder(): Promise<void> {
  readOlder.value = true
  return list.loadOlder()
}

async function post(): Promise<void> {
  await run(async () => {
    await api.createComment(props.slug, props.number, text.value.trim())
    text.value = ''
    await load()
  })
}

const onKeydown = sendOnModEnter(() => canSubmit.value, () => void post())

// Any event about this card (card.comment and the rest) reloads the thread.
// Only `items` is replaced, so a draft in the textarea is untouched.
useEventRefresh({
  slug: () => props.slug,
  source: () => [props.slug, props.number],
  match: (e) => e.subject.type === 'card' && e.subject.number === props.number,
  reload: () => void load(),
  delay: 250,
})

onMounted(load)
watch(
  () => [props.slug, props.number],
  () => {
    list.reset()
    void load()
  },
)
</script>

<template>
  <section>
    <h2 class="h2">Comments</h2>
    <div class="space-y-2">
      <form v-if="canIn(slug, 'member')" class="space-y-2 pb-2" @submit.prevent="post">
        <label class="label" :for="`comment-${number}`">Add a comment</label>
        <textarea :id="`comment-${number}`" v-model="text" class="field" rows="3" :aria-describedby="`comment-${number}-hint`" @keydown="onKeydown"></textarea>
        <MarkdownHint :id="`comment-${number}-hint`">Ctrl+Enter posts.</MarkdownHint>
        <button type="submit" class="btn" :disabled="!canSubmit">Post</button>
      </form>
      <ErrorBanner :error="error" />
      <ErrorBanner v-if="!readOlder" :error="loadError" :retry="load" />
      <div v-if="items.length" class="list">
        <div v-for="h in items" :key="h.id" class="py-3">
          <p class="mb-1 flex gap-3 text-xs">
            <span class="font-medium"><ActorName :who="h.actor" /></span>
            <TimeAgo class="text-muted" :at="h.created_at" />
          </p>
          <NoteBody :text="h.body" :project="slug" />
        </div>
      </div>
      <LoadMore :has-more="hasOlder" :loading="loading" @load="loadOlder()" />
      <LoadState :loading="false" :empty="!items.length && !error && !loadError" empty-text="No comments yet." />
      <ErrorBanner v-if="readOlder" :error="loadError" :retry="loadOlder" />
    </div>
  </section>
</template>
