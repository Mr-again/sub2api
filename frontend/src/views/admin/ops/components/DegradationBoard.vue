<template>
  <div v-if="board?.enabled" class="space-y-4">
    <nav class="flex flex-wrap gap-2" :aria-label="t('admin.ops.title')">
      <button type="button" class="btn" :class="!active ? 'btn-primary' : 'btn-secondary'" @click="select(false)">
        {{ t('admin.ops.overview') }}
      </button>
      <button type="button" class="btn" :class="active ? 'btn-primary' : 'btn-secondary'" @click="select(true)">
        {{ label('title') }}
        <span v-if="blocked" class="ml-2 rounded-full bg-red-500 px-2 text-xs text-white">{{ blocked }}</span>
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
      <div class="grid grid-cols-2 gap-3 lg:grid-cols-6">
        <div v-for="[key,value] in summary" :key="key" class="card p-4">
          <p class="text-xs text-gray-500 dark:text-gray-400">{{ label(key) }}</p>
          <p class="mt-1 text-2xl font-semibold tabular-nums" :class="tone(key)">{{ value }}</p>
        </div>
      </div>
      <div class="card overflow-hidden">
        <div class="flex flex-wrap items-center gap-3 p-4">
          <input v-model.trim="search" class="input !w-52" type="search" :placeholder="label('search')" />
          <select v-model="group" class="input !w-40" :aria-label="label('groups')">
            <option value="">{{ label('groups') }}</option>
            <option v-for="g in groups" :key="g">{{ g }}</option>
          </select>
          <select v-model="filter" class="input !w-40" :aria-label="label('statuses')">
            <option value="">{{ label('statuses') }}</option>
            <option v-for="s in statuses" :key="s" :value="s">{{ label(s) }}</option>
          </select>
          <button type="button" class="btn btn-secondary ml-auto" :disabled="loading" @click="refresh">{{ t('common.refresh') }}</button>
        </div>
        <div class="overflow-x-auto">
          <table class="w-full whitespace-nowrap text-left text-sm">
            <thead class="bg-gray-50 text-xs text-gray-500 dark:bg-dark-800 dark:text-gray-400">
              <tr>
                <th v-for="key in ['account','status','signals','last','results','tokens','next','actions']" :key="key" class="px-4 py-3">{{ label(key) }}</th>
              </tr>
            </thead>
            <tbody class="divide-y divide-gray-100 dark:divide-dark-700">
              <tr v-for="a in rows" :key="a.id">
                <td class="px-4 py-3">
                  <button class="font-semibold text-primary-600 dark:text-primary-400" type="button" @click="details(a)">{{ a.name }}</button>
                  <p class="text-xs text-gray-500">#{{ a.id }} {{ a.schedulable ? '' : label('paused') }}</p>
                </td>
                <td class="px-4 py-3">
                  <strong :class="tone(status(a))">{{ label(status(a)) }}</strong>
                  <p v-if="a.state.blocked && !['bad','unavailable'].includes(status(a))" class="text-xs text-red-500">{{ label('blocked') }}</p>
                </td>
                <td class="px-4 py-3 tabular-nums">{{ a.counts.join(' / ') }}</td>
                <td class="px-4 py-3">{{ date(a.state.last?.at) }}</td>
                <td class="px-4 py-3">{{ results(a.state.last) }}</td>
                <td class="px-4 py-3">{{ a.state.last?.runs?.map(r => r.reasoning_tokens ?? '—').join(' / ') || '—' }}</td>
                <td class="px-4 py-3">{{ next(a) }}</td>
                <td class="space-x-3 px-4 py-3">
                  <button type="button" class="text-primary-600 dark:text-primary-400" @click="details(a)">{{ label('history') }}</button>
                  <button v-if="a.supported" type="button" class="text-primary-600 disabled:opacity-40 dark:text-primary-400"
                          :disabled="!!a.state.pending || busy" @click="action(a,'check')">{{ label('check') }}</button>
                  <button v-if="a.state.blocked" type="button" class="text-red-500 disabled:opacity-40"
                          :disabled="!!a.state.lease_until || busy" @click="action(a,'release')">{{ label('release') }}</button>
                </td>
              </tr>
            </tbody>
          </table>
          <p v-if="!rows.length" class="p-8 text-center text-gray-500">{{ label('empty') }}</p>
        </div>
        <p class="border-t border-gray-100 p-4 text-xs text-gray-500 dark:border-dark-700 dark:text-gray-400">{{ label('hint') }}</p>
      </div>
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
  (!filter.value || status(a) === filter.value) && a.name.toLowerCase().includes(search.value.toLowerCase()))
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
  if (kind === 'release' && !window.confirm(label('confirm'))) return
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
