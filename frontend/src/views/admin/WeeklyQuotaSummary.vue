<script setup lang="ts">
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import type { WeeklyReport } from '@/api/admin/weeklyQuota'
import { amount, nativeAmount, orderedTiers, tierLabel } from './weeklyQuota'

const props = defineProps<{ report?: WeeklyReport; loading: boolean; failed: boolean; expanded: boolean }>()
defineEmits<{ toggle: [] }>()
const { t } = useI18n()
const total = computed(() => props.report?.summary)
const coverage = computed(() => {
  const row = total.value
  if (!row?.requests) return '—'
  const missing = row.pending + row.unconverted
  const pct = (row.requests - missing) / row.requests * 100
  return missing && pct > 99.9 ? '>99.9%' : pct.toFixed(1) + '%'
})
const updated = computed(() => props.report?.updated_at ? new Date(props.report.updated_at) : null)
</script>

<template>
  <section class="card p-4 text-sm text-gray-600 dark:text-gray-300" :aria-busy="loading">
    <div class="flex flex-wrap items-center justify-between gap-2">
      <h3 class="font-semibold text-gray-900 dark:text-white" :title="t('admin.dashboard.weekly.scope')">
        {{ t('admin.dashboard.weekly.title') }}
      </h3>
      <span v-if="loading" class="text-xs">{{ t('common.loading') }}</span>
      <span v-else-if="failed" class="text-xs">{{ t('admin.dashboard.weekly.failed') }}</span>
      <span v-else-if="!updated" class="text-xs">{{ t('admin.dashboard.weekly.notReady') }}</span>
      <span v-else class="text-xs">
        <span v-if="Date.now() - updated.getTime() > 15 * 60_000" class="mr-2 text-amber-600 dark:text-amber-400">
          {{ t('admin.dashboard.weekly.stale') }}
        </span>
        {{ t('admin.dashboard.weekly.asOf') }} {{ updated.toLocaleString() }}
      </span>
    </div>
    <div v-if="total" class="mt-4 grid grid-cols-2 gap-4 tabular-nums sm:grid-cols-4">
      <div>
        <div class="text-xs">{{ t('admin.dashboard.weekly.equivalent') }}
          <span v-if="total.equivalent != null && (total.pending || total.unconverted)" class="text-amber-600 dark:text-amber-400"> · {{ t('admin.dashboard.weekly.partial') }}</span>
        </div>
        <div class="mt-1 text-xl font-semibold text-blue-600 dark:text-blue-400">
          {{ amount(total.equivalent) }} <small class="text-xs">{{ t('admin.dashboard.weekly.unit') }}</small>
        </div>
      </div>
      <div v-for="tier in orderedTiers(total).slice(0, 2)" :key="tier">
        <div class="text-xs">{{ tierLabel(tier) }}</div>
        <div class="mt-1 text-xl font-semibold text-gray-900 dark:text-white">
          {{ nativeAmount(total, tier) }}
          <small class="text-xs">{{ t('admin.dashboard.weekly.unit') }}</small>
        </div>
      </div>
      <div :title="t('admin.dashboard.weekly.coverageHint')">
        <div class="text-xs">{{ t('admin.dashboard.weekly.coverage') }}</div>
        <div class="mt-1 text-xl font-semibold text-gray-900 dark:text-white">{{ coverage }}</div>
      </div>
    </div>
    <div v-if="!loading && report && (total || report.details.length)" class="mt-3 flex flex-wrap items-center gap-x-4 gap-y-2 border-t border-gray-100 pt-3 text-xs dark:border-dark-700">
      <template v-if="total">
        <span v-for="tier in orderedTiers(total).slice(2)" :key="tier">{{ tierLabel(tier) }} · {{ amount(total.tiers[tier]) }}</span>
        <span>{{ t('admin.dashboard.weekly.processed') }} {{ total.requests.toLocaleString() }}</span>
        <span>{{ t('admin.dashboard.weekly.estimated') }} {{ (total.requests - total.pending).toLocaleString() }}</span>
        <span v-if="total.provisional">{{ t('admin.dashboard.weekly.provisional') }} {{ total.provisional }}</span>
        <span v-if="total.inferred">{{ t('admin.dashboard.weekly.inferred') }} {{ total.inferred }}</span>
        <details v-if="total.pending || total.unconverted" class="max-w-lg">
          <summary class="cursor-pointer text-amber-700 dark:text-amber-400">
            <span v-if="total.pending">{{ t('admin.dashboard.weekly.pending') }} {{ total.pending }}</span>
            <span v-if="total.unconverted" class="ml-1">{{ t('admin.dashboard.weekly.unconverted') }} {{ total.unconverted }}</span>
          </summary>
          <p class="mt-1 leading-5">{{ t('admin.dashboard.weekly.hint') }}</p>
        </details>
      </template>
      <button type="button" class="btn btn-secondary ml-auto text-xs" :aria-expanded="expanded" @click="$emit('toggle')">
        {{ t('admin.dashboard.weekly.detail') }} {{ expanded ? '▴' : '▾' }}
      </button>
    </div>
    <div v-else-if="!loading && updated" class="mt-2 text-xs">{{ t('admin.dashboard.noDataAvailable') }}</div>
    <slot v-if="expanded && !loading && !failed" />
  </section>
</template>
