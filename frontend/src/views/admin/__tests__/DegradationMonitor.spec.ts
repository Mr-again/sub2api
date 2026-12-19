import { mount, flushPromises } from '@vue/test-utils'
import { createI18n } from 'vue-i18n'
import { describe, it, expect, vi, afterEach } from 'vitest'
import DegradationBoard from '../ops/components/DegradationBoard.vue'
import DegradationSettings from '../settings/DegradationSettings.vue'
import settings from '@/i18n/locales/zh/admin/settings'

const { board, action, read, save, showError } = vi.hoisted(() => ({
  board: vi.fn(), action: vi.fn(), read: vi.fn(), save: vi.fn(), showError: vi.fn()
}))
vi.mock('@/api/admin/degradation', () => ({ degradationAPI: {board,action,settings:read,save} }))
vi.mock('@/stores', () => ({ useAppStore: () => ({ showSuccess: vi.fn(), showError }) }))
const global = {
  plugins: [createI18n({legacy:false,locale:'zh',messages:{zh:{ admin:{...settings,ops:{overview:'概览',title:'监控'}},common:{refresh:'刷新',loading:'加载中'} }}})],
  stubs: { BaseDialog:true }
}
afterEach(() => { vi.restoreAllMocks(); vi.clearAllMocks() })

describe('Degradation monitor', () => {
  it('hides the entire panel if disabled', async () => {
    board.mockResolvedValue({enabled:false,accounts:[],alerts:[]})
    const w = mount(DegradationBoard,{global})
    await flushPromises()
    expect(w.text()).toBe('')
    w.unmount()
  })
  it('distinguishes a warning from a critical alert at half isolation', async () => {
    board.mockResolvedValue({ enabled: true, accounts: [], alerts: [
      { group: 'A', total: 10, blocked: 2, critical: false },
      { group: 'B', total: 10, blocked: 5, critical: true }
    ] })
    const w = mount(DegradationBoard, { global })
    await flushPromises()
    const alerts = w.findAll('[role=alert]')
    expect(alerts).toHaveLength(2)
    expect(alerts[0].text()).toContain('A 隔离比例达到告警阈值')
    expect(alerts[1].text()).toContain('严重告警 · B 至少一半监控账号已隔离（5/10）')
    w.unmount()
  })
  it('shows one critical alert and allows explicit recheck of an unavailable account', async () => {
    board.mockResolvedValue({enabled:true,accounts:[{
      id:7,name:'oa3',supported:true,schedulable:true,groups:['A'],counts:[5,0,0],
      state:{blocked:true,unavailable:true}
    }],alerts:[{group:'A',total:1,blocked:1,critical:true}]})
    const w = mount(DegradationBoard,{global})
    await flushPromises()
    expect(w.findAll('[role=alert]')).toHaveLength(1)
    expect(w.text()).toContain('严重告警 · A 全部监控账号已隔离')
    await w.findAll('nav button')[1].trigger('click')
    expect(w.get('tbody').text()).toContain('不可用')
    await w.findAll('button').find(b=>b.text()==='立即检测')!.trigger('click')
    expect(action).toHaveBeenCalledWith(7,'check')
    w.unmount()
  })
  it('validates settings and confirms disabling isolation',async () => {
    const config = {
      enabled:true,codes:[429,503,529],windows:[2,5,15],counts:[5,8,12],parallel:10,
      group_window:5,group_size:3,group_count:4,alert_percent:20,cooldown:30,
      period_hours:24,timeout:180,retention_days:30,followup:true,severe_count:20,followup_minutes:60,recovery:[3,60,180,1440]
    }
    read.mockResolvedValue({config,defaults:{...config,enabled:false}})
    const w = mount(DegradationSettings,{global})
    await flushPromises()
    const submit = w.findAll('button').at(-1)!
    const field = w.findAll('input[type=number]').find(el=>el.attributes('max')==='100')!
    expect((field.element as HTMLInputElement).value).toBe('20')
    await field.setValue(0)
    await submit.trigger('click')
    expect(showError).toHaveBeenCalledOnce()
    expect(save).not.toHaveBeenCalled()
    await field.setValue(25)
    await submit.trigger('click')
    await flushPromises()
    expect(save).toHaveBeenCalledWith(expect.objectContaining({parallel:10,alert_percent:25}))
    vi.spyOn(window,'confirm').mockReturnValue(false)
    await w.get('[role=switch]').trigger('click')
    await submit.trigger('click')
    expect(window.confirm).toHaveBeenCalledOnce()
    expect(save).toHaveBeenCalledOnce()
    w.unmount()
  })
})
