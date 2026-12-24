import { computed, ref, shallowRef, type Ref } from 'vue'
import { adminAPI } from '@/api/admin'
import { openAIPlanTypeLabel } from '@/utils/planType'
import type { WeeklyReport, WeeklyTotal } from '@/api/admin/weeklyQuota'

export function tierLabel(tier: string) {
  return openAIPlanTypeLabel(tier) || tier
}

export function orderedTiers(total?: WeeklyTotal | null) {
  const keys = Object.keys(total?.tiers ?? {})
  return ['pro', 'plus', ...keys.filter(k => k !== 'pro' && k !== 'plus').sort()]
}

export function nativeAmount(total: WeeklyTotal, tier: string) {
  return amount(Object.prototype.hasOwnProperty.call(total.tiers, tier) ? total.tiers[tier] : 0)
}

export function amount(value: number | null | undefined) {
  if (value == null) return '—'
  if (value > 0 && value < 0.0001) return '<0.0001'
  return value.toLocaleString(undefined, { minimumFractionDigits: 2, maximumFractionDigits: 4 })
}

export function usd(value: number | null | undefined) {
  if (value == null) return '—'
  return value > 0 && value < 0.0001 ? '<$0.0001' : '$' + amount(value)
}

export function useWeeklyQuota(start: Ref<string>, end: Ref<string>, granularity: Ref<'day' | 'hour'>) {
  const report = shallowRef<WeeklyReport>()
  const selected = ref<number>()
  const loading = ref(false)
  const failed = ref(false)
  const expanded = ref(false)
  const active = ref(false)
  const current = computed(() => selected.value
    ? report.value?.ranking.find(row => row.user_id === selected.value)
    : report.value?.summary)
  let seq = 0

  async function load(id?: number) {
    const request = ++seq
    loading.value = true
    failed.value = false
    selected.value = id
    try {
      const result = await adminAPI.dashboard.getWeeklyQuota({
        start_date: start.value, end_date: end.value, granularity: granularity.value, user_id: id
      })
      if (seq !== request) return
      if (id && !result.ranking.some(row => row.user_id === id)) {
        expanded.value = false
        await load()
        return
      }
      report.value = result
    } catch {
      if (seq !== request) return
      failed.value = true
      report.value = undefined
    } finally {
      if (seq === request) loading.value = false
    }
  }

  function select(id?: number) {
    const next = selected.value === id ? undefined : id
    expanded.value = !!next
    void load(next)
  }

  function setView(enabled: boolean) {
    active.value = enabled
    if (!enabled && selected.value) select()
  }

  return { report, current, selected, loading, failed, expanded, active, load, select, setView }
}
