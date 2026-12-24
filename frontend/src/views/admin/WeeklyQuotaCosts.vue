<script setup lang="ts">
import { useI18n } from 'vue-i18n'
import type { WeeklyReport, WeeklyTotal } from '@/api/admin/weeklyQuota'
import { tierLabel, usd } from './weeklyQuota'

defineProps<{ report: WeeklyReport; total: WeeklyTotal }>()
const { t } = useI18n()
const label = (key: string) => t('admin.dashboard.weekly.' + key)
</script>

<template>
  <section class="card space-y-3 p-4 text-sm text-gray-600 dark:text-gray-300">
    <h3 class="font-semibold text-gray-900 dark:text-white">{{ label('costTitle') }} · {{ total.name || label('all') }}</h3>
    <div class="grid gap-4 sm:grid-cols-2">
      <div v-for="item in [
        { title: 'proCost', value: total.pro_usd, count: total.requests - total.pending - total.unconverted },
        { title: 'modelCost', value: total.model_usd, count: total.model_requests ?? 0 }
      ]" :key="item.title">
        <div>{{ label(item.title) }}</div>
        <strong class="mr-3 text-xl tabular-nums text-gray-900 dark:text-white">{{ usd(item.value) }}</strong>
        <span class="text-xs">{{ label('covered') }} {{ item.count.toLocaleString() }} / {{ total.requests.toLocaleString() }}</span>
      </div>
    </div>
    <p v-if="total.paired_requests" class="text-xs">{{ label('paired') }} ({{ total.paired_requests.toLocaleString() }}) ·
      {{ label('proCost') }} {{ usd(total.paired_pro_usd) }} · {{ label('modelCost') }} {{ usd(total.paired_model_usd) }}</p>
    <p class="text-xs">{{ label('costMethod') }}</p>
    <details>
      <summary class="cursor-pointer font-medium">{{ label('modelPrices') }}</summary>
      <p class="mt-2 text-xs">{{ label('tokenPriceHint') }}</p>
      <div class="mt-2 max-h-72 overflow-auto">
        <table class="w-full whitespace-nowrap text-right text-xs tabular-nums">
          <thead class="sticky top-0 bg-white dark:bg-dark-800"><tr>
            <th class="py-2 text-left">{{ t('admin.dashboard.model') }}</th>
            <th v-for="key in ['tier','periodCost','covered','cacheShare','blendedPrice','inputPrice','outputPrice','cacheReadPrice','cacheWritePrice','changed']" :key="key" class="pl-4">{{ label(key) }}</th>
          </tr></thead>
          <tbody><tr v-for="row in report.model_prices" :key="JSON.stringify([row.tier,row.model,row.model_segment])" class="border-t border-gray-100 dark:border-dark-700">
            <td class="py-2 text-left">{{ row.model }}</td><td class="pl-4">{{ tierLabel(row.tier) }}</td>
            <td class="pl-4 font-semibold">{{ usd(row.usd) }}</td>
            <td class="pl-4">{{ row.priced.toLocaleString() }} / {{ row.requests.toLocaleString() }}</td>
            <td class="pl-4">{{ row.cache_share == null ? '—' : (100 * row.cache_share).toFixed(2) + '%' }}</td>
            <td v-for="key in (['usd_per_million','input_price','output_price','cache_read_price','cache_write_price'] as const)" :key="key" class="pl-4">{{ usd(row[key]) }}</td>
            <td class="pl-4">{{ row.model_segment ? new Date(row.model_segment).toLocaleString() : '—' }}</td>
          </tr></tbody>
        </table>
      </div>
    </details>
  </section>
</template>
