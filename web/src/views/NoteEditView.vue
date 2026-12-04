<script setup lang="ts">
import { computed, onMounted, ref } from 'vue'
import { useRouter } from 'vue-router'
import ErrorBanner from '../components/ErrorBanner.vue'
import LoadState from '../components/LoadState.vue'
import { useAction } from '../composables/useAction'
import { useProjectQuery } from '../composables/useProjectQuery'
import { ApiError, api } from '../lib/api'
import { sendOnModEnter } from '../lib/sendKey'
import type { Note, UpdateNote } from '../lib/types'
import IconArrowLeft from '~icons/lucide/arrow-left'
import MarkdownHint from '../components/MarkdownHint.vue'

type Field = 'title' | 'body'

const props = defineProps<{ noteKey: string }>()
const router = useRouter()

const project = useProjectQuery()
const note = ref<Note | null>(null)
const title = ref('')
const body = ref('')
const { busy, error, run } = useAction()

// What the form was last in step with: the version and the two fields as the server held them. Only a field that
// differs from it is sent, so a field this person did not touch cannot overwrite someone else's change to it.
const base = ref({ version: 0, title: '', body: '' })
// Fields the other person changed to something else than this person's own edit: both are shown and one is chosen.
const clashes = ref<{ field: Field; theirs: string }[]>([])
const conflicted = ref(false)

// A page-only note keeps its page, so an empty body is fine while it has one.
const hasText = computed(() => !!body.value.trim() || (note.value?.page_bytes ?? 0) > 0)
const canSubmit = computed(() => !busy.value && !!title.value.trim() && hasText.value && !clashes.value.length)

async function load(): Promise<void> {
  try {
    const n = await api.note(props.noteKey, project.value)
    note.value = n
    title.value = n.title
    body.value = n.body ?? ''
    base.value = { version: n.version, title: n.title, body: n.body ?? '' }
  } catch (e) {
    error.value = e
  }
}

// After a conflict: the fields this person did not touch take the other person's text, a field both changed is asked.
async function reconcile(): Promise<void> {
  const theirs = await api.note(props.noteKey, project.value)
  const was = base.value
  const mine: Record<Field, string> = { title: title.value, body: body.value }
  const now: Record<Field, string> = { title: theirs.title, body: theirs.body ?? '' }
  const asked: { field: Field; theirs: string }[] = []
  for (const f of ['title', 'body'] as const) {
    if (now[f] === was[f] || mine[f] === now[f]) continue
    if (mine[f] === was[f]) (f === 'title' ? title : body).value = now[f]
    else asked.push({ field: f, theirs: now[f] })
  }
  base.value = { version: theirs.version, title: now.title, body: now.body }
  note.value = theirs
  clashes.value = asked
  conflicted.value = true
}

function choose(field: Field, theirs: boolean): void {
  const c = clashes.value.find((x) => x.field === field)
  if (c && theirs) (field === 'title' ? title : body).value = c.theirs
  clashes.value = clashes.value.filter((x) => x.field !== field)
}

async function save(): Promise<void> {
  if (!note.value) return
  const n = note.value
  const was = base.value
  const patch: UpdateNote = { version: was.version }
  if (title.value !== was.title) patch.title = title.value
  if (body.value !== was.body) patch.body = body.value
  await run(
    async () => {
      await api.updateNote(n.id, undefined, patch)
      await router.push({ name: 'note', params: { noteKey: n.id } })
    },
    {
      onError: (e) => {
        if (e instanceof ApiError && e.isConflict) void reconcile().catch((re: unknown) => (error.value = re))
      },
    },
  )
}

const onKeydown = sendOnModEnter(() => canSubmit.value, () => void save())

onMounted(load)
</script>

<template>
  <form v-if="note" class="page-reading" @submit.prevent="save">
    <router-link class="lnk inline-flex items-center gap-1 text-sm" :to="{ name: 'note', params: { noteKey: note.id } }"
      ><IconArrowLeft class="h-3.5 w-3.5" />Cancel</router-link
    >
    <h1 class="page-title">Edit note <span class="font-mono text-sm text-muted">{{ note.slug }}</span></h1>
    <div>
      <label class="label" for="t">Title</label>
      <input id="t" v-model="title" class="field" maxlength="200" />
      <div v-for="c in clashes.filter((x) => x.field === 'title')" :key="c.field" class="panel mt-2 space-y-2 p-3">
        <p class="meta">Someone else changed the title to:</p>
        <p class="break-words">{{ c.theirs }}</p>
        <div class="flex gap-2">
          <button type="button" class="btn" @click="choose('title', false)">Keep mine</button>
          <button type="button" class="btn" @click="choose('title', true)">Use theirs</button>
        </div>
      </div>
    </div>
    <div>
      <label class="label" for="b">Body</label>
      <textarea id="b" v-model="body" class="field font-mono" rows="20" aria-describedby="b-hint" @keydown="onKeydown"></textarea>
      <MarkdownHint id="b-hint">Ctrl+Enter saves.</MarkdownHint>
      <div v-for="c in clashes.filter((x) => x.field === 'body')" :key="c.field" class="panel mt-2 space-y-2 p-3">
        <p class="meta">Someone else changed the body to:</p>
        <pre class="whitespace-pre-wrap break-words font-mono text-sm">{{ c.theirs }}</pre>
        <div class="flex gap-2">
          <button type="button" class="btn" @click="choose('body', false)">Keep mine</button>
          <button type="button" class="btn" @click="choose('body', true)">Use theirs</button>
        </div>
      </div>
    </div>
    <ErrorBanner :error="error" />
    <p v-if="conflicted" class="meta">
      Someone else saved v{{ base.version }} first. Your edits are kept, and so are their changes to what you did not edit{{ clashes.length ? '; choose between yours and theirs below' : '; save again' }}.
    </p>
    <button type="submit" class="btn btn-primary" :disabled="!canSubmit">Save (v{{ base.version }})</button>
  </form>
  <div v-else class="page-reading">
    <ErrorBanner :error="error" :retry="load" />
    <LoadState :loading="!error" />
  </div>
</template>
