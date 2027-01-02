<script setup lang="ts">
import OpsProtocolFilter from './OpsProtocolFilter.vue'
import { nextTick, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import OpsEgressReport from './OpsEgressReport.vue'
import OpsErrorDetailModal from './OpsErrorDetailModal.vue'

defineProps<{ params: Record<string, unknown>; refresh: number }>()
const { t } = useI18n()
const protocol = defineModel<string>('protocol', { default: '' })
const drawer = ref<HTMLDialogElement>()
const selected = ref('')
const logId = ref<number | null>(null)
let logButton: HTMLElement | null = null
let listScrollTop = 0
function open(ip: string) {
  selected.value = ip
  drawer.value?.showModal()
}
function openLog(id: number) {
  logButton = document.activeElement instanceof HTMLElement ? document.activeElement : null
  listScrollTop = drawer.value?.scrollTop ?? 0
  logId.value = id
  drawer.value?.close()
}
async function returnToLogs() {
  logId.value = null
  await nextTick()
  drawer.value?.showModal()
  logButton?.focus({ preventScroll: true })
  if (drawer.value) drawer.value.scrollTop = listScrollTop
  logButton = null
}
function closeDrawer() {
  drawer.value?.close()
  selected.value = ''
}
</script>

<template>
  <section id="ops-egress" class="min-w-0 scroll-mt-20 rounded-3xl bg-white p-5 shadow-sm ring-1 ring-gray-900/5 dark:bg-dark-800 dark:ring-dark-700">
    <div class="flex flex-wrap items-center justify-between gap-2">
      <h3 class="flex items-center gap-2 text-sm font-bold text-gray-900 dark:text-white">
        <span class="h-2 w-2 rounded-full bg-orange-500"></span>{{ t('admin.ops.egress.title') }}
      </h3>
      <OpsProtocolFilter v-model="protocol" />
    </div>
    <p class="my-3 text-xs leading-relaxed text-gray-500 dark:text-gray-400">{{ t('admin.ops.egress.note') }}</p>
    <OpsEgressReport :params="params" :refresh="refresh" @select="open" />
    <dialog ref="drawer" class="m-0 ml-auto h-dvh max-h-none w-full max-w-3xl overflow-auto bg-white p-5 text-gray-900 backdrop:bg-black/40 dark:bg-dark-800 dark:text-white" aria-labelledby="egress-title" @cancel.prevent="closeDrawer">
      <header class="mb-5 flex items-start justify-between gap-3">
        <div>
          <p class="mb-1 text-xs text-gray-500">{{ t('admin.ops.egress.ip') }} · {{ t('admin.ops.egress.probe') }}</p>
          <h3 id="egress-title" class="break-all font-mono text-lg font-bold">{{ selected === 'unknown' ? t('admin.ops.egress.unknown') : selected }}</h3>
        </div>
        <button class="rounded-lg border px-3 py-1 text-sm dark:border-dark-600" @click="closeDrawer">{{ t('admin.ops.egress.close') }}</button>
      </header>
      <OpsEgressReport v-if="selected" :ip="selected" :params="params" :refresh="refresh" @open-log="openLog" />
    </dialog>
    <OpsErrorDetailModal v-if="logId !== null" :show="true" :error-id="logId" error-type="upstream" back-to-list @update:show="returnToLogs" />
  </section>
</template>
