<template>
  <section class="card mt-5 space-y-5 p-5" @keydown.enter.prevent>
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
        <label v-if="hasSecret"><input v-model="clearSecret" type="checkbox" /> 移除已保存的签名密钥</label>
      </div>
      <h3 class="border-t pt-4 font-semibold">用量统计监控</h3>
      <label class="block"><input v-model="cfg.OpenAIOAuth" type="checkbox" /> OpenAI / OAuth（主额度）</label>
      <p class="text-sm text-gray-500">仅统计开启调度的账号。隔离、异常或取数失败的账号可用额度按零计算。5 小时与 7 天分别统计。</p>
      <h4 class="font-medium">账号档位换算</h4>
      <p class="text-sm text-gray-500">以所选基准档位的满额为 1 单位，为各档填写相对额度。缺比例的账号会列在预览和日报中；补齐后才会判断扩容告警。</p>
      <div v-for="(row,i) in tiers" :key="i" class="flex flex-wrap items-center gap-2">
        <input v-model.trim="row.name" list="feishu-plans" class="input max-w-48" aria-label="档位" placeholder="档位标识" />
        <input v-model.number="row.weight" class="input max-w-32" type="number" min="0.000001" step="any" aria-label="满额单位数" />
        <span>单位</span><button type="button" class="btn btn-secondary" @click="tiers.splice(i,1)">移除</button>
      </div>
      <datalist id="feishu-plans"><option value="plus">Plus</option><option value="prolite">Pro 100</option><option value="pro">Pro 200</option><option value="promax">Pro 500</option></datalist>
      <button type="button" class="btn btn-secondary" @click="tiers.push({name:'',weight:1})">添加档位</button>
      <div class="grid gap-4 border-t pt-4 sm:grid-cols-3">
        <label><input v-model="cfg.Daily" type="checkbox" /> 每日额度卡片</label>
        <label>发送时间<input v-model="cfg.Clock" class="input mt-1" type="time" /></label>
        <label>时区<input v-model.trim="cfg.Zone" class="input mt-1" /></label>
      </div>
      <label class="block"><input v-model="cfg.Alert" type="checkbox" /> 低额度告警与恢复提醒</label>
      <div class="grid gap-4 sm:grid-cols-4">
        <label>告警窗口<select v-model="cfg.Window" class="input mt-1"><option value="7d">7 天</option><option value="5h">5 小时</option></select></label>
        <label>可用低于（%）<input v-model.number="cfg.Low" class="input mt-1" type="number" step="any" /></label>
        <label>恢复至（%）<input v-model.number="cfg.Recovery" class="input mt-1" type="number" step="any" /></label>
        <label>检查间隔（分钟）<input v-model.number="cfg.Interval" class="input mt-1" type="number" min="1" max="1440" /></label>
      </div>
      <div class="flex flex-wrap gap-2">
        <button type="button" class="btn btn-primary" :disabled="busy" @click="act('save')">保存飞书设置</button>
        <button type="button" class="btn btn-secondary" :disabled="busy" @click="act('preview')">预览当前规则</button>
        <button type="button" class="btn btn-secondary" :disabled="busy || !hasWebhook" @click="act('test')">发送测试卡片</button>
      </div>
      <p v-if="delivery" class="text-sm">最近投递　{{ delivery }}</p>
      <pre v-if="preview" class="whitespace-pre-wrap rounded bg-gray-50 p-3 dark:bg-dark-800">{{ preview }}</pre>
    </template>
    <button v-else-if="message" class="btn btn-secondary" type="button" @click="load">重新加载</button>
    <p role="status">{{ busy ? '处理中…' : message }}</p>
  </section>
</template>
<script setup lang="ts">
import { onMounted, ref } from 'vue'
import { apiClient } from '@/api/client'
import Toggle from '@/components/common/Toggle.vue'
import { extractApiErrorMessage } from '@/utils/apiError'

interface Config {
  Enabled:boolean; OpenAIOAuth:boolean; Webhook:string; Secret:string; Daily:boolean; Clock:string; Zone:string
  Alert:boolean; Window:string; Low:number; Recovery:number; Interval:number; Weights:Record<string,number>
}
interface Settings { Config:Config; HasWebhook:boolean; HasSecret:boolean; Delivery:string }
const base='/admin/accounts/feishu'
const cfg=ref<Config>(), tiers=ref<{name:string;weight:number}[]>([])
const hasWebhook=ref(false),hasSecret=ref(false),clearSecret=ref(false),busy=ref(false)
const delivery=ref(''),message=ref(''),preview=ref('')
function apply(data:Settings){
  cfg.value=data.Config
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
