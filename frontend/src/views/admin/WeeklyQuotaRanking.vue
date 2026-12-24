<script setup lang="ts">
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import type { WeeklyReport } from '@/api/admin/weeklyQuota'
import { amount, nativeAmount, orderedTiers, tierLabel, usd } from './weeklyQuota'

const props = defineProps<{ report?: WeeklyReport; selected?: number; loading: boolean; failed: boolean }>()
defineEmits<{ select: [id: number] }>()
const { t } = useI18n()
const tiers = computed(() => orderedTiers(props.report?.summary))
</script>

<template>
  <div v-if="failed || !report?.ranking.length" class="flex h-48 items-center justify-center text-sm text-gray-500 dark:text-gray-400">
    {{ loading ? t('common.loading') : failed ? t('admin.dashboard.weekly.failed') : t('admin.dashboard.noDataAvailable') }}
  </div>
  <div v-else class="max-h-56 overflow-auto">
    <table class="w-full whitespace-nowrap text-right text-xs tabular-nums text-gray-700 dark:text-gray-200">
      <thead class="sticky top-0 bg-white text-gray-500 dark:bg-dark-800 dark:text-gray-400">
        <tr>
          <th class="py-2 text-left">{{ t('admin.dashboard.spendingRankingUser') }}</th>
          <th v-for="tier in tiers" :key="tier" class="pl-3">{{ tierLabel(tier) }}</th>
          <th class="pl-3">{{ t('admin.dashboard.weekly.equivalent') }} ↓</th>
          <th class="pl-3">{{ t('admin.dashboard.weekly.proCost') }}</th>
          <th class="pl-3">{{ t('admin.dashboard.weekly.modelCost') }}</th>
        </tr>
      </thead>
      <tbody>
        <tr v-for="r in report.ranking" :key="r.user_id ?? 0"
          class="cursor-pointer border-t border-gray-100 hover:bg-gray-50 dark:border-dark-700 dark:hover:bg-dark-700"
          :class="{ 'bg-blue-50 dark:bg-blue-900/30': selected === r.user_id }"
          @click="r.user_id && $emit('select',r.user_id)">
          <td class="py-2 text-left">
            <button type="button" class="flex max-w-40 items-center gap-2 font-medium" :aria-pressed="r.user_id === selected" :title="r.name">
              {{ r.user_id === selected ? '⌄' : '›' }} <span class="truncate">{{ r.name }}</span>
            </button>
            <span v-if="r.pending || r.unconverted" class="text-amber-600 dark:text-amber-400">
              {{ r.pending ? t('admin.dashboard.weekly.pending') + ' ' + r.pending : '' }}
              {{ r.unconverted ? t('admin.dashboard.weekly.unconverted') + ' ' + r.unconverted : '' }}
            </span>
          </td>
          <td v-for="tier in tiers" :key="tier" class="pl-3">{{ nativeAmount(r, tier) }}</td>
          <td class="pl-3 font-semibold text-blue-600 dark:text-blue-400">{{ amount(r.equivalent) }}</td>
          <td class="pl-3">{{ usd(r.pro_usd) }}</td>
          <td class="pl-3">{{ usd(r.model_usd) }}</td>
        </tr>
      </tbody>
    </table>
  </div>
</template>
