import { apiClient } from '../client'

export type EgressDimension = 'ip' | 'account' | 'proxy' | 'model' | 'logs'
export interface EgressRow {
  key: string
  name: string
  limited: number
  attempts: number
  accounts: number
  last: string | null
}
export interface EgressReport {
  summary: EgressRow
  rows: EgressRow[]
  exits: number
  trend: { time: string; ip: string; attempts: number; limited: number }[]
  bucket: number
  start: string
  end: string
}

export async function getEgress(params: Record<string, unknown>, signal: AbortSignal) {
  const { data } = await apiClient.get<EgressReport>('/admin/ops/dashboard/egress', { params, signal })
  return data
}
