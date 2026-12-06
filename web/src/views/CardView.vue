<script setup lang="ts">
import { useRouter } from 'vue-router'
import CardDetail from '../components/card/CardDetail.vue'

const props = defineProps<{ slug: string; number: string }>()
const router = useRouter()

function moved(slug: string): void {
  void router.replace({ name: 'card', params: { slug, number: props.number } })
}
</script>

<template>
  <div class="page">
    <router-link class="lnk text-sm" :to="{ name: 'project', params: { slug } }">&larr; Board</router-link>
    <CardDetail :slug="slug" :number="number" @moved="moved" />
  </div>
</template>
