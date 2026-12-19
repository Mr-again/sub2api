<script setup lang="ts">
import { ref } from 'vue'
import { useI18n } from 'vue-i18n'
import OpsEgressReport from './OpsEgressReport.vue'

defineProps<{ params: Record<string, unknown>; refresh: number }>()
const emit = defineEmits<{ openLog: [id: number] }>()
const { t } = useI18n()
const drawer = ref<HTMLDialogElement>()
const selected = ref('')
function open(ip: string) {
  selected.value = ip
  drawer.value?.showModal()
}
function openLog(id: number) {
  drawer.value?.close()
  emit('openLog', id)
}
</script>

<template>
  <section id="ops-egress" class="min-w-0 scroll-mt-20 rounded-3xl bg-white p-5 shadow-sm ring-1 ring-gray-900/5 dark:bg-dark-800 dark:ring-dark-700">
    <h3 class="flex items-center gap-2 text-sm font-bold text-gray-900 dark:text-white">
      <span class="h-2 w-2 rounded-full bg-orange-500"></span>{{ t('admin.ops.egress.title') }}
    </h3>
    <p class="my-3 text-xs leading-relaxed text-gray-500 dark:text-gray-400">{{ t('admin.ops.egress.note') }}</p>
    <OpsEgressReport :params="params" :refresh="refresh" @select="open" />
    <dialog ref="drawer" class="m-0 ml-auto h-dvh max-h-none w-full max-w-3xl overflow-auto bg-white p-5 text-gray-900 backdrop:bg-black/40 dark:bg-dark-800 dark:text-white" aria-labelledby="egress-title" @close="selected = ''">
      <header class="mb-5 flex items-start justify-between gap-3">
        <div>
          <p class="mb-1 text-xs text-gray-500">{{ t('admin.ops.egress.ip') }} · {{ t('admin.ops.egress.probe') }}</p>
          <h3 id="egress-title" class="break-all font-mono text-lg font-bold">{{ selected === 'unknown' ? t('admin.ops.egress.unknown') : selected }}</h3>
        </div>
        <button class="rounded-lg border px-3 py-1 text-sm dark:border-dark-600" @click="drawer?.close()">{{ t('admin.ops.egress.close') }}</button>
      </header>
      <OpsEgressReport v-if="selected" :ip="selected" :params="params" :refresh="refresh" @open-log="openLog" />
    </dialog>
  </section>
</template>
