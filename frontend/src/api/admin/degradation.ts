import { apiClient } from '../client'

export interface MonitorConfig {
  enabled: boolean
  codes: number[]
  windows: number[]
  counts: number[]
  group_window: number
  group_size: number
  group_count: number
  alert_percent: number
  parallel: number
  cooldown: number
  followup: boolean
  severe_count: number
  followup_minutes: number
  period_hours: number
  timeout: number
  recovery: number[]
  retention_days: number
}

export interface MonitorCheck {
  at: number
  reason: string
  result: string
  model: string
  effort: string
  counts: number[]
  error?: string
  runs: {
    run: number
    correct: boolean
    input_tokens: number
    output_tokens: number
    reasoning_tokens: number | null
    duration_ms: number
  }[] | null
}

export interface MonitorAccount {
  id: number
  name: string
  supported: boolean
  schedulable: boolean
  groups: string[]
  counts: number[]
  next: number
  state: {
    last?: MonitorCheck
    blocked: boolean
    unavailable: boolean
    waiting: boolean
    pending: string
    lease_until: number
    since: number
    recovered: number
    retry_at: number
    checked: number
    recovery_at: number
    follow_at: number
  }
}

export interface MonitorBoard {
  enabled: boolean
  accounts: MonitorAccount[]
  alerts: { group: string; blocked: number; total: number; critical: boolean }[]
}

const base = '/admin/accounts/degradation'
export const degradationAPI = {
  settings: async () => (await apiClient.get<{ config: MonitorConfig; defaults: MonitorConfig }>(base + '/settings')).data,
  save: async (config: MonitorConfig) => (await apiClient.put(base + '/settings', config)).data,
  board: async () => (await apiClient.get<MonitorBoard>(base + '/board')).data,
  history: async (id: number) => (await apiClient.get<MonitorCheck[]>(base + '/' + id + '/history')).data,
  action: (id: number, action: 'check' | 'release') => apiClient.post(base + '/' + id + '/' + action)
}
