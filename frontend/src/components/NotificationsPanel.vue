<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { uploadManager } from '../utils/UploadManager'
import { describeUploadError } from '../utils/uploadResults'

const props = defineProps<{
  notices: { level: string; title: string; description?: string }[]
}>()
const { state } = uploadManager
const page = ref(0)
const pageSize = 25
const pageCount = computed(() => Math.ceil(state.failures.length / pageSize))
const failures = computed(() => state.failures.slice(page.value * pageSize, (page.value + 1) * pageSize))
const count = computed(() => props.notices.length + state.failures.length + state.warnings.length)

watch(() => state.failures, () => { page.value = 0 })
</script>

<template>
  <details
    v-if="count"
    class="w-full shrink-0 border-b px-4 py-2"
    style="--wails-draggable: none"
  >
    <summary class="cursor-pointer text-sm font-medium">
      Notifications ({{ count }})
    </summary>
    <section
      aria-label="Notifications"
      class="mt-2 max-h-[28vh] space-y-3 overflow-y-auto text-xs"
    >
      <ul
        v-if="notices.length"
        class="space-y-2"
      >
        <li
          v-for="(notice, index) in notices"
          :key="index"
          class="break-words"
        >
          <strong :class="{ 'text-destructive': notice.level === 'error' }">{{ notice.title }}</strong>
          <p v-if="notice.description">
            {{ notice.description }}
          </p>
        </li>
      </ul>
      <ul
        v-if="state.warnings.length"
        class="space-y-2 text-amber-400"
      >
        <li
          v-for="(warning, index) in state.warnings.slice(0, 25)"
          :key="index"
          class="break-words"
        >
          {{ warning.Message }}
          <p
            v-for="path in warning.Paths"
            :key="path"
          >
            {{ path }}
          </p>
        </li>
        <li v-if="state.warnings.length > 25">
          See the JSON results for the full list of warnings.
        </li>
      </ul>
      <div v-if="state.failures.length">
        <h2 class="font-medium">
          Failed uploads ({{ state.failures.length }})
        </h2>
        <ul class="mt-1 space-y-2">
          <li
            v-for="(failure, index) in failures"
            :key="index"
            class="break-words"
          >
            <p
              v-for="path in failure.paths"
              :key="path"
              :title="path"
              class="font-medium"
            >
              {{ path.split(/[\\/]/).pop() }}
            </p>
            <p class="text-destructive">
              {{ describeUploadError(failure.message) }}
            </p>
          </li>
        </ul>
        <div
          v-if="pageCount > 1"
          class="mt-2 flex items-center justify-between"
        >
          <button
            type="button"
            class="underline disabled:opacity-50"
            :disabled="page === 0"
            @click="page--"
          >
            Previous
          </button>
          <span>{{ page + 1 }} / {{ pageCount }}</span>
          <button
            type="button"
            class="underline disabled:opacity-50"
            :disabled="page + 1 >= pageCount"
            @click="page++"
          >
            Next
          </button>
        </div>
      </div>
    </section>
  </details>
</template>
