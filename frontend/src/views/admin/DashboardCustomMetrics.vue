<script setup lang="ts">
import { toRef, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import WeeklyQuotaSummary from './WeeklyQuotaSummary.vue'
import WeeklyQuotaRanking from './WeeklyQuotaRanking.vue'
import SubscriptionApiValue from './SubscriptionApiValue.vue'
import WeeklyQuotaCosts from './WeeklyQuotaCosts.vue'
import WeeklyQuotaDetails from './WeeklyQuotaDetails.vue'
import WeeklyQuotaTrend from './WeeklyQuotaTrend.vue'
import { useWeeklyQuota } from './weeklyQuota'

const { t } = useI18n()
const props = defineProps<{ start: string; end: string; grain: 'day' | 'hour'; refresh: number }>()
const { report, selected, current, failed, expanded, loading, load, select } =
  useWeeklyQuota(toRef(props, 'start'), toRef(props, 'end'), toRef(props, 'grain'))
watch(() => [props.start, props.end, props.grain, props.refresh], () => load(selected.value), { immediate: true })
</script>
<template>
  <section class="space-y-4 rounded-2xl border border-primary-200 bg-primary-50/40 p-4 dark:border-primary-800 dark:bg-primary-950/20" aria-labelledby="custom-metrics-title">
    <h2 id="custom-metrics-title" class="text-lg font-semibold">{{ t('admin.dashboard.weekly.metricsTitle') }}</h2>
      <WeeklyQuotaSummary :report="report" :loading="loading" :failed="failed" :expanded="expanded" @toggle="expanded = !expanded">
        <WeeklyQuotaDetails v-if="report" :report="report" :current="current" />
      </WeeklyQuotaSummary>
      <WeeklyQuotaCosts v-if="report && current && !loading" :report="report" :total="current" />
      <SubscriptionApiValue :end="end" :refresh="refresh" />
      <div class="grid gap-5 xl:grid-cols-2">
        <section class="card min-w-0 space-y-3 p-4">
          <h3 class="font-semibold">{{ t('admin.dashboard.weekly.rank') }}</h3>
          <WeeklyQuotaRanking :report="report" :loading="loading" :failed="failed" :selected="selected" @select="select" />
        </section>
        <WeeklyQuotaTrend :report="report" :user="selected ? current?.name : undefined" :loading="loading" @back="select()" />
      </div>
  </section>
</template>
