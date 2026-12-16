<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import Icon from '@/components/icons/Icon.vue'
import Select from '@/components/common/Select.vue'
import LoadingSpinner from '@/components/common/LoadingSpinner.vue'
import { useI18n } from 'vue-i18n'
import { apiClient } from '@/api/client'
import { costRows, type Inputs } from './modelCosts'
const { locale } = useI18n()
const zh = computed(() => locale.value.startsWith('zh'))
const data = ref<Inputs>({ accounts: [], samples: [], totals: [] })
const period = ref(7)
const selected = ref<number[]>([])
const loading = ref(true)
const failed = ref(false)
const calibration = ref(0)
const autoDays = computed(() =>
  period.value === 1 ? 7 : period.value === 7 ? 14 : 30,
)
const days = computed(() =>
  calibration.value === -1 ? period.value : calibration.value || autoDays.value,
)
const rows = computed(() => costRows(data.value, selected.value, days.value))
const metrics = computed(() => {
  const billed = rows.value.reduce((a, r) => a + r.billed, 0)
  const spend = (selected.value.length * period.value * 200 * 12) / 364
  const profit = billed - spend
  const cost = rows.value.every((r) => r.cost !== null || !r.tokens)
    ? rows.value.reduce((s, r) => s + (r.cost || 0), 0)
    : null
  const pct = (v: number) =>
    Number.isFinite(v) ? (v * 100).toFixed(1) + '%' : '—'
  return [
    [zh.value ? '周期订阅费估算' : 'Subscription', usd(spend)],
    [zh.value ? '理论消耗成本' : 'Usage cost', usd(cost)],
    [
      zh.value ? '额度利用率' : 'Utilization',
      cost === null ? '—' : pct(cost / spend),
    ],
    [
      zh.value ? '闲置成本' : 'Unused',
      usd(cost === null ? null : Math.max(0, spend - cost)),
    ],
    [zh.value ? '预计毛利' : 'Gross profit', usd(profit)],
    [zh.value ? '预计毛利率' : 'Margin', pct(profit / billed)],
  ]
})
const expanded = ref(new Set<string>())
const showMethod = ref(false)
function toggle(model: string) {
  if (expanded.value.has(model)) expanded.value.delete(model)
  else expanded.value.add(model)
}
const calibrationOptions = computed(() => [
  {
    value: 0,
    label: zh.value
      ? '自动（' + autoDays.value + ' 天）'
      : 'Auto (' + autoDays.value + 'd)',
  },
  { value: -1, label: zh.value ? '同统计周期' : 'Same period' },
  ...[7, 14, 30].map((value) => ({
    value,
    label: value + (zh.value ? ' 天' : ' days'),
  })),
])
const headings = computed(() =>
  zh.value
    ? [
        '模型',
        'Token',
        '实际计费',
        '估算成本',
        '输入成本 / 百万',
        '溢价率',
        '置信度',
      ]
    : [
        'Model',
        'Tokens',
        'Billed',
        'Est. cost',
        'Input cost / M',
        'Markup',
        'Confidence',
      ],
)
const percent = (v: number | null) => (v === null ? '—' : v.toFixed(1) + '%')
const key = 'admin.quota.accounts.v1'
const usd = (n: number | null, d = 2) => (n === null ? '—' : '$' + n.toFixed(d))
const accounts = computed(() => data.value.accounts || [])
const levels = computed<Record<string, string>>(() =>
  zh.value
    ? {
        early: '初估 · 低',
        high: '高',
        medium: '中',
        low: '低',
        insufficient: '样本不足',
      }
    : {
        early: 'Early · Low',
        high: 'High',
        medium: 'Medium',
        low: 'Low',
        insufficient: 'Insufficient',
      },
)
let seq = 0
async function load() {
  const id = ++seq
  loading.value = true
  failed.value = false
  try {
    const result = await apiClient.get<Inputs>('/admin/dashboard/model-costs', {
      params: { days: period.value },
    })
    if (id !== seq) return
    data.value = result.data
    if (accounts.value.length === 0) return
    let saved: unknown = null
    try {
      saved = JSON.parse(localStorage.getItem(key) || 'null')
    } catch {
      /* private mode */
    }
    selected.value = accounts.value
      .filter((a) =>
        Array.isArray(saved)
          ? saved.includes(a.id)
          : /^oa[123]\b/i.test(a.name),
      )
      .map((a) => a.id)
  } catch {
    if (id === seq) failed.value = true
  } finally {
    if (id === seq) loading.value = false
  }
}
watch(selected, (v) => {
  try {
    localStorage.setItem(key, JSON.stringify(v))
  } catch {
    /* session only */
  }
})
watch(period, load, { immediate: true })
</script>
<template>
  <section class="card cost-panel text-sm text-gray-700 dark:text-gray-200">
    <header
      class="card-header flex flex-wrap items-center justify-between gap-3"
    >
      <h2
        class="flex items-center gap-2 text-base font-semibold text-gray-900 dark:text-white"
      >
        <Icon name="calculator" class="text-primary-500" />{{
          zh ? '模型成本与溢价' : 'Model cost & markup'
        }}
      </h2>
      <div class="flex flex-wrap gap-2 items-center">
        <div
          role="group"
          :aria-label="zh ? '统计周期' : 'Reporting period'"
          class="inline-flex rounded-xl bg-gray-100 dark:bg-dark-900 p-1"
        >
          <button
            v-for="(d, i) in [1, 7, 30]"
            :key="d"
            type="button"
            :aria-pressed="period === d"
            class="btn btn-sm !rounded-lg"
            :class="
              period === d
                ? 'bg-white text-primary-700 shadow-sm dark:bg-dark-700 dark:text-primary-400'
                : 'btn-ghost'
            "
            @click="period = d"
          >
            {{ zh ? ['最近 1 天', '最近 1 周', '最近 1 月'][i] : d + 'd' }}
          </button>
        </div>
        <button
          type="button"
          class="btn btn-secondary btn-sm"
          :disabled="loading"
          @click="load"
        >
          <Icon
            name="refresh"
            size="sm"
            :class="{ 'animate-spin': loading }"
          />{{ zh ? '刷新' : 'Refresh' }}
        </button>
      </div>
    </header>
    <div v-if="loading" role="status" class="flex justify-center py-12">
      <LoadingSpinner />
    </div>
    <div v-else-if="failed" role="alert" class="p-8 text-center">
      {{
        zh
          ? '额度读取失败，请点击刷新重试。'
          : 'Could not load quota data. Refresh to retry.'
      }}
    </div>
    <template v-else>
      <div class="card-body space-y-4">
        <div class="flex flex-wrap items-center justify-between gap-3">
          <div class="flex flex-wrap items-center gap-2">
            <span class="muted"
              >{{ zh ? '上游账号' : 'Accounts' }} {{ selected.length }}/{{
                accounts.length
              }}</span
            >
            <label
              v-for="a in accounts"
              :key="a.id"
              class="inline-flex cursor-pointer items-center gap-2 rounded-lg border px-2.5 py-1.5 text-xs font-medium transition-colors focus-within:ring-2 focus-within:ring-primary-500/50"
              :class="
                selected.includes(a.id)
                  ? 'border-primary-300 bg-primary-50 text-primary-800 dark:border-primary-700 dark:bg-primary-900/30 dark:text-primary-300'
                  : 'border-gray-200 dark:border-dark-600 hover:border-primary-400'
              "
            >
              <input
                type="checkbox"
                v-model="selected"
                :value="a.id"
                class="h-3.5 w-3.5 rounded border-gray-300 text-primary-600 accent-primary-600 dark:border-dark-500"
              />{{ a.name }}
            </label>
            <button
              type="button"
              class="btn btn-ghost btn-sm"
              :disabled="selected.length === accounts.length"
              @click="selected = accounts.map((a) => a.id)"
            >
              {{ zh ? '全选' : 'All' }}
            </button>
            <button
              type="button"
              class="btn btn-ghost btn-sm"
              :disabled="!selected.length"
              @click="selected = []"
            >
              {{ zh ? '清空' : 'Clear' }}
            </button>
          </div>
          <div class="flex items-center gap-2">
            <span class="muted">{{ zh ? '校准周期' : 'Calibration' }}</span
            ><Select
              class="w-40"
              v-model="calibration"
              :options="calibrationOptions"
              :aria-label="zh ? '校准周期' : 'Calibration'"
              :searchable="false"
            />
          </div>
        </div>
        <div
          v-if="selected.length"
          class="flex flex-wrap items-center gap-x-5 gap-y-2 muted"
        >
          <span>{{ zh ? '下一组 5% 样本' : 'Next 5% sample' }}</span>
          <div
            v-for="a in accounts.filter((a) => selected.includes(a.id))"
            :key="a.id"
            class="flex items-center gap-2"
          >
            {{ a.name }}
            <span
              class="w-16 rounded-full bg-gray-200 dark:bg-dark-600 overflow-hidden h-1.5"
              ><span
                class="block h-full rounded-full bg-primary-500"
                :style="{ width: Math.min(100, (a.progress ?? 0) * 20) + '%' }"
            /></span>
            <span class="tabular-nums">{{
              a.progress == null ? '—' : a.progress + '% / 5%'
            }}</span>
          </div>
        </div>
        <dl
          v-if="rows.length"
          class="metrics grid rounded-xl bg-gray-50 dark:bg-dark-900/50 gap-4 p-4"
        >
          <div v-for="[label, value] in metrics" :key="label">
            <dt class="muted">{{ label }}</dt>
            <dd
              class="mt-1 text-base font-semibold tabular-nums"
              :class="
                value.includes('-')
                  ? 'text-red-600 dark:text-red-400'
                  : 'text-gray-900 dark:text-white'
              "
            >
              {{ value }}
            </dd>
          </div>
        </dl>
      </div>
      <div v-if="rows.length" class="tabular-nums">
        <div class="summary labels muted" aria-hidden="true">
          <span v-for="h in headings" :key="h">{{ h }}</span>
        </div>
        <div
          v-for="(r, index) in rows"
          :key="r.model"
          class="border-t border-gray-100 dark:border-dark-700"
        >
          <button
            type="button"
            class="summary w-full transition-colors hover:bg-primary-50/60 dark:hover:bg-primary-900/20 focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-inset focus-visible:ring-primary-500"
            :class="{
              'bg-primary-50 dark:bg-primary-900/20': expanded.has(r.model),
            }"
            :aria-expanded="expanded.has(r.model)"
            :aria-controls="'model-cost-' + index"
            @click="toggle(r.model)"
          >
            <span
              class="model flex items-center gap-2 font-medium"
              :class="
                expanded.has(r.model)
                  ? 'text-primary-700 dark:text-primary-300'
                  : 'text-gray-900 dark:text-white'
              "
              ><Icon
                name="chevronRight"
                class="shrink-0 transition-transform"
                size="sm"
                :class="{ 'rotate-90': expanded.has(r.model) }"
              /><span class="break-all"
                >{{ r.model
                }}<span
                  v-if="r.change"
                  class="block text-xs text-amber-600 dark:text-amber-400"
                  >{{ zh ? '疑似额度变化' : 'Possible change' }} ·
                  {{ new Date(r.change).toLocaleDateString() }}</span
                ></span
              ></span
            >
            <span
              v-for="(val, i) in [
                r.tokens.toLocaleString(),
                usd(r.billed),
                usd(r.cost),
                usd(r.input, 4),
                percent(r.premium),
              ]"
              :key="i"
              ><span class="mini muted">{{ headings[i + 1] }}</span
              ><span
                :class="{
                  loss: i === 4 && r.premium !== null && r.premium < 0,
                }"
                >{{ val }}</span
              ></span
            >
            <span class="confidence"
              ><span class="sr-only">{{ headings[6] }}</span
              ><span
                class="badge"
                :class="
                  r.confidence === 'high'
                    ? 'badge-success'
                    : r.confidence === 'medium'
                      ? 'badge-primary'
                      : r.confidence === 'insufficient'
                        ? 'badge-gray'
                        : 'badge-warning'
                "
                >{{ levels[r.confidence] }}</span
              ></span
            >
          </button>
          <div
            :id="'model-cost-' + index"
            v-if="expanded.has(r.model)"
            class="detail grid gap-6 bg-gray-50/70 dark:bg-dark-900/40 p-5"
            :aria-label="r.model"
            role="region"
          >
            <div class="min-w-0">
              <h3 class="font-semibold">
                {{ zh ? '单价明细' : 'Unit prices' }}
                <span class="muted font-normal">{{
                  zh ? '美元 / 百万 Token' : 'USD / M tokens'
                }}</span>
              </h3>
              <table class="mt-2 w-full text-right text-xs">
                <thead class="muted">
                  <tr>
                    <th
                      v-for="(h, i) in zh
                        ? ['类型', '销售均价', '估算成本', '溢价率']
                        : ['Type', 'Avg. sale', 'Est. cost', 'Markup']"
                      :key="h"
                      class="py-2 font-medium"
                      :class="{ 'text-left': !i }"
                    >
                      {{ h }}
                    </th>
                  </tr>
                </thead>
                <tbody>
                  <tr
                    v-for="(item, i) in [
                      { sale: r.sale, cost: r.input },
                      { sale: r.cacheSale, cost: r.cache },
                      { sale: r.writeSale, cost: r.write },
                      { sale: r.outputSale, cost: r.output },
                    ]"
                    :key="i"
                    class="border-t border-gray-200/80 dark:border-dark-700"
                  >
                    <th scope="row" class="py-2 text-left font-medium">
                      {{
                        (zh
                          ? ['输入', '缓存读取', '缓存创建', '输出']
                          : ['Input', 'Cache read', 'Cache write', 'Output'])[i]
                      }}
                    </th>
                    <td>{{ usd(item.sale, 4) }}</td>
                    <td>{{ usd(item.cost, 4) }}</td>
                    <td
                      :class="{
                        loss:
                          item.cost &&
                          item.sale != null &&
                          item.sale < item.cost,
                      }"
                    >
                      {{
                        percent(
                          item.cost && item.sale != null
                            ? (item.sale / item.cost - 1) * 100
                            : null,
                        )
                      }}
                    </td>
                  </tr>
                </tbody>
              </table>
            </div>
            <div class="min-w-0">
              <h3 class="font-semibold">
                {{ zh ? '输入成本趋势' : 'Input cost trend' }}
                <span class="muted font-normal">{{
                  zh
                    ? '纯模型窗口 · 美元 / 百万 Token'
                    : 'Pure windows · USD / M tokens'
                }}</span>
              </h3>
              <dl
                class="mt-3 grid grid-cols-3 divide-x divide-gray-200 dark:divide-dark-600 rounded-xl bg-white dark:bg-dark-800 py-3"
              >
                <div v-for="(v, i) in r.trend" :key="i" class="text-center">
                  <dt class="muted">
                    {{ [1, 7, 30][i] }}{{ zh ? ' 天' : 'd' }}
                  </dt>
                  <dd class="mt-1 font-semibold">{{ usd(v, 4) }}</dd>
                </div>
              </dl>
              <dl class="mt-4 flex flex-wrap gap-x-5 gap-y-2 text-xs">
                <div>
                  <dt class="muted">{{ zh ? '拟合样本' : 'Samples' }}</dt>
                  <dd class="mt-1">{{ r.n }}</dd>
                </div>
                <div>
                  <dt class="muted">{{ zh ? '异常剔除' : 'Outliers' }}</dt>
                  <dd class="mt-1">{{ r.excluded }}</dd>
                </div>
                <div>
                  <dt class="muted">
                    {{ zh ? '输入成本 95% 区间' : '95% input cost interval' }}
                  </dt>
                  <dd class="mt-1">
                    {{
                      r.range
                        ? usd(r.range[0], 4) + ' – ' + usd(r.range[1], 4)
                        : '—'
                    }}
                  </dd>
                </div>
              </dl>
              <p class="muted mt-3">
                {{
                  zh
                    ? '销售均价按所选时段加权。缓存和输出成本按费用比例折算。缺少数据时显示 —。'
                    : 'Sales are period averages. Cache and output costs use price ratios. Missing values show —.'
                }}
              </p>
            </div>
          </div>
        </div>
      </div>
      <p v-else class="text-center muted pb-6">
        {{
          !selected.length
            ? zh
              ? '请选择上游账号'
              : 'Select accounts'
            : zh
              ? '该时段暂无用量'
              : 'No usage in this period'
        }}
      </p>
    </template>
    <footer class="card-footer muted">
      <div class="flex flex-wrap gap-2 items-center justify-between">
        <span>{{
          zh
            ? '按每号每月 $200 估算，1 月按 30 天计算。样本每 5 分钟更新。'
            : 'Assumes $200 per account per month. Month = 30 days. Samples update every 5 minutes.'
        }}</span>
        <button
          class="btn btn-ghost btn-sm"
          type="button"
          :aria-expanded="showMethod"
          @click="showMethod = !showMethod"
        >
          <Icon
            name="chevronRight"
            size="sm"
            class="transition-transform"
            :class="{ 'rotate-90': showMethod }"
          />{{ zh ? '计算方式与置信度' : 'Method & confidence' }}
        </button>
      </div>
      <p v-if="showMethod" class="leading-6 mt-2">
        {{
          zh
            ? '仅使用勾选账号。统计周期决定用量和销售均价，校准周期决定成本系数。溢价率 = 计费 ÷ 估算成本 − 1。订阅费按每年 52 周均摊，毛利未扣除其他费用。5% 窗口用于正式拟合，末 20% 验证。初估至少需要两个 1% 窗口。置信度取决于样本量、验证误差和估算区间。少于 5 个账号与时间分组不展示区间。'
            : 'Only checked accounts are included. The reporting period sets usage and sales, calibration sets costs. Markup = billed / cost − 1. Fees assume 52 weeks per year. Gross profit excludes other expenses. Fits reserve 20% of 5-point windows for validation. Early estimates need two 1-point windows. Confidence uses sample size, validation error and interval width. Intervals require five account/time blocks.'
        }}
      </p>
    </footer>
  </section>
</template>
<style scoped>
.cost-panel {
  container-type: inline-size;
}
.muted {
  @apply text-xs text-gray-500 dark:text-dark-300;
}
.loss {
  @apply text-red-600 dark:text-red-400;
}
.metrics {
  grid-template-columns: repeat(6, minmax(0, 1fr));
}
.summary {
  @apply grid text-right items-center gap-3 px-6 py-4;
  grid-template-columns: minmax(150px, 1.7fr) 1.3fr repeat(
      2,
      1fr
    ) 1.25fr 0.85fr 1fr;
}
.summary > :first-child {
  text-align: left;
}
.labels {
  @apply bg-gray-50 dark:bg-dark-800/50 font-medium py-3;
}
.mini {
  @apply sr-only;
}
.detail {
  grid-template-columns: 1.15fr 1fr;
}
@container (max-width: 860px) {
  .metrics {
    grid-template-columns: repeat(3, minmax(0, 1fr));
  }
  .labels {
    display: none;
  }
  button.summary {
    grid-template-columns: repeat(5, minmax(0, 1fr));
    text-align: left;
  }
  .model {
    grid-column: 1/5;
  }
  .confidence {
    grid-area: 1/5;
    text-align: right;
  }
  .mini {
    @apply not-sr-only block mb-1;
  }
}
@container (max-width: 720px) {
  .detail {
    grid-template-columns: 100%;
  }
  button.summary {
    grid-template-columns: repeat(3, minmax(0, 1fr));
  }
  .model {
    grid-column: 1/3;
  }
  .confidence {
    grid-area: 1/3;
    text-align: right;
  }
}
@container (max-width: 480px) {
  .metrics,
  button.summary {
    grid-template-columns: repeat(2, minmax(0, 1fr));
  }
  .model {
    grid-column: 1/2;
  }
  .confidence {
    grid-area: 1/2;
  }
  .card-header,
  .card-body,
  .card-footer,
  .detail,
  button.summary {
    padding: 1rem;
  }
  .detail {
    font-size: 0.8rem;
  }
  .btn-sm {
    padding: 0.45rem 0.55rem;
    font-size: 0.75rem;
  }
}
</style>
