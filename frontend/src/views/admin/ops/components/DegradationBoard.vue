<template>
  <div v-if="board?.enabled" class="space-y-4">
    <nav class="tabs w-fit" :aria-label="t('admin.ops.title')">
      <button type="button" class="tab" :class="{ 'tab-active': !active }" :aria-pressed="!active" @click="select(false)">
        {{ t('admin.ops.overview') }}
      </button>
      <button type="button" class="tab" :class="{ 'tab-active': active }" :aria-pressed="active" @click="select(true)">
        {{ label('title') }}
        <span v-if="blocked" class="badge badge-danger ml-1">{{ blocked }}</span>
      </button>
    </nav>
    <div v-for="alert in board.alerts" :key="alert.group" role="alert"
         class="rounded-xl border p-3 text-sm"
         :class="alert.critical
           ? 'border-red-300 bg-red-50 text-red-800 dark:border-red-800 dark:bg-red-950/30 dark:text-red-300'
           : 'border-amber-300 bg-amber-50 text-amber-800 dark:border-amber-800 dark:bg-amber-950/30 dark:text-amber-300'">
      {{ t('admin.settings.degradation.' + (alert.blocked === alert.total ? 'allIsolated' : alert.critical ? 'critical' : 'alert'), { ...alert }) }}
    </div>
    <section v-if="active" class="space-y-4">
      <div class="grid grid-cols-2 gap-3 sm:grid-cols-3 xl:grid-cols-6">
        <div v-for="[key,value] in summary" :key="key" class="card p-4">
          <p class="text-xs text-gray-500 dark:text-gray-400">{{ label(key) }}</p>
          <p class="mt-1 text-2xl font-semibold tabular-nums" :class="tone(key)">{{ value }}</p>
        </div>
      </div>
      <div class="card overflow-hidden">
        <div class="grid grid-cols-[1fr_1fr_auto] items-center gap-3 p-4 md:flex">
          <div class="col-span-3 min-w-0 md:w-60">
            <SearchInput v-model="search" :placeholder="label('search')" />
          </div>
          <Select v-model="group" :options="groupOptions" class="min-w-0 md:w-40" :aria-label="label('groups')" />
          <Select v-model="filter" :options="statusOptions" class="min-w-0 md:w-40" :aria-label="label('statuses')" />
          <button type="button" class="btn btn-secondary !px-3 md:ml-auto" :disabled="loading"
                  :aria-label="t('common.refresh')" :title="t('common.refresh')" @click="refresh">
            <Icon name="refresh" size="md" :class="{ 'animate-spin': loading }" />
          </button>
        </div>
        <div class="overflow-x-auto">
          <table class="table monitor-table whitespace-nowrap text-left">
            <thead>
              <tr>
                <th v-for="key in ['account','status','signals','last','results','tokens','next','actions']" :key="key">{{ label(key) }}</th>
              </tr>
            </thead>
            <tbody>
              <tr v-for="a in rows" :key="a.id">
                <td>
                  <button class="font-medium text-gray-900 hover:text-primary-600 dark:text-white dark:hover:text-primary-400" type="button" @click="details(a)">{{ a.name }}</button>
                  <p class="text-xs text-gray-500 dark:text-dark-400">#{{ a.id }}</p>
                </td>
                <td>
                  <span class="badge" :class="badge(status(a))">{{ label(status(a)) }}</span>
                  <p v-if="a.state.blocked && !['bad','unavailable'].includes(status(a))" class="mt-1 text-xs text-red-500">{{ label('blocked') }}</p>
                </td>
                <td :data-label="label('signals')" class="tabular-nums">{{ a.counts.join(' / ') }}</td>
                <td :data-label="label('last')">{{ date(a.state.last?.at) }}</td>
                <td :data-label="label('results')">{{ results(a.state.last) }}</td>
                <td :data-label="label('tokens')" class="tabular-nums">{{ a.state.last?.runs?.map(r => r.reasoning_tokens ?? '—').join(' / ') || '—' }}</td>
                <td :data-label="label('next')">{{ next(a) }}</td>
                <td>
                  <div class="flex flex-wrap items-center gap-1">
                    <button type="button" class="btn btn-ghost btn-sm" @click="details(a)">{{ label('history') }}</button>
                    <button v-if="a.supported" type="button" class="btn btn-ghost btn-sm text-primary-600 dark:text-primary-400"
                            :disabled="!!a.state.pending || busy" @click="action(a,'check')">{{ label('check') }}</button>
                    <button v-if="a.state.blocked" type="button" class="btn btn-ghost btn-sm text-red-500"
                            :disabled="!!a.state.lease_until || busy" @click="releaseId = a.id">{{ label('release') }}</button>
                  </div>
                </td>
              </tr>
            </tbody>
          </table>
          <p v-if="!rows.length" class="p-8 text-center text-gray-500">{{ label('empty') }}</p>
        </div>
        <p class="border-t border-gray-100 p-4 text-xs text-gray-500 dark:border-dark-700 dark:text-gray-400">{{ label('hint') }}</p>
      </div>
      <ConfirmDialog :show="!!releaseTarget" :title="label('release')" :message="(releaseTarget?.name || '') + ' · ' + label('confirm')"
                     :confirm-text="label('release')" danger @cancel="releaseId = 0" @confirm="confirmRelease" />
      <BaseDialog :show="!!selected" :title="selected?.name || ''" width="wide" @close="selectedId = 0">
        <div v-if="selected" class="space-y-4 text-sm">
          <div class="flex flex-wrap gap-3">
            <strong :class="tone(status(selected))">{{ label(status(selected)) }}</strong>
            <span v-if="selected.state.since">{{ label('since') }} {{ date(selected.state.since) }}</span>
            <span>{{ label('next') }} {{ next(selected) }}</span>
          </div>
          <p v-if="selected.state.unavailable">{{ label('unavailableHint') }}</p>
          <p v-if="selected.state.retry_at">{{ label('retryHint') }}</p>
          <div v-for="d in history" :key="d.at" class="rounded-xl border border-gray-200 p-3 dark:border-dark-600">
            <div class="flex flex-wrap justify-between gap-2 font-semibold">
              <span>{{ date(d.at) }} · {{ label(d.reason) }}</span>
              <span :class="tone(d.result)">{{ label(d.result) }}</span>
            </div>
            <p v-if="d.model" class="my-2 text-xs text-gray-500 dark:text-gray-400">
              {{ d.model }} · {{ d.effort }} · {{ label('signals') }} {{ d.counts.join(' / ') }}
            </p>
            <p v-if="d.error">{{ /^\d{3}$/.test(d.error) ? 'HTTP ' + d.error : label(d.error) }}</p>
            <p v-for="r in d.runs" :key="r.run" class="py-1 tabular-nums">
              #{{ r.run }} {{ r.correct ? '✓ OK' : '✗ Bad' }} · {{ label('inOut') }} {{ r.input_tokens }}/{{ r.output_tokens }}
              · {{ label('tokens') }} {{ r.reasoning_tokens ?? '—' }} · {{ (r.duration_ms/1000).toFixed(1) }}s
            </p>
          </div>
          <p v-if="!history.length">{{ label('empty') }}</p>
        </div>
      </BaseDialog>
    </section>
  </div>
  <p v-if="failed && board?.enabled" class="text-red-500">{{ label('failure') }}</p>
</template>
<script setup lang="ts">
import { ref, computed, onMounted, onUnmounted } from 'vue'
import { useI18n } from 'vue-i18n'
import { useAppStore } from '@/stores'
import Select from '@/components/common/Select.vue'
import SearchInput from '@/components/common/SearchInput.vue'
import ConfirmDialog from '@/components/common/ConfirmDialog.vue'
import Icon from '@/components/icons/Icon.vue'
import BaseDialog from '@/components/common/BaseDialog.vue'
import { degradationAPI, type MonitorBoard, type MonitorAccount, type MonitorCheck } from '@/api/admin/degradation'

const emit = defineEmits<{ (e:'toggle', active:boolean): void }>()
const { t } = useI18n()
const label = (key: string) => t('admin.settings.degradation.' + key)
const app = useAppStore()
const active = ref(false)
const loading = ref(false)
const busy = ref(false)
const failed = ref(false)
const filter = ref('')
const search = ref('')
const group = ref('')
const selectedId = ref(0)
const board = ref<MonitorBoard>()
const history = ref<MonitorCheck[]>([])
const accounts = computed(() => board.value?.accounts ?? [])
const selected = computed(() => accounts.value.find(a => a.id === selectedId.value))
const groups = computed(() => [...new Set(accounts.value.flatMap(a => a.groups))].sort())
const statuses = ['unavailable','bad','error','rechecking','quota','running','queued','unchecked','ok','released','unsupported']
const groupOptions = computed(() => [
  { value: '', label: label('groups') },
  ...groups.value.map(value => ({ value, label: value }))
])
const statusOptions = computed(() => [
  { value: '', label: label('statuses') },
  ...statuses.map(value => ({ value, label: label(value) }))
])
const releaseId = ref(0)
const releaseTarget = computed(() => accounts.value.find(a => a.id === releaseId.value && a.state.blocked))
function confirmRelease() {
  const target = releaseTarget.value
  releaseId.value = 0
  if (target) void action(target, 'release')
}
function badge(key: string) {
  if (['bad', 'unavailable'].includes(key)) return 'badge-danger'
  if (['ok', 'released'].includes(key)) return 'badge-success'
  if (['error', 'quota', 'queued'].includes(key)) return 'badge-warning'
  if (['running', 'rechecking'].includes(key)) return 'badge-primary'
  return 'badge-gray'
}
function status(a: MonitorAccount) {
  const s = a.state
  if (s.lease_until) return s.blocked ? 'rechecking' : 'running'
  if (s.waiting) return 'quota'
  if (s.pending) return 'queued'
  if (s.unavailable) return 'unavailable'
  if (s.retry_at) return 'error'
  if (s.blocked) return 'bad'
  if (!a.supported) return 'unsupported'
  if (s.last?.result === 'released') return 'released'
  return s.checked ? 'ok' : 'unchecked'
}
const tone = (key: string) => {
  if (['blocked','unavailable','bad'].includes(key)) return 'text-red-500'
  if (['ok','released','recovered'].includes(key)) return 'text-emerald-600 dark:text-emerald-400'
  if (['error','quota','queued'].includes(key)) return 'text-amber-600 dark:text-amber-400'
  return ''
}
const rows = computed(() => accounts.value.filter(a => (!group.value || a.groups.includes(group.value)) &&
  (!filter.value || status(a) === filter.value) && a.name.toLowerCase().includes(search.value.trim().toLowerCase()))
  .sort((a,b) => statuses.indexOf(status(a))-statuses.indexOf(status(b))))
const blocked = computed(() => accounts.value.filter(a => a.state.blocked && (a.state.since || a.state.unavailable)).length)
const summary = computed<[string,number][]>(() => {
  const today = new Date().setHours(0,0,0,0)
  const count = (key: string) => accounts.value.filter(a => status(a) === key).length
  return [['total',accounts.value.filter(a => a.supported).length],['ok',count('ok')],['blocked',blocked.value],
    ['unavailable',count('unavailable')],['quota',count('quota')],['recovered',accounts.value.filter(a => a.state.recovered >= today).length]]
})
const date = (time?: number) => time ? new Date(time).toLocaleString() : '—'
const results = (d?: MonitorCheck) => d?.runs?.map(r => r.correct ? 'OK' : 'Bad').join(' / ') || (d ? label(d.result) : '—')
const next = (a: MonitorAccount) => a.state.waiting ? label('quota') : a.state.pending ? label(status(a)) : date(a.next)
function select(value: boolean) {
  if (!value) releaseId.value = 0
  active.value = value
  emit('toggle', value)
}
async function details(a: MonitorAccount) {
  if (selectedId.value !== a.id) history.value = []
  selectedId.value = a.id
  try {
    const data = await degradationAPI.history(a.id)
    if (selectedId.value === a.id) history.value = data
  } catch { app.showError(label('failure')) }
}
async function refresh() {
  if (loading.value) return
  loading.value = true
  try {
    board.value = await degradationAPI.board()
    failed.value = false
    if (!board.value.enabled) {
      selectedId.value = 0
      if (active.value) select(false)
    } else if (selected.value && selected.value.state.last?.at !== history.value[0]?.at) {
      await details(selected.value)
    }
  } catch { failed.value = true } finally { loading.value = false }
}
async function action(a: MonitorAccount, kind:'check'|'release') {
  busy.value = true
  try {
    await degradationAPI.action(a.id,kind)
    app.showSuccess(label(kind === 'check' ? 'queued' : 'released'))
    await refresh()
  } catch { app.showError(label('failure')) } finally { busy.value = false }
}
let timer: ReturnType<typeof setInterval>
onMounted(() => {
  void refresh()
  timer = setInterval(() => { if (!document.hidden) void refresh() }, 10000)
})
onUnmounted(() => clearInterval(timer))
</script>

<style scoped>
@media (max-width: 767px) {
  .monitor-table, .monitor-table tbody { display: block; }
  .monitor-table thead { @apply sr-only; }
  .monitor-table tr { @apply grid grid-cols-[1fr_auto] gap-2 border-t border-gray-100 p-4 dark:border-dark-700; }
  .monitor-table td { @apply min-w-0 whitespace-normal break-words border-0 p-0; }
  .monitor-table td:nth-child(n+3) { @apply col-span-2; }
  .monitor-table td[data-label] { @apply flex justify-between gap-3 text-right text-xs tabular-nums; }
  .monitor-table td[data-label]::before { content: attr(data-label); @apply text-left text-gray-500 dark:text-dark-400; }
}
</style>
