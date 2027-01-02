<script setup lang="ts">
import { useI18n } from 'vue-i18n'

const { t } = useI18n()
const protocol = defineModel<string>({ default: '' })
const choices = ['', 'http', 'ws'] as const
</script>

<template>
  <div role="group" :aria-label="t('admin.ops.egress.protocol')" class="inline-flex gap-1 rounded-xl bg-gray-100 p-1 dark:bg-dark-900">
    <button
      v-for="value in choices" :key="value" type="button"
      :aria-pressed="protocol === value"
      class="rounded-lg px-2.5 py-1 text-xs font-medium transition-colors"
      :class="protocol === value ? 'bg-white text-teal-700 shadow-sm dark:bg-teal-500/10 dark:text-teal-300' : 'text-gray-500 hover:text-gray-800 dark:text-gray-400 dark:hover:text-white'"
      @click="protocol = value"
    >
      {{ value === 'ws' ? 'WebSocket' : value === 'http' ? 'HTTP' : t('admin.ops.egress.all') }}
    </button>
  </div>
</template>
