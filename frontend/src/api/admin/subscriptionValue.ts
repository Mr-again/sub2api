import { apiClient } from '../client'

export type ValueTier = 'plus' | 'pro'
export interface ValueConfig {
  Revision: number
  Enabled: boolean
  SameDay: boolean
  Zone: string
  PriceVersion: string
  Days: number
  Minimum: number
  Target: number
  StartHour: number
  EndHour: number
  MaxRequests: number
  Turns: number
  Lines: number
  DailyLimit: number | null
  WeeklyLimit: number | null
  Plus: number[]
  Pro: number[]
  Models: { Name: string; ID: string; Enabled: boolean; Prices: number[] }[]
}
export interface ValueBoard {
  config: ValueConfig
  accounts: { ID: number; Name: string; Tier: ValueTier }[]
  history: { id: number; model: string; account_id: number; tier: ValueTier; started: string; ended: string | null; status: string; spent: number; requests: number }[]
  status: string
  manual: boolean
}
export interface ValueSummary {
  Monthly: number
  USD: number
  Points: number
  Count: number
  Requests: number
  Accounts: number
  Days: number
  Mock: boolean
  ProxyLoad: boolean
  Tokens: number[]
  Samples: { Account: number; Start: string; End: string; Model: string; Requests: number; Points: number }[]
}
export interface ValueCell {
  Name: string
  Tier: ValueTier
  Last: string
  Due: string
  Reason: string
  Covered: boolean
  Day: ValueSummary | null
  Week: ValueSummary | null
}
export interface ValueReport {
  Date: string
  Zone: string
  PriceVersion: string
  Days: number
  Minimum: number
  Covered: number
  SameDay: boolean
  Cells: ValueCell[]
}
const url = '/admin/accounts/subscription-value'
export async function valueBoard(action: 'load' | 'save' | 'run' | 'cancel', cfg?: ValueConfig) {
  if (action === 'save') return (await apiClient.put<ValueBoard>(url, cfg)).data
  if (action === 'load') return (await apiClient.get<ValueBoard>(url)).data
  return (await apiClient.post<ValueBoard>(url + '/' + action)).data
}
export async function valueReport(end: string) {
  return (await apiClient.get<ValueReport>('/admin/dashboard/subscription-api-value', {
    params: { end_date: end }, timeout: 90000
  })).data
}
