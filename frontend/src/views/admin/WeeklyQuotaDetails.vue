<script setup lang="ts">
import { useI18n } from 'vue-i18n'
import type { WeeklyReport, WeeklyTotal } from '@/api/admin/weeklyQuota'
import { amount, tierLabel } from './weeklyQuota'

defineProps<{ report: WeeklyReport; current?: WeeklyTotal | null }>()
const { t } = useI18n()
const display = (s: string) => new Date(s).toLocaleString(undefined, {
  month: '2-digit', day: '2-digit', hour: '2-digit', minute: '2-digit'
})
</script>
<template>
  <section class="mt-4 border-t pt-4 text-xs text-gray-600 dark:text-gray-300">
    <h3 class="mb-2 break-all text-sm font-semibold text-gray-900 dark:text-white">
      {{ current?.name || t('admin.dashboard.weekly.all') }} · {{ t('admin.dashboard.weekly.detail') }}
      <span class="ml-2 text-blue-600 dark:text-blue-400">{{ amount(current?.equivalent) }} {{ t('admin.dashboard.weekly.unit') }}</span>
    </h3>
    <p>{{ t('admin.dashboard.weekly.scope') }}</p>
    <p v-if="report.details.some(r => r.basis === 'unassigned')" class="mt-1">{{ t('admin.dashboard.weekly.unassignedHint') }}</p>
    <div class="mt-3 max-h-72 overflow-auto">
      <table class="w-full whitespace-nowrap text-right text-xs tabular-nums">
        <thead class="sticky top-0 bg-white dark:bg-dark-800">
          <tr>
            <th v-for="label in ['period','account','tier']" :key="label" class="py-2 pr-4 text-left">{{ t('admin.dashboard.weekly.'+label) }}</th>
            <th class="pr-4 text-left">{{ t('admin.dashboard.model') }}</th>
            <th class="pr-4 text-left">{{ t('admin.dashboard.weekly.basis') }}</th>
            <th class="pr-3">{{ t('admin.dashboard.requests') }}</th>
            <th v-for="label in ['native','rate','equivalent']" :key="label" class="pl-3">{{ t('admin.dashboard.weekly.'+label) }}</th>
          </tr>
        </thead>
        <tbody>
          <tr v-for="(d,i) in report.details" :key="i" class="border-t border-gray-100 dark:border-dark-700">
            <td class="py-2 pr-4 text-left">{{ display(d.starts) }} – {{ display(d.ends) }}
              <div v-if="d.segment" class="text-gray-500 dark:text-gray-400">{{ t('admin.dashboard.weekly.changed') }} {{ display(d.segment) }}</div>
            </td>
            <td class="pr-4 text-left">{{ d.account }}</td>
            <td class="pr-4 text-left">{{ tierLabel(d.tier) }}<span v-if="d.inferred" :title="t('admin.dashboard.weekly.inferred')"> *</span></td>
            <td class="pr-4 text-left">{{ d.model || '—' }}</td>
            <td class="pr-4 text-left">
              {{ t('admin.dashboard.weekly.'+d.basis) }}
              <div v-if="d.native != null && d.equivalent == null && d.requests">{{ t('admin.dashboard.weekly.unconverted') }}</div>
            </td>
            <td class="pr-3">{{ d.requests || '—' }}</td>
            <td class="pl-3">{{ amount(d.native) }}</td>
            <td class="pl-3">{{ d.equivalent && d.native ? amount(d.native / d.equivalent) : '—' }}</td>
            <td class="pl-3 font-semibold text-blue-600 dark:text-blue-400">{{ amount(d.equivalent) }}</td>
          </tr>
        </tbody>
      </table>
    </div>
  </section>
</template>
