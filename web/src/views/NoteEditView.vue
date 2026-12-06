<script setup lang="ts">
import { computed, nextTick, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import { useRouter } from 'vue-router'
import ErrorBanner from '../components/ErrorBanner.vue'
import LoadState from '../components/LoadState.vue'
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
const busy = ref(false)
const error = ref<unknown>(null)

// What the form was last in step with: the version and the two fields as the server held them. Only a field that
// differs from it is sent, so a field this person did not touch cannot overwrite someone else's change to it.
const base = ref({ version: 0, title: '', body: '' })
// Fields the other person changed to something else than this person's own edit: both are shown and one is chosen.
const clashes = ref<{ field: Field; theirs: string }[]>([])
const conflicted = ref(false)
// True from the conflict answer until the note has been read again: Save waits, so a second pass cannot undo the first.
const reconciling = ref(false)
const form = ref<HTMLFormElement | null>(null)
// One generation per note on screen. A load, a save and a conflict read keep the generation they began in and the id of
// their note, and change nothing (the form, the address, the error, the busy flags) once the page has moved on.
let generation = 0

// A page-only note keeps its page, so an empty body is fine while it has one.
const hasText = computed(() => !!body.value.trim() || (note.value?.page_bytes ?? 0) > 0)
const canSubmit = computed(() => !busy.value && !reconciling.value && !!title.value.trim() && hasText.value && !clashes.value.length)

async function load(): Promise<void> {
  const mine = ++generation
  try {
    const n = await api.note(props.noteKey, project.value)
    if (mine !== generation) return
    error.value = null
    note.value = n
    title.value = n.title
    body.value = n.body ?? ''
    base.value = { version: n.version, title: n.title, body: n.body ?? '' }
  } catch (e) {
    if (mine === generation) error.value = e
  }
}

// After a conflict: the fields this person did not touch take the other person's text, a field both changed is asked.
async function reconcile(started: number, id: string): Promise<void> {
  const theirs = await api.note(id)
  if (started !== generation) return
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
  // The button pressed is gone: focus goes to the next choice, or to Save.
  void nextTick(() => {
    const f = form.value
    if (!f) return
    const target =
      f.querySelector<HTMLElement>('[data-clash] button') ??
      (canSubmit.value ? f.querySelector<HTMLElement>('button[type=submit]') : f.querySelector<HTMLElement>(title.value.trim() ? '#b' : '#t'))
    target?.focus()
  })
}

async function save(): Promise<void> {
  if (!note.value || !canSubmit.value) return
  const n = note.value
  const was = base.value
  const patch: UpdateNote = { version: was.version }
  if (title.value !== was.title) patch.title = title.value
  if (body.value !== was.body) patch.body = body.value
  // Everything the person chose matches the note as it is: nothing to write.
  const changed = patch.title !== undefined || patch.body !== undefined
  const mine = generation
  busy.value = true
  error.value = null
  try {
    if (changed) await api.updateNote(n.id, undefined, patch)
    if (mine !== generation) return
    await router.push({ name: 'note', params: { noteKey: n.id } })
  } catch (e) {
    if (mine !== generation) return
    if (!(e instanceof ApiError && e.isConflict)) {
      error.value = e
    } else {
      // The choices and the line above Save say what happened; the server's version numbers would only confuse.
      reconciling.value = true
      void reconcile(mine, n.id)
        .catch((re: unknown) => {
          if (mine === generation) error.value = re
        })
        .finally(() => {
          if (mine === generation) reconciling.value = false
        })
    }
  } finally {
    if (mine === generation) busy.value = false
  }
}

const onKeydown = sendOnModEnter(() => canSubmit.value, () => void save())

onMounted(load)
onBeforeUnmount(() => generation++)
// The page is reused when history moves between two edit addresses.
watch(() => [props.noteKey, project.value], () => {
  generation++
  busy.value = false
  note.value = null
  clashes.value = []
  conflicted.value = false
  reconciling.value = false
  error.value = null
  void load()
})
</script>

<template>
  <form v-if="note" ref="form" class="page-reading" @submit.prevent="save">
    <router-link class="lnk inline-flex items-center gap-1 text-sm" :to="{ name: 'note', params: { noteKey: note.id } }"
      ><IconArrowLeft class="h-3.5 w-3.5" />Cancel</router-link
    >
    <h1 class="page-title">Edit note <span class="font-mono text-sm text-muted">{{ note.slug }}</span></h1>
    <div>
      <label class="label" for="t">Title</label>
      <input id="t" v-model="title" class="field" maxlength="200" :readonly="busy" />
      <div v-for="c in clashes.filter((x) => x.field === 'title')" :key="c.field" class="panel mt-2 space-y-2 p-3" data-clash>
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
      <textarea id="b" v-model="body" class="field font-mono" rows="20" aria-describedby="b-hint" :readonly="busy" @keydown="onKeydown"></textarea>
      <MarkdownHint id="b-hint">Ctrl+Enter saves.</MarkdownHint>
      <div v-for="c in clashes.filter((x) => x.field === 'body')" :key="c.field" class="panel mt-2 space-y-2 p-3" data-clash>
        <p class="meta">Someone else changed the body to:</p>
        <pre class="whitespace-pre-wrap break-words font-mono text-sm">{{ c.theirs }}</pre>
        <div class="flex gap-2">
          <button type="button" class="btn" @click="choose('body', false)">Keep mine</button>
          <button type="button" class="btn" @click="choose('body', true)">Use theirs</button>
        </div>
      </div>
    </div>
    <ErrorBanner :error="error" />
    <p v-if="conflicted" class="meta" role="status">
      Someone else saved v{{ base.version }} first. Your edits are kept, and so are their changes to what you did not edit{{ clashes.length ? '; choose between yours and theirs' : '; save again' }}.
    </p>
    <button type="submit" class="btn btn-primary" :disabled="!canSubmit">Save (v{{ base.version }})</button>
  </form>
  <div v-else class="page-reading">
    <ErrorBanner :error="error" :retry="load" />
    <LoadState :loading="!error" />
  </div>
</template>
