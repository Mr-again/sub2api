<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { valueReport, type ValueSummary, type ValueReport, type ValueCell } from '@/api/admin/subscriptionValue'

import SubscriptionModelChoices from './SubscriptionModelChoices.vue'
import Icon from '@/components/icons/Icon.vue'

const props = defineProps<{ end: string; refresh: number }>()
const report = ref<ValueReport>()
const failed = ref(false)
const hidden = ref<string[]>([])
const detail = ref<{ title: string; data: ValueSummary }>()
const names = computed(() => [...new Set(report.value?.Cells.map(c => c.Name))])
const selected = computed(() => names.value.filter(name => !hidden.value.includes(name)))
const periods = ['Day', 'Week'] as const
const dollars = (n: number) => n.toLocaleString('en-US', { style: 'currency', currency: 'USD' })
const tier = (c: ValueCell) => c.Tier === 'plus' ? 'Plus' : 'Pro 200'
function toggle(name: string) {
  hidden.value = hidden.value.includes(name) ? hidden.value.filter(n => n !== name) : [...hidden.value, name]
  detail.value = undefined
}
function show(c: ValueCell, period: 'Day' | 'Week') {
  const data = c[period]
  if (data) detail.value = { title: c.Name + ' · ' + tier(c) + (period === 'Day' ? ' · 当日' : ' · 近 7 天'), data }
}
let seq = 0
async function load() {
  const n = ++seq
  failed.value = false
  detail.value = report.value = undefined
  try {
    const data = await valueReport(props.end)
    if (n === seq) report.value = data
  } catch { if (n === seq) failed.value = true }
}
watch(() => [props.end, props.refresh], load, { immediate: true })
</script>
<template>
  <section class="card min-w-0 scroll-mt-20 space-y-3 p-4 text-sm text-gray-600 dark:text-gray-300">
    <div class="flex flex-wrap items-center justify-between gap-2">
      <h3 class="font-semibold text-gray-900 dark:text-white">单模型月订阅 API 等值 <span class="ml-1 text-xs font-normal text-gray-500 dark:text-gray-400">USD / 月</span></h3>
      <RouterLink class="btn btn-ghost btn-sm" to="/admin/settings?tab=custom#subscription-value">前往自建设置 <Icon name="chevronRight" size="sm" /></RouterLink>
    </div>
    <template v-if="report">
      <div class="flex flex-wrap items-center justify-between gap-3">
        <SubscriptionModelChoices :names="names" :selected="selected" @toggle="toggle" />
        <span class="badge" :class="report.Covered === report.Cells.length ? 'badge-success' : 'badge-warning'">
          近 {{ report.Days }} 天{{ report.SameDay ? '同日' : '滚动' }}覆盖 {{ report.Covered }}/{{ report.Cells.length }}
        </span>
      </div>
      <div v-if="selected.length" class="overflow-x-auto">
        <table class="w-full whitespace-nowrap text-right text-xs tabular-nums text-gray-700 dark:text-gray-200">
          <thead class="bg-white text-gray-500 dark:bg-dark-800 dark:text-gray-400"><tr>
            <th class="py-2 text-left">模型 / 档位</th><th class="pl-3">当日</th><th class="pl-3">近 7 天</th><th class="hidden pl-3 sm:table-cell">最近样本</th><th class="hidden pl-3 sm:table-cell">补样截止</th>
            <th class="pl-2 sm:hidden">样本 / 截止</th>
          </tr></thead>
          <tbody>
            <tr v-for="c in report.Cells.filter(x => selected.includes(x.Name))" :key="c.Name+c.Tier" class="border-t border-gray-100 hover:bg-gray-50 dark:border-dark-700 dark:hover:bg-dark-700">
              <td class="py-2 text-left font-medium">{{ c.Name }} <span class="block font-normal text-gray-500 dark:text-gray-400 sm:ml-1 sm:inline">{{ tier(c) }}</span></td>
              <td v-for="p in periods" :key="p" class="pl-3">
                <button v-if="c[p]" type="button" class="inline-flex flex-col items-end gap-1 rounded py-1 font-semibold hover:text-primary-600 focus-visible:ring-2 focus-visible:ring-primary-500 dark:hover:text-primary-400 sm:flex-row sm:items-center sm:gap-2" @click="show(c,p)">
                  {{ dollars(c[p]!.Monthly) }}
                  <span class="badge" :class="c[p]!.Mock ? 'badge-purple' : 'badge-success'">{{ c[p]!.Mock ? '测' : '实' }} {{ c[p]!.Count }}</span>
                </button>
                <span v-else class="text-gray-400">{{ c.Reason || '—' }}</span>
              </td>
              <td class="hidden pl-3 sm:table-cell">{{ c.Last || '—' }}</td>
              <td class="hidden pl-3 sm:table-cell" :class="{ 'text-amber-700 dark:text-amber-400': !c.Covered }">{{ c.Covered ? c.Due : '缺样' }}</td>
              <td class="pl-2 leading-5 sm:hidden">
                <time class="block" :datetime="c.Last || undefined">{{ c.Last?.slice(5) || '—' }}</time>
                <time v-if="c.Covered" :datetime="c.Due" class="text-gray-500 dark:text-gray-400">{{ c.Due?.slice(5) }}</time>
                <span v-else class="text-amber-700 dark:text-amber-400">缺样</span>
              </td>
            </tr>
          </tbody>
        </table>
      </div>
      <p v-else class="py-6 text-center text-sm text-gray-500 dark:text-gray-400">请选择要查看的模型</p>
      <p class="text-xs leading-5 text-gray-500 dark:text-gray-400">截至 {{ report.Date }} · {{ report.Zone }} · 价格 {{ report.PriceVersion }} · 实为真实流量，测为模拟任务，数字为有效窗口数。按 30/7 份周额度折算，不含额外刷新。点击金额查看明细。</p>
      <div v-if="detail" class="space-y-2 rounded-lg bg-gray-50 p-3 text-xs dark:bg-dark-800">
        <div class="flex items-center justify-between gap-2"><strong class="font-semibold text-gray-900 dark:text-white">{{ detail.title }}{{ detail.data.ProxyLoad ? ' · 代理负载' : '' }} · {{ detail.data.Count < 3 || detail.data.Days < 2 || detail.data.Points < 15 ? '初估' : '多日样本' }}</strong><button type="button" class="btn btn-ghost btn-sm shrink-0" @click="detail = undefined">收起</button></div>
        <p>API 价值 {{ dollars(detail.data.USD) }} ÷ {{ detail.data.Points.toFixed(2) }}% × 30/7 = {{ dollars(detail.data.Monthly) }} / 月</p>
        <p>{{ detail.data.Accounts }} 张账号 · {{ detail.data.Days }} 天 · {{ detail.data.Requests }} 次请求 · 非缓存输入 / 输出 / 缓存读 / 写 {{ detail.data.Tokens.join(' / ') }} · 缓存读取占输入 {{ (100 * detail.data.Tokens[2] / Math.max(1,detail.data.Tokens[0]+detail.data.Tokens[2]+detail.data.Tokens[3])).toFixed(1) }}%</p>
        <div class="max-h-40 space-y-1 overflow-auto">
          <p v-for="(s,i) in detail.data.Samples" :key="i">#{{ s.Account }} · {{ s.Model }} · {{ new Date(s.Start).toLocaleString('zh-CN',{timeZone:report.Zone}) }} — {{ new Date(s.End).toLocaleTimeString('zh-CN',{timeZone:report.Zone}) }} · {{ s.Requests }} 次 · {{ s.Points.toFixed(2) }} 点</p>
        </div>
      </div>
    </template>
    <button v-else-if="failed" type="button" class="btn btn-secondary btn-sm" @click="load">加载失败，点击重试</button>
    <p v-else class="py-6 text-center text-gray-500 dark:text-gray-400">正在核对额度窗口…</p>
  </section>
</template>
