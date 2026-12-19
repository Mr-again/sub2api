<template>
  <div v-if="config" class="card space-y-6 p-5" @keydown.enter.prevent="save">
    <div class="flex items-center justify-between gap-4">
      <div>
        <h2 class="text-lg font-semibold">{{ label('title') }}</h2>
        <p class="mt-1 text-sm text-gray-500 dark:text-gray-400">{{ label('description') }}</p>
      </div>
      <Toggle v-model="config.enabled" :aria-label="label('title')" :disabled="saving" />
    </div>
    <fieldset :disabled="saving" class="space-y-5">
      <div class="rounded-lg bg-gray-50 p-4 text-sm dark:bg-dark-800">
        <div class="font-medium">GPT-6.3-Astra · medium</div>
        <p class="mt-1 text-gray-500 dark:text-gray-400">{{ label('policy') }}</p>
      </div>
      <div class="flex flex-wrap items-center gap-4">
        <h3 class="font-semibold">{{ label('codes') }}</h3>
        <label v-for="code in [429,503,529]" :key="code" class="flex items-center gap-2">
          <input v-model="config.codes" type="checkbox" :value="code" class="rounded text-primary-600" />
          {{ code }}
        </label>
      </div>
      <div class="grid gap-3 sm:grid-cols-3">
        <div v-for="(_,i) in config.windows" :key="i" class="rounded-xl border border-gray-200 p-3 dark:border-dark-600">
          <div class="mb-2 font-medium">{{ label(['burst','frequent','sustained'][i]) }}</div>
          <div class="grid grid-cols-2 gap-2">
            <label class="text-xs">{{ label('minutes') }}
              <input v-model.number="config.windows[i]" type="number" min="1" max="60" class="input mt-1" />
            </label>
            <label class="text-xs">{{ label('threshold') }}
              <input v-model.number="config.counts[i]" type="number" min="2" max="10000" class="input mt-1" />
            </label>
          </div>
        </div>
      </div>
      <div v-for="section in sections" :key="section.title" class="border-t border-gray-200 pt-4 dark:border-dark-600">
        <div class="mb-3 flex items-center gap-3">
          <h3 class="font-semibold">{{ label(section.title) }}</h3>
          <Toggle v-if="section.title === 'followup'" v-model="config.followup" :aria-label="label('followup')" />
        </div>
        <div v-if="section.title !== 'followup' || config.followup" class="grid gap-3 sm:grid-cols-2 lg:grid-cols-3">
          <label v-for="[field,min,max] in section.fields" :key="field" class="text-sm">
            {{ label(field) }}
            <input v-model.number="config[field]" type="number" :min="min" :max="max" class="input mt-1" />
          </label>
        </div>
      </div>
      <div>
        <h3 class="font-semibold">{{ label('recovery') }}</h3>
        <p class="my-2 text-sm text-gray-500 dark:text-gray-400">{{ label('recoveryHint') }}</p>
        <div class="grid grid-cols-2 gap-3 sm:grid-cols-4">
          <label v-for="(_,i) in config.recovery" :key="i" class="text-xs">
            #{{ i+1 }} · {{ label('minutes') }}
            <input v-model.number="config.recovery[i]" type="number" min="1" max="1440" class="input mt-1" />
          </label>
        </div>
      </div>
      <div class="flex justify-end gap-3">
        <button type="button" class="btn btn-secondary" @click="reset">{{ label('defaults') }}</button>
        <button type="button" class="btn btn-primary" @click="save">{{ t('admin.settings.saveSettings') }}</button>
      </div>
    </fieldset>
  </div>
  <button v-else-if="failed" type="button" class="btn btn-secondary" @click="load">{{ t('admin.accounts.retry') }}</button>
  <p v-else>{{ t('common.loading') }}</p>
</template>

<script setup lang="ts">
import { onMounted, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import Toggle from '@/components/common/Toggle.vue'
import { useAppStore } from '@/stores'
import { degradationAPI, type MonitorConfig } from '@/api/admin/degradation'

const { t } = useI18n()
const label = (key: string) => t('admin.settings.degradation.' + key)
const app = useAppStore()
const config = ref<MonitorConfig>()
const failed = ref(false)
const saving = ref(false)
let defaults: MonitorConfig
let enabled = false
const sections = [
  { title: 'groupRule', fields: [['group_window',1,60],['group_size',2,1000],['group_count',2,10000]] },
  { title: 'limits', fields: [['parallel',1,50],['period_hours',1,24],['cooldown',1,1440],['timeout',10,600],['retention_days',1,365],['alert_percent',1,100]] },
  { title: 'followup', fields: [['severe_count',2,10000],['followup_minutes',1,1440]] }
] as const

async function load() {
  failed.value = false
  try {
    const data = await degradationAPI.settings()
    defaults = data.defaults
    enabled = data.config.enabled
    config.value = data.config
  } catch {
    failed.value = true
    app.showError(label('failure'))
  }
}
function reset() {
  config.value = { ...structuredClone(defaults), enabled: !!config.value?.enabled }
}
async function save() {
  const c = config.value
  if (!c || saving.value) return
  const valid = (v: number, min: number, max: number) => Number.isInteger(v) && v >= min && v <= max
  const ascending = (values: number[], max: number) => values.every((n,i) => valid(n,1,max) && (!i || n > values[i-1]))
  if (!c.codes.length || !ascending(c.windows,60) || !ascending(c.recovery,1440) ||
      !c.counts.every(n => valid(n,2,10000)) ||
      sections.some(section => section.fields.some(([field,min,max]) => !valid(c[field],min,max)))) {
    app.showError(label('invalid'))
    return
  }
  if (enabled && !c.enabled && !window.confirm(label('disable'))) return
  saving.value = true
  try {
    await degradationAPI.save(c)
    enabled = c.enabled
    app.showSuccess(label('saved'))
  } catch {
    app.showError(label('failure'))
  } finally {
    saving.value = false
  }
}
onMounted(load)
</script>
