import { apiClient } from '../client'

export interface WeeklyTotal {
  user_id: number | null
  name: string
  tiers: Record<string, number | null>
  requests: number
  pending: number
  provisional: number
  unconverted: number
  inferred: number
  equivalent: number | null
  pro_usd?: number | null
  model_usd?: number | null
  model_requests?: number
  paired_requests?: number
  paired_pro_usd?: number | null
  paired_model_usd?: number | null
}

export interface WeeklyReport {
  model_prices?: {
    tier: string
    model: string
    model_segment: string | null
    requests: number
    priced: number
    usd: number | null
    usd_per_million: number | null
    cache_share: number | null
    input_price: number | null
    output_price: number | null
    cache_read_price: number | null
    cache_write_price: number | null
  }[]
  updated_at: string | null
  summary: WeeklyTotal | null
  ranking: WeeklyTotal[]
  top: { date: string; user_id: number; name: string; equivalent: number | null }[]
  trend: { date: string; tier: string; equivalent: number | null }[]
  details: {
    starts: string
    ends: string
    segment: string | null
    tier: string
    account_id: number
    account: string
    model: string
    basis: 'pending_edge' | 'pending_shared' | 'single_mixed' | 'approximate' | 'pending' | 'shared' | 'observed' | 'unassigned' | 'provisional'
    native: number | null
    equivalent: number | null
    requests: number
    inferred: boolean
  }[]
}

export async function getWeeklyQuota(params: {
  start_date: string
  end_date: string
  granularity: 'day' | 'hour'
  user_id?: number
}): Promise<WeeklyReport> {
  const { data } = await apiClient.get<WeeklyReport>('/admin/dashboard/weekly-quota', { params })
  return data
}
