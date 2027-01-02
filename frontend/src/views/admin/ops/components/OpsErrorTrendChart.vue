<script setup lang="ts">
import OpsProtocolFilter from './OpsProtocolFilter.vue'
import { computed, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import {
  Chart as ChartJS,
  CategoryScale,
  Filler,
  Legend,
  LineElement,
  LinearScale,
  PointElement,
  Title,
  Tooltip
} from 'chart.js'
import { Line } from 'vue-chartjs'
import type { OpsThroughputTrendPoint, OpsErrorTrendPoint } from '@/api/admin/ops'
import type { ChartState } from '../types'
import { formatHistoryLabel, sumNumbers } from '../utils/opsFormatters'
import HelpTooltip from '@/components/common/HelpTooltip.vue'
import EmptyState from '@/components/common/EmptyState.vue'

ChartJS.register(Title, Tooltip, Legend, LineElement, LinearScale, PointElement, CategoryScale, Filler)

interface Props {
  points: OpsErrorTrendPoint[]
  throughput?: OpsThroughputTrendPoint[]
  loading: boolean
  timeRange: string
}

const props = defineProps<Props>()
const emit = defineEmits<{
  (e: 'drill', index: number, start?: string, end?: string): void
  (e: 'openRequestErrors'): void
  (e: 'openUpstreamErrors'): void
}>()
const { t } = useI18n()
const protocol = defineModel<string>('protocol', { default: '' })

const isDarkMode = computed(() => document.documentElement.classList.contains('dark'))
const colors = computed(() => ({
  red: '#ef4444',
  purple: '#8b5cf6',
  gray: '#9ca3af',
  grid: isDarkMode.value ? '#374151' : '#f3f4f6',
  text: isDarkMode.value ? '#9ca3af' : '#6b7280'
}))

const rate = ref(false)
watch(protocol, () => { rate.value = false })
const series = computed(() => [
  { key: 'error_count_sla', label: t('admin.ops.egress.sla'), color: colors.value.red },
  { key: 'upstream_error_count_excl_429_529', label: t('admin.ops.egress.other'), color: colors.value.purple },
  { key: 'upstream_429_count', label: '429', color: '#f97316' },
  { key: 'upstream_529_count', label: '529', color: '#eab308' },
  { key: 'business_limited_count', label: t('admin.ops.egress.business'), color: colors.value.gray }
] as const)
const totals = computed(() => series.value.map(s => sumNumbers(props.points.map(p => p[s.key] ?? 0))))
const hasRequestErrors = computed(() => totals.value[0] > 0)
const hasUpstreamErrors = computed(() => totals.value.slice(1, 4).some(Boolean))
const hidden = ref<Record<number, boolean>>({})
function isHidden(i: number) {
  return hidden.value[i] ?? (i === 4 && totals.value.slice(0, 4).some(Boolean))
}
const chartData = computed(() => {
  if (!totals.value.some(Boolean)) return null
  const calls = new Map(props.throughput?.map(p => [Date.parse(p.bucket_start), p.request_count]))
  return {
    labels: props.points.map(p => formatHistoryLabel(p.bucket_start, props.timeRange)),
    datasets: series.value.map((s, i) => ({
      label: s.label,
      data: props.points.map(p => {
        const n = p[s.key] ?? 0
        if (!rate.value) return n
        const total = (calls.get(Date.parse(p.bucket_start)) ?? 0) - (i === 4 ? 0 : p.business_limited_count)
        return total > 0 ? Number((100 * n / total).toFixed(2)) : null
      }),
      borderColor: s.color, backgroundColor: s.color,
      borderDash: i === 4 ? [5, 4] : [],
      hidden: isHidden(i),
      borderWidth: 2, pointRadius: props.points.length === 1 ? 3 : 0, pointHitRadius: 10
    }))
  }
})

const state = computed<ChartState>(() => {
  if (chartData.value) return 'ready'
  if (props.loading) return 'loading'
  return 'empty'
})

const options = computed(() => {
  const c = colors.value
  return {
    responsive: true,
    onClick: (_event: unknown, hits: { index: number; datasetIndex: number }[], chart: ChartJS) => {
      const hit = hits[0]
      if (!hit) return
      const nearest = chart.getElementsAtEventForMode(_event as Event, 'nearest', { intersect: false }, false)[0] ?? hit
      const start = props.points[nearest.index].bucket_start
      const step = props.points.length > 1 ? Date.parse(props.points[1].bucket_start) - Date.parse(props.points[0].bucket_start) : 60000
      emit('drill', nearest.datasetIndex, start, new Date(Date.parse(start) + step).toISOString())
    },
    maintainAspectRatio: false,
    interaction: { intersect: false, mode: 'index' as const },
    plugins: {
      legend: { display: false },
      tooltip: {
        backgroundColor: isDarkMode.value ? '#1f2937' : '#ffffff',
        titleColor: isDarkMode.value ? '#f3f4f6' : '#111827',
        bodyColor: isDarkMode.value ? '#d1d5db' : '#4b5563',
        borderColor: c.grid,
        borderWidth: 1,
        padding: 10,
        displayColors: true
      }
    },
    scales: {
      x: {
        type: 'category' as const,
        grid: { display: false },
        ticks: {
          color: c.text,
          font: { size: 10 },
          maxTicksLimit: 8,
          autoSkip: true,
          autoSkipPadding: 10
        }
      },
      y: {
        type: 'linear' as const,
        display: true,
        position: 'left' as const,
        grid: { color: c.grid, borderDash: [4, 4] },
        ticks: { color: c.text, font: { size: 10 }, precision: rate.value ? 2 : 0, callback: (v: number | string) => String(v) + (rate.value ? '%' : '') }
      }
    }
  }
})
</script>

<template>
  <div class="flex h-full flex-col rounded-3xl bg-white p-6 shadow-sm ring-1 ring-gray-900/5 dark:bg-dark-800 dark:ring-dark-700">
    <div class="mb-4 flex shrink-0 flex-wrap items-center justify-between gap-2">
      <h3 class="flex items-center gap-2 text-sm font-bold text-gray-900 dark:text-white">
        <svg class="h-4 w-4 text-rose-500" fill="none" viewBox="0 0 24 24" stroke="currentColor">
          <path
            stroke-linecap="round"
            stroke-linejoin="round"
            stroke-width="2"
            d="M13 17h8m0 0V9m0 8l-8-8-4 4-6-6"
          />
        </svg>
        {{ t('admin.ops.errorTrend') }}
        <HelpTooltip :content="t('admin.ops.tooltips.errorTrend')" />
      </h3>
      <div class="flex items-center gap-2">
        <button
          type="button"
          class="inline-flex items-center rounded-lg border border-gray-200 bg-white px-2 py-1 text-[11px] font-semibold text-gray-600 hover:bg-gray-50 disabled:opacity-50 dark:border-dark-700 dark:bg-dark-900 dark:text-gray-300 dark:hover:bg-dark-800"
          :disabled="!hasRequestErrors"
          @click="emit('openRequestErrors')"
        >
          {{ t('admin.ops.errorDetails.requestErrors') }}
        </button>
        <button
          type="button"
          class="inline-flex items-center rounded-lg border border-gray-200 bg-white px-2 py-1 text-[11px] font-semibold text-gray-600 hover:bg-gray-50 disabled:opacity-50 dark:border-dark-700 dark:bg-dark-900 dark:text-gray-300 dark:hover:bg-dark-800"
          :disabled="!hasUpstreamErrors"
          @click="emit('openUpstreamErrors')"
        >
          {{ t('admin.ops.errorDetails.upstreamErrors') }}
        </button>
      </div>
    </div>

    <OpsProtocolFilter v-model="protocol" class="mb-3 self-start" />
    <div v-if="chartData" class="mb-2 flex flex-wrap gap-x-3 gap-y-1 text-[11px] font-medium">
      <span v-for="(item, i) in series" :key="item.key" class="inline-flex items-center gap-1">
        <button :aria-pressed="!isHidden(i)" :class="isHidden(i) ? 'line-through opacity-60' : ''" class="inline-flex items-center gap-1 text-gray-700 dark:text-gray-300" @click="hidden[i] = !isHidden(i)">
          <span class="h-2 w-2 rounded-full" :style="{ backgroundColor: item.color }"></span>
          {{ item.label }}
        </button>
        <button class="font-bold tabular-nums hover:underline" :style="{ color: item.color }" :aria-label="item.label + ' ' + totals[i]" @click="emit('drill', i)">
          {{ totals[i] }}
        </button>
      </span>
      <button v-if="throughput?.length" class="ml-auto text-gray-500 dark:text-gray-300" @click="rate = !rate">
        {{ t(rate ? 'admin.ops.egress.count' : 'admin.ops.egress.percent') }} ⇄
      </button>
    </div>
    <div class="relative min-h-40 flex-1">
      <Line v-if="state === 'ready' && chartData" :data="chartData" :options="options" />
      <div v-else class="flex h-full items-center justify-center">
        <div v-if="state === 'loading'" class="animate-pulse text-sm text-gray-400">{{ t('common.loading') }}</div>
        <EmptyState v-else :title="t('common.noData')" :description="t('admin.ops.charts.emptyError')" />
      </div>
    </div>
  </div>
</template>
