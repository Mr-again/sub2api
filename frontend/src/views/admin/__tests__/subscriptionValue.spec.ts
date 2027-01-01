import { expect, it, vi } from 'vitest'
import { mount, flushPromises } from '@vue/test-utils'
import Settings from '../settings/SubscriptionApiValueSettings.vue'
import Card from '../SubscriptionApiValue.vue'

const { valueBoard, valueReport } = vi.hoisted(() => ({ valueBoard: vi.fn(), valueReport: vi.fn() }))
vi.mock('@/api/admin/subscriptionValue', () => ({ valueBoard, valueReport }))

it('keeps random selection independent for each tier and only saves on explicit click', async () => {
  const board = { config: { Enabled: false, Plus: [], Pro: [], Days: 3, Target: 5, Minimum: 1, Models: [
    { Name: 'luna6', Enabled: true, Prices: [1,2,3,4] }
  ] }, history: [], accounts: [{ ID: 19, Name: 'demo', Tier: 'plus' }] }
  valueBoard.mockImplementation(async (_, config) => structuredClone(JSON.parse(JSON.stringify({ ...board, config: config ?? board.config }))))
  const w = mount(Settings, { global: { stubs: { Toggle: true, Select: true, ConfirmDialog: true } } })
  await flushPromises()
  expect(w.text()).toContain('Plus 测试账号 · 留空随机')
  await w.get('details input[type=checkbox]').setValue(true)
  expect(w.text()).toContain('已选 1 张')
  expect(valueBoard).toHaveBeenCalledTimes(1)
  await w.get('.btn-primary').trigger('click')
  await flushPromises()
  expect(valueBoard).toHaveBeenLastCalledWith('save', expect.objectContaining({ Plus: [19], Pro: [] }))
  expect(w.text()).toContain('测算设置已保存')
  await w.get('.btn-secondary').trigger('click')
  expect(valueBoard).toHaveBeenCalledTimes(2)
  w.getComponent({name: 'ConfirmDialog'}).vm.$emit('cancel')
  await flushPromises()
  expect(valueBoard).toHaveBeenCalledTimes(2)
  w.unmount()
})
it('distinguishes missing day from weekly mock and filters without writing settings', async () => {
  valueReport.mockResolvedValue({ Cells: [{Name: 'luna6', Tier: 'pro', Day: null, Week: {
    Monthly: 257.14, Mock: true, Count: 2, Tokens: [1,2,3,0], Samples: [], Points: 5, USD: 3
  }}], Days: 3, Covered: 1 })
  const w = mount(Card, { props: {end: '2027-01-01',refresh: 0}, global: {stubs:{RouterLink:true}} })
  await flushPromises()
  expect(w.text()).toContain('测 2')
  expect(w.findAll('td')[1].text()).toBe('—')
  await w.get('td button').trigger('click')
  expect(w.text()).toContain('5.00%')
  await w.get('input').setValue(false)
  expect(w.findAll('tbody tr')).toHaveLength(0)
  expect(valueReport).toHaveBeenCalledTimes(1)
  w.unmount()
})
