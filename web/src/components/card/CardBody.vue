<script setup lang="ts">
import { api } from '../../lib/api'
import type { Card } from '../../lib/types'
import NoteBody from '../NoteBody.vue'
import PagedBody from '../PagedBody.vue'

const props = defineProps<{ card: Card }>()
const loadPage = () => api.cardPage(props.card.project, props.card.number)
</script>

<template>
  <PagedBody :page-bytes="card.page_bytes" :version="card.version" :has-text="!!card.body" :load="loadPage">
    <h2 class="sr-only">Body</h2>
    <NoteBody :text="card.body ?? ''" :project="card.project" />
  </PagedBody>
</template>
