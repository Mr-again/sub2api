import { flushPromises, mount } from '@vue/test-utils'
import { describe, expect, it, vi } from 'vitest'
import { getEgress, type EgressReport } from '@/api/admin/egress'
import OpsEgressReport from '../OpsEgressReport.vue'

vi.mock('@/api/admin/egress', () => ({ getEgress: vi.fn() }))
vi.mock('vue-i18n', () => ({ useI18n: () => ({ t: (key: string) => key }) }))
vi.mock('vue-chartjs', () => ({ Line: { template: '<span />' } }))

const row = { key: '203.0.113.1', name: 'exit', attempts: 100, limited: 5, accounts: 2, last: null }
const report: EgressReport = {
  summary: { ...row, attempts: 250, limited: 20 },
  rows: [row, { ...row, key: 'unknown', attempts: 150, limited: 15 }],
  exits: 1, bucket: 60, start: '', end: '', trend: []
}

describe('OpsEgressReport', () => {
  it('distinguishes 429 share from rate and opens the original IP key', async () => {
    vi.mocked(getEgress).mockResolvedValue(report)
    const view = mount(OpsEgressReport, { props: { params: { group_id: 3 }, refresh: 1 } })
    await flushPromises()
    const first = view.get('tbody tr')
    expect(first.text()).toContain('5.00%')
    expect(first.text()).toContain('25.00%')
    await first.get('button').trigger('click')
    expect(view.emitted('select')).toEqual([[row.key]])
    expect(view.text()).toContain('admin.ops.egress.unknown')
    const tabs = view.findAll('button[aria-pressed]')
    expect(tabs.map(tab => tab.text())).toEqual(['admin.ops.egress.ip', 'admin.ops.egress.account'])
    await tabs[1].trigger('click')
    expect(getEgress).toHaveBeenLastCalledWith({ group_id: 3, dimension: 'account' }, expect.anything())
    view.unmount()
  })

  it('discards stale responses when switching groups', async () => {
    let complete!: (value: EgressReport) => void
    vi.mocked(getEgress).mockResolvedValue(report).mockImplementationOnce(() => new Promise(resolve => { complete = resolve }))
    const view = mount(OpsEgressReport, { props: { params: { group_id: 3 }, refresh: 1 } })
    await view.setProps({ params: { group_id: 4 } })
    await flushPromises()
    complete({ ...report, rows: [] })
    await flushPromises()
    expect(view.text()).toContain(row.key)
    view.unmount()
  })
})
