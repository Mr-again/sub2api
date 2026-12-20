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
}

export interface WeeklyReport {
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
