<template>
  <section class="card mt-5 space-y-6 p-5 text-sm text-gray-900 dark:text-gray-100" @keydown.enter.prevent>
    <div class="flex items-center justify-between">
      <h2 class="text-lg font-semibold">飞书通知</h2>
      <Toggle v-if="cfg" v-model="cfg.Enabled" aria-label="启用飞书通知" />
    </div>
    <template v-if="cfg">
      <div class="grid gap-4 sm:grid-cols-2">
        <label>群机器人 Webhook
          <input v-model.trim="cfg.Webhook" class="input mt-1" type="password" autocomplete="new-password" :placeholder="hasWebhook ? '已保存，留空保留' : 'https://open.feishu.cn/open-apis/bot/v2/hook/…'" />
        </label>
        <label>签名密钥（可选）
          <input v-model.trim="cfg.Secret" class="input mt-1" type="password" autocomplete="new-password" :placeholder="hasSecret ? '已保存，留空保留' : '填入机器人签名密钥'" />
        </label>
        <div v-if="hasSecret" class="flex items-center justify-between gap-4">移除已保存的签名密钥<Toggle v-model="clearSecret" aria-label="移除已保存的签名密钥" /></div>
      </div>
      <div class="space-y-2 border-t border-gray-200 pt-5 dark:border-dark-600">
        <div class="flex items-center justify-between gap-4">
          <h3 class="font-semibold">Sub2API 版本升级提醒</h3>
          <Toggle v-model="cfg.VersionNotify" aria-label="启用版本升级提醒" />
        </div>
        <p class="text-sm text-gray-600 dark:text-gray-400">每天北京时间 09:00 检查上游正式版和公司部署分支。有更新时向本群发送一张卡片，不自动升级。</p>
        <p v-if="cfg.VersionNotify && !cfg.Enabled" class="text-amber-600">请同时开启飞书通知总开关。</p>
        <p v-if="versionStatus" class="text-sm">最近检查　{{ versionStatus }}</p>
      </div>
      <div class="space-y-3 border-t border-gray-200 pt-5 dark:border-dark-600"><h3 class="font-semibold">用量统计监控</h3>
      <div class="flex items-center justify-between gap-4"><span>OpenAI / OAuth（主额度）</span><Toggle v-model="cfg.OpenAIOAuth" aria-label="监控 OpenAI OAuth 主额度" /></div>
      <p class="text-sm text-gray-600 dark:text-gray-400">仅统计开启调度的账号。隔离、异常或取数失败的账号可用额度按零计算。5 小时与 7 天分别统计。</p>
      </div><div class="space-y-3"><h3 class="font-semibold">账号档位换算</h3>
      <p class="text-sm text-gray-600 dark:text-gray-400">以所选基准档位的满额为 1 单位，为各档填写相对额度。所有档位都配置比例后才会判断扩容告警。</p>
      <div v-for="(row,i) in tiers" :key="i" class="flex flex-wrap items-center gap-2">
        <Select v-model="row.name" class="w-48 max-w-full" aria-label="档位" placeholder="选择档位" :options="planOptions" searchable creatable creatable-prefix="使用标识" />
        <input v-model.number="row.weight" class="input max-w-32" type="number" min="0.000001" step="any" aria-label="满额单位数" />
        <span>单位</span><button type="button" class="btn btn-secondary" @click="tiers.splice(i,1)">移除</button>
      </div>
      <button type="button" class="btn btn-secondary" @click="tiers.push({name:'',weight:1})">添加档位</button>
      </div><div class="space-y-3 border-t border-gray-200 pt-5 dark:border-dark-600">
        <div class="flex items-center justify-between gap-4"><h3 class="font-semibold">每日额度卡片</h3><Toggle v-model="cfg.Daily" aria-label="每日额度卡片" /></div><div class="grid gap-4 sm:grid-cols-2">
        <label>发送时间<input v-model="cfg.Clock" class="input mt-1" type="time" /></label>
        <label>时区<input v-model.trim="cfg.Zone" class="input mt-1" /></label>
      </div>
      </div><div class="space-y-3 border-t border-gray-200 pt-5 dark:border-dark-600"><div class="flex items-center justify-between gap-4"><h3 class="font-semibold">低额度告警与恢复提醒</h3><Toggle v-model="cfg.Alert" aria-label="低额度告警与恢复提醒" /></div>
      <div class="grid gap-4 sm:grid-cols-4">
        <div><label for='feishu-window'>告警窗口</label><Select id='feishu-window' v-model='cfg.Window' class='mt-1' aria-label='告警窗口' :options="[{value:'7d',label:'7 天'},{value:'5h',label:'5 小时'}]" /></div>
        <label>可用低于（%）<input v-model.number="cfg.Low" class="input mt-1" type="number" step="any" /></label>
        <label>恢复至（%）<input v-model.number="cfg.Recovery" class="input mt-1" type="number" step="any" /></label>
        <label>检查间隔（分钟）<input v-model.number="cfg.Interval" class="input mt-1" type="number" min="1" max="1440" /></label>
      </div>
      </div><div class="flex flex-wrap justify-end gap-2 border-t border-gray-200 pt-4 dark:border-dark-600">
        <button type="button" class="btn btn-primary" :disabled="busy" @click="act('save')">保存飞书设置</button>
        <button type="button" class="btn btn-secondary" :disabled="busy" @click="act('preview')">预览当前规则</button>
        <button type="button" class="btn btn-secondary" :disabled="busy || !hasWebhook" @click="act('test')">发送测试卡片</button>
      </div>
      <p v-if="delivery" class="text-sm">最近投递　{{ delivery }}</p>
      <pre v-if="preview" class="whitespace-pre-wrap rounded bg-gray-50 p-3 dark:bg-dark-800">{{ preview }}</pre>
    </template>
    <button v-else-if="message" class="btn btn-secondary" type="button" @click="load">重新加载</button>
    <p v-if="busy || message" role="status">{{ busy ? '处理中…' : message }}</p>
  </section>
</template>
<script setup lang="ts">
import { onMounted, ref } from 'vue'
import { apiClient } from '@/api/client'
import Select from '@/components/common/Select.vue'
import { openAIPlanTypeLabel } from '@/utils/planType'
import Toggle from '@/components/common/Toggle.vue'
import { extractApiErrorMessage } from '@/utils/apiError'

interface Config {
  Enabled:boolean; VersionNotify:boolean; OpenAIOAuth:boolean; Webhook:string; Secret:string; Daily:boolean; Clock:string; Zone:string
  Alert:boolean; Window:string; Low:number; Recovery:number; Interval:number; Weights:Record<string,number>
}
interface Settings { Config:Config; HasWebhook:boolean; HasSecret:boolean; Delivery:string; VersionStatus?:string }
const planOptions = ['plus', 'prolite', 'pro', 'promax'].map(value => ({ value, label: openAIPlanTypeLabel(value) }))
const base='/admin/accounts/feishu'
const cfg=ref<Config>(), tiers=ref<{name:string;weight:number}[]>([])
const hasWebhook=ref(false),hasSecret=ref(false),clearSecret=ref(false),busy=ref(false)
const versionStatus=ref('')
const delivery=ref(''),message=ref(''),preview=ref('')
function apply(data:Settings){
  cfg.value={...data.Config,VersionNotify:!!data.Config.VersionNotify}
  versionStatus.value=data.VersionStatus ?? ''
  tiers.value=Object.entries(data.Config.Weights ?? {}).map(([name,weight])=>({name,weight}))
  hasWebhook.value=data.HasWebhook
  hasSecret.value=data.HasSecret
  clearSecret.value=false
  delivery.value=data.Delivery
}
async function load(){
  try{apply((await apiClient.get<Settings>(base+'/settings')).data);message.value=''}
  catch(e){message.value=extractApiErrorMessage(e,'加载飞书设置失败')}
}
async function act(action:'save'|'preview'|'test'){
  if(!cfg.value || busy.value)return
  busy.value=true
  message.value=''
  try{
    const weights=Object.fromEntries(tiers.value.map(r=>[r.name,r.weight]))
    if(action!=='test' && Object.keys(weights).length!==tiers.value.length)throw new Error('档位名称重复')
    if(action==='save'){
      apply((await apiClient.put<Settings>(base+'/settings',{Config:{...cfg.value,Weights:weights},ClearSecret:clearSecret.value})).data)
      preview.value='';message.value='已保存'
    }else if(action==='preview'){
      preview.value=(await apiClient.post<string>(base+'/preview',{OpenAIOAuth:cfg.value.OpenAIOAuth,Weights:weights},{timeout:240000})).data
    }else{
      await apiClient.post(base+'/test');message.value='测试卡片已送达'
      delivery.value=(await apiClient.get<Settings>(base+'/settings')).data.Delivery
    }
  }catch(e){message.value=extractApiErrorMessage(e,'操作失败')}
  finally{busy.value=false}
}
onMounted(load)
</script>
