<script setup lang="ts">
import { computed } from 'vue'
import { Bar } from 'vue-chartjs'
import { BarElement, CategoryScale, Chart as ChartJS, Legend, LinearScale, Tooltip } from 'chart.js'
import { useI18n } from 'vue-i18n'
import type { WeeklyReport } from '@/api/admin/weeklyQuota'
import { orderedTiers, tierLabel } from './weeklyQuota'

ChartJS.register(BarElement, CategoryScale, LinearScale, Tooltip, Legend)
const { t } = useI18n()
const props = defineProps<{ report?: WeeklyReport; user?: string; loading: boolean }>()
defineEmits<{ back: [] }>()
const colors = ['#3b82f6','#14b8a6','#f59e0b','#a78bfa','#f472b6','#06b6d4']
const chart = computed(() => {
  const points = props.report?.trend ?? []
  const labels = [...new Set(points.map(p => p.date))]
  const datasets = orderedTiers(props.report?.summary).map((tier, i) => {
    const values = new Map(points.filter(p => p.tier === tier).map(p => [p.date, p.equivalent]))
    return {
      label: tierLabel(tier),
      backgroundColor: colors[i % colors.length],
      data: labels.map(d => values.get(d) ?? null),
      maxBarThickness: 42,
      borderRadius: 3
    }
  }).filter(set => set.data.some(value => value != null))
  return { labels, datasets }
})
const color = document.documentElement.classList.contains('dark') ? '#cbd5e1' : '#475569'
const options = {
  responsive: true, maintainAspectRatio: false,
  interaction: { intersect: false, mode: 'index' as const },
  plugins: { legend: { labels: { color, usePointStyle: true } } },
  scales: {
    x: { stacked: true, ticks: { color, maxTicksLimit: 10 }, grid: { display: false } },
    y: { stacked: true, beginAtZero: true, ticks: { color }, grid: { color: '#94a3b833' } }
  }
}
</script>
<template>
  <section class="card min-w-0 p-4 text-sm">
    <div class="mb-4 flex flex-wrap items-center justify-between gap-1">
      <h3 class="break-all font-semibold text-gray-900 dark:text-white">
        {{ user || t('admin.dashboard.weekly.all') }} · {{ t('admin.dashboard.weekly.trend') }}
      </h3>
      <button v-if="user" type="button" class="text-xs text-blue-600 dark:text-blue-400" @click="$emit('back')">
        {{ t('admin.dashboard.weekly.back') }}
      </button>
      <span class="text-xs text-gray-500 dark:text-gray-400">{{ t('admin.dashboard.weekly.equivalent') }} · {{ t('admin.dashboard.weekly.unit') }}</span>
    </div>
    <div class="h-48">
      <Bar v-if="!loading && chart.datasets.length" :data="chart" :options="options" />
      <div v-else class="flex h-full items-center justify-center text-gray-500 dark:text-gray-400">
        {{ loading ? t('common.loading') : t('admin.dashboard.weekly.noRate') }}
      </div>
    </div>
  </section>
</template>
