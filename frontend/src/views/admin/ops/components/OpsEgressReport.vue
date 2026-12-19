<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { Chart, CategoryScale, LinearScale, LineElement, PointElement, Tooltip, Legend } from 'chart.js'
import { Line } from 'vue-chartjs'
import { getEgress, type EgressReport, type EgressRow, type EgressDimension } from '@/api/admin/egress'

Chart.register(CategoryScale, LinearScale, LineElement, PointElement, Tooltip, Legend)
const props = defineProps<{ params: Record<string, unknown>; refresh: number; ip?: string }>()
const emit = defineEmits<{ select: [ip: string]; openLog: [id: number] }>()
const { t } = useI18n()
const label = (key: string) => t('admin.ops.egress.' + key)
const dimensions: EgressDimension[] = props.ip ? ['account', 'model', 'proxy', 'logs'] : ['ip', 'proxy', 'account', 'model']
const dimension = ref<EgressDimension>(dimensions[0])
const report = ref<EgressReport>()
const failed = ref(false)
const loading = ref(false)
const expanded = ref(false)
const rate = ref(true)
const retry = ref(0)
const query = computed(() => JSON.stringify({ ...props.params, dimension: dimension.value, ip: props.ip }))
watch([query, () => props.refresh, retry], async ([key], previous, cleanup) => {
  const controller = new AbortController()
  cleanup(() => controller.abort())
  if (previous?.[0] !== key) {
    report.value = undefined
    expanded.value = false
  }
  loading.value = true
  failed.value = false
  try {
    const result = await getEgress(JSON.parse(key), controller.signal)
    if (!controller.signal.aborted) report.value = result
  } catch {
    if (!controller.signal.aborted) failed.value = true
  } finally {
    if (!controller.signal.aborted) loading.value = false
  }
}, { immediate: true })

const percent = (n: number, total: number) => total ? (100 * n / total).toFixed(2) + '%' : '—'
const exitName = (ip: string) => ip === 'unknown' ? label('unknown') : ip
function name(row: EgressRow) {
  if (dimension.value === 'ip') return exitName(row.key)
  if (dimension.value === 'proxy' && row.key === '0') return label('direct')
  if (dimension.value === 'model') return row.name || '—'
  return (row.name || '—') + ' · #' + row.key
}
const summary = computed(() => {
  const s = report.value?.summary
  if (!s) return {}
  return {
    attempts: s.attempts.toLocaleString(), limited: s.limited.toLocaleString(),
    rate: percent(s.limited, s.attempts), accounts: s.accounts,
    ...(props.ip ? {} : { exits: report.value?.exits })
  }
})
const rows = computed(() => report.value?.rows.slice(0, expanded.value ? undefined : 5) ?? [])
const palette = ['#3b82f6', '#a855f7', '#f97316', '#14b8a6', '#ec4899']
const chart = computed(() => {
  const r = report.value
  if (!r?.trend.length || !r.bucket) return null
  const step = r.bucket * 1000
  const start = Math.floor(Date.parse(r.start) / step) * step
  const ticks = Array.from({ length: Math.ceil((Date.parse(r.end) - start) / step) }, (_, i) => start + i * step)
  const groups = new Map<string, Map<number, number>>()
  for (const p of r.trend) {
    if (!groups.has(p.ip)) groups.set(p.ip, new Map())
    groups.get(p.ip)?.set(Date.parse(p.time), rate.value ? Number((100 * p.limited / p.attempts).toFixed(2)) : p.limited)
  }
  const format = new Intl.DateTimeFormat(undefined, { ...(ticks.length * step > 86400000 ? { month: 'numeric', day: 'numeric' } : {}), hour: '2-digit', minute: '2-digit' })
  return {
    labels: ticks.map(ts => format.format(ts)),
    datasets: Array.from(groups, ([ip, values], i) => ({
      label: exitName(ip), data: ticks.map(ts => values.get(ts) ?? null),
      borderColor: palette[i], backgroundColor: palette[i], borderWidth: 2, pointRadius: 2, pointHoverRadius: 4
    }))
  }
})
const options = computed(() => ({
  maintainAspectRatio: false, interaction: { mode: 'index' as const, intersect: false },
  plugins: { legend: { labels: { usePointStyle: true, boxWidth: 6, color: '#94a3b8' } } },
  scales: {
    x: { grid: { display: false }, ticks: { maxTicksLimit: 7, maxRotation: 0, color: '#94a3b8' } },
    y: { beginAtZero: true, suggestedMax: 1, ticks: { color: '#94a3b8', callback: (v: number | string) => String(v) + (rate.value ? '%' : '') } }
  }
}))
</script>

<template>
  <div class="space-y-4 text-xs text-gray-600 dark:text-gray-300" :aria-busy="loading">
    <div class="flex flex-wrap gap-1">
      <button v-for="d in dimensions" :key="d" class="rounded-lg px-3 py-2 font-semibold hover:bg-gray-100 dark:hover:bg-dark-700" :class="dimension === d && 'bg-primary-50 text-primary-600 dark:bg-primary-900/30 dark:text-primary-400'" :aria-pressed="dimension === d" @click="dimension = d">{{ label(d) }}</button>
    </div>
    <div v-if="failed" class="py-4 text-center text-red-500">
      {{ t('admin.ops.failedToLoadData') }}
      <button class="ml-2 underline" @click="retry++">{{ label('retry') }}</button>
    </div>
    <div v-else-if="!report" class="py-6 text-center">{{ t('common.loading') }}</div>
    <template v-else-if="dimension === 'logs'">
      <p>{{ label('logsNote') }}</p>
      <p v-if="!rows.length">{{ label('noLogs') }}</p>
      <button v-for="log in report.rows" :key="log.key" class="flex w-full justify-between gap-3 text-left hover:text-primary-500" @click="emit('openLog', Number(log.key))">
        <span class="break-all font-mono">{{ log.name }}</span>{{ log.last && new Date(log.last).toLocaleString() }} ›
      </button>
    </template>
    <template v-else>
      <dl class="grid grid-cols-2 gap-4 rounded-2xl bg-gray-50 p-4 dark:bg-dark-900/50" :class="ip ? 'sm:grid-cols-4' : 'sm:grid-cols-5'">
        <div v-for="(value, key) in summary" :key="key">
          <dt>{{ label(String(key)) }}</dt>
          <dd class="mt-1 text-xl font-semibold tabular-nums" :class="key === 'limited' ? 'text-orange-500' : 'text-gray-900 dark:text-white'">{{ value }}</dd>
        </div>
      </dl>
      <p v-if="!rows.length" class="py-6 text-center">{{ label('empty') }}</p>
      <div v-else class="overflow-x-auto">
        <table class="w-full whitespace-nowrap text-right tabular-nums">
          <thead class="text-gray-500 dark:text-gray-400"><tr>
            <th class="text-left">{{ label(dimension) }}</th>
            <th v-for="key in ['rate','limited','attempts','share','accounts','last']" :key="key">{{ label(key) }}</th>
          </tr></thead>
          <tbody>
            <tr v-for="r in rows" :key="r.key" class="border-t border-gray-100 dark:border-dark-700">
              <td class="text-left font-medium">
                <button v-if="dimension === 'ip'" class="font-mono text-primary-600 hover:underline dark:text-primary-400" @click="emit('select', r.key)">{{ name(r) }} ›</button>
                <span v-else>{{ name(r) }}</span>
              </td>
              <td class="font-bold">{{ percent(r.limited, r.attempts) }}</td>
              <td class="font-semibold text-orange-500">{{ r.limited.toLocaleString() }}</td>
              <td>{{ r.attempts.toLocaleString() }}</td>
              <td><div class="flex items-center justify-end gap-2">
                <div class="h-1.5 w-16 overflow-hidden rounded-full bg-gray-100 dark:bg-dark-700"><div class="h-full rounded-full bg-orange-400" :style="{width: percent(r.limited, report.summary.limited)}"></div></div>
                <span class="w-14">{{ percent(r.limited, report.summary.limited) }}</span>
              </div></td>
              <td>{{ r.accounts }}</td>
              <td>{{ r.last ? new Date(r.last).toLocaleString() : '—' }}</td>
            </tr>
          </tbody>
        </table>
      </div>
      <button v-if="report.rows.length > 5" class="text-primary-500" @click="expanded = !expanded">{{ label(expanded ? 'less' : 'more') }}</button>
      <template v-if="chart">
        <div class="flex items-center justify-between">
          <strong>{{ label(ip ? 'ip' : 'trend') }}</strong>
          <div class="flex gap-3">
            <button v-for="key in ['rate','limited']" :key="key" :class="rate === (key === 'rate') && 'font-bold text-primary-500'" @click="rate = key === 'rate'">{{ label(key) }}</button>
          </div>
        </div>
        <div class="relative h-52"><Line :data="chart" :options="options" /></div>
      </template>
    </template>
  </div>
</template>

<style scoped>
th, td { padding: 0.8rem 0.6rem; font-size: 0.75rem; }
th:first-child, td:first-child { padding-left: 0; }
</style>
