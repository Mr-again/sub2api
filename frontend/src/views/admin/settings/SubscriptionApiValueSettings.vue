<script setup lang="ts">
import { computed, onMounted, ref } from 'vue'
import Toggle from '@/components/common/Toggle.vue'
import { valueBoard, type ValueBoard, type ValueConfig } from '@/api/admin/subscriptionValue'
import { extractApiErrorMessage } from '@/utils/apiError'

const state = ref<ValueBoard>()
const cfg = ref<ValueConfig>()
const busy = ref(false)
const message = ref('')
const error = ref('')
const pools = [{ key: 'Plus', tier: 'plus', name: 'Plus' }, { key: 'Pro', tier: 'pro', name: 'Pro 200' }] as const
const prices = ['非缓存输入', '输出', '缓存读取', '缓存写入']
const advanced = [
  ['StartHour', '开始小时', 0, 23], ['EndHour', '结束小时（不含）', 1, 24],
  ['MaxRequests', '每次最多请求', 1, 200], ['Turns', '每会话轮数', 2, 12],
  ['Lines', '合成数据行数', 10, 500]
] as const
const count = computed(() => cfg.value?.Models.filter(m => m.Enabled).length ?? 0)
const dirty = computed(() => JSON.stringify(state.value?.config) !== JSON.stringify(cfg.value))
async function execute(action: 'load' | 'save' | 'run' | 'cancel') {
  if (busy.value) return
  if (action === 'run' && !window.confirm('检查并补测一个缺失组合，将实际消耗订阅额度并临时隔离测试账号。继续吗？')) return
  if (action === 'save' && cfg.value?.Enabled && !state.value?.config.Enabled &&
      !window.confirm('开启自动补样会实际消耗订阅额度。未指定账号的档位将随机隔离可用账号。确认开启？')) return
  busy.value = true
  error.value = message.value = ''
  try {
    const data = await valueBoard(action, cfg.value)
    data.config.DailyLimit ||= null
    data.config.WeeklyLimit ||= null
    if (!cfg.value || action === 'save' || !dirty.value) cfg.value = JSON.parse(JSON.stringify(data.config))
    state.value = data
    message.value = { load: '', save: '测算设置已保存', run: '已提交补样检查', cancel: '已请求取消，自动补样暂停 30 分钟' }[action]
  } catch (e) {
    error.value = extractApiErrorMessage(e, '测算设置操作失败')
  } finally { busy.value = false }
}
function clearLimit(key: 'DailyLimit' | 'WeeklyLimit', e: Event) {
  if (cfg.value) cfg.value[key] = Number((e.target as HTMLInputElement).value) || null
}
onMounted(async () => {
  await execute('load')
  if (window.location.hash === '#subscription-value') document.getElementById('subscription-value')?.scrollIntoView({ block: 'start' })
})
</script>
<template>
  <section id="subscription-value" class="card scroll-mt-36 mt-5 space-y-5 p-5 text-sm text-gray-900 dark:text-gray-100" @keydown.enter.prevent>
    <div class="flex flex-wrap items-center justify-between gap-2">
      <h2 class="text-lg font-semibold">单模型月订阅 API 等值</h2>
      <div v-if="cfg" class="flex items-center gap-2">自动补样<Toggle v-model="cfg.Enabled" aria-label="自动补样" /></div>
    </div>
    <template v-if="cfg && state">
      <p class="text-gray-500">优先使用真实流量。补测会消耗订阅额度，测试账号将暂停接收用户请求。关闭后仍可查看自然样本。</p>
      <div class="flex flex-wrap gap-5">
        <label v-for="m in cfg.Models" :key="m.Name" class="flex items-center gap-2"><input v-model="m.Enabled" type="checkbox" />{{ m.Name }}</label>
      </div>
      <div class="grid gap-4 sm:grid-cols-2 xl:grid-cols-4">
        <label>覆盖周期（天）<input v-model.number="cfg.Days" class="input mt-1" type="number" min="1" max="7" /></label>
        <label>覆盖方式<select v-model="cfg.SameDay" class="input mt-1"><option :value="false">滚动覆盖</option><option :value="true">同日齐全</option></select></label>
        <label>每模型每档最低样本数<input v-model.number="cfg.Minimum" class="input mt-1" type="number" min="1" max="5" /></label>
        <label>单次目标（周额度百分点）<input v-model.number="cfg.Target" class="input mt-1" type="number" min="1" max="10" /></label>
      </div>
      <div class="grid items-start gap-5 sm:grid-cols-2">
        <details v-for="p in pools" :key="p.key" class="rounded-lg border border-gray-200 p-3 dark:border-dark-600">
          <summary class="cursor-pointer">{{ p.name }} 测试账号 · {{ cfg[p.key].length ? '已选 ' + cfg[p.key].length + ' 张' : '留空随机' }}</summary>
          <div class="mt-3 max-h-48 space-y-2 overflow-y-auto">
            <p class="text-xs text-gray-500">未选择时，从本档可用账号中随机抽取。已选择时仅在所选范围内抽取。</p>
            <label v-for="a in state.accounts.filter(a => a.Tier === p.tier)" :key="a.ID" class="flex items-center gap-2 break-all">
              <input v-model="cfg[p.key]" type="checkbox" :value="a.ID" />#{{ a.ID }} {{ a.Name }}
            </label>
            <button type="button" class="text-primary-600" @click="cfg[p.key] = []">清空选择</button>
          </div>
        </details>
      </div>
      <details class="space-y-4">
        <summary class="cursor-pointer font-medium">高级设置 · 价格、时段、测试上限和模拟负载</summary>
        <div class="grid gap-3 sm:grid-cols-2 lg:grid-cols-3">
          <label>业务时区<input v-model.trim="cfg.Zone" class="input mt-1" /></label>
          <label>价格版本<input v-model.trim="cfg.PriceVersion" class="input mt-1" /></label>
          <label v-for="[key,label,min,max] in advanced" :key="key">{{ label }}<input v-model.number="cfg[key]" class="input mt-1" type="number" :min="min" :max="max" /></label>
          <label v-for="key in (['DailyLimit', 'WeeklyLimit'] as const)" :key="key">单账号{{ key === 'DailyLimit' ? '当天' : '近 168 小时' }}测试上限（点）<input :value="cfg[key]" class="input mt-1" type="number" min="0" max="100" step="any" placeholder="留空不限制" @input="clearLimit(key,$event)" /></label>
        </div>
        <p class="text-xs text-gray-500">仅统计测试消耗，含预热及失败。1 点等于该账号整周额度的 1%。启动前额外预留 2 点。</p>
        <p>API 基准价（美元 / 百万 Token）· 按当前版本重算历史样本</p>
        <div v-for="m in cfg.Models" :key="m.Name" class="grid grid-cols-2 gap-2 lg:grid-cols-6">
          <label class="col-span-2">{{ m.Name }} 上游 ID<input v-model.trim="m.ID" class="input mt-1" /></label>
          <label v-for="(label,i) in prices" :key="label">{{ label }}<input v-model.number="m.Prices[i]" class="input mt-1" type="number" min="0" step="any" /></label>
        </div>
      </details>
      <p v-if="cfg.Enabled" class="text-amber-700 dark:text-amber-300">每天 {{ cfg.StartHour }} 时至 {{ cfg.EndHour }} 时检查缺口（{{ cfg.Zone }}），留空的档位会随机占用可用账号。任务失败且已发出请求时，当天不再自动重试该组合。</p>
      <p class="rounded-lg bg-primary-50 p-3 dark:bg-primary-950/30">共 {{ count * 2 }} 个组合 · 全部缺样时，每档每周期预计消耗 {{ count * cfg.Target * cfg.Minimum }} 个周额度百分点，未计预热和失败。</p>
      <div class="flex flex-wrap items-center gap-3">
        <button type="button" class="btn btn-primary" :disabled="busy || !dirty || !count" @click="execute('save')">保存测算设置</button>
        <button type="button" class="btn btn-secondary" :disabled="busy || dirty || state.manual || state.history.some(j => !j.ended)" @click="execute('run')">补测一个缺口</button>
        <button type="button" class="btn btn-secondary" :disabled="busy" @click="execute('cancel')">取消并暂停 30 分钟</button>
      </div>
      <p v-if="message" role="status" class="text-emerald-600">{{ message }}</p>
      <div class="flex flex-wrap items-center justify-between gap-2 border-t pt-4 dark:border-dark-600">
        <strong>最近任务 · {{ state.manual ? '等待执行' : state.status || '暂无调度记录' }}</strong>
        <button type="button" class="text-primary-600" :disabled="busy" @click="execute('load')">刷新记录</button>
      </div>
      <div class="max-h-56 overflow-auto">
        <div v-for="j in state.history" :key="j.id" class="flex flex-wrap justify-between gap-2 py-2 text-xs">
          <span>{{ new Date(j.started).toLocaleString() }} · #{{ j.account_id }} · {{ j.tier === 'pro' ? 'Pro 200' : 'Plus' }} · {{ j.model }}</span>
          <span>{{ j.status }} · {{ j.ended ? j.spent.toFixed(2) + ' 点 · ' + j.requests + ' 次请求' : '已隔离' }}</span>
        </div>
      </div>
    </template>
    <p v-if="error" role="alert" class="text-red-600">{{ error }} <button type="button" @click="execute('load')">重新加载</button></p>
  </section>
</template>
