import { mount, flushPromises } from '@vue/test-utils'
import { expect, it, vi } from 'vitest'
import FeishuSettings from '../settings/FeishuSettings.vue'
const api = vi.hoisted(() => ({get:vi.fn(),post:vi.fn(),put:vi.fn()}))
vi.mock('@/api/client',()=>({apiClient:api}))
it('previews editable weights without saving credentials and reports successful test delivery',async()=>{
  api.get.mockResolvedValue({data:{Config:{Enabled:false,Daily:true,Alert:false,Window:"7d",OpenAIOAuth:true,Weights:{plus:1},Webhook:'',Secret:''},HasWebhook:true,HasSecret:false}})
  api.post.mockResolvedValue({data:'可用 8 单位'})
  const view=mount(FeishuSettings,{global:{stubs:{Select:true}}})
  await flushPromises()
  await view.get('input[aria-label="满额单位数"]').setValue(8)
  const button=(text:string)=>view.findAll('button').find(b=>b.text()===text)!
  await button('预览当前规则').trigger('click')
  await flushPromises()
  expect(api.post).toHaveBeenCalledWith('/admin/accounts/feishu/preview',{OpenAIOAuth:true,Weights:{plus:8}},{timeout:240000})
  expect(view.text()).toContain('可用 8 单位')
  expect(api.put).not.toHaveBeenCalled()
  await button('发送测试卡片').trigger('click')
  await flushPromises()
  expect(view.text()).toContain('测试卡片已送达')
})

it('saves upgrade reminders independently of the daily quota card', async () => {
  const Config = { Enabled: true, Daily: false, Alert: false, Weights: {}, Webhook: '', Secret: '' }
  api.get.mockResolvedValue({ data: { Config, VersionStatus: '已是最新版本' } })
  api.put.mockResolvedValue({ data: { Config: { ...Config, VersionNotify: true } } })
  const view = mount(FeishuSettings, { global: { stubs: { Select: true } } })
  await flushPromises()
  expect(view.text()).toContain('已是最新版本')
  const toggle = view.get('[aria-label="启用版本升级提醒"]')
  expect(toggle.attributes('aria-checked')).toBe('false')
  await toggle.trigger('click')
  await view.findAll('button').find(b => b.text() === '保存飞书设置')!.trigger('click')
  await flushPromises()
  expect(api.put).toHaveBeenCalledWith('/admin/accounts/feishu/settings', {
    Config: { ...Config, VersionNotify: true }, ClearSecret: false
  })
})
