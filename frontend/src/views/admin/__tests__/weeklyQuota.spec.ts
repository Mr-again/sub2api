import { expect, it, vi } from 'vitest'
import { ref } from 'vue'
import { flushPromises } from '@vue/test-utils'
import { amount, orderedTiers, tierLabel, useWeeklyQuota } from '../weeklyQuota'

const getWeeklyQuota = vi.hoisted(() => vi.fn())
vi.mock('@/api/admin', () => ({ adminAPI: { dashboard: { getWeeklyQuota } } }))

it('shares account SKU names, keeps new plans and distinguishes pending from zero', () => {
  expect(['pro', 'chatgptpro', 'prolite', 'promax', 'plus', 'custom'].map(tierLabel))
    .toEqual(['Pro 200','Pro 200','Pro 100','Pro 500','Plus','custom'])
  expect(orderedTiers()).toEqual(['pro','plus'])
  expect(amount(null)).toBe('—')
  expect(amount(0)).toMatch(/^0[.,]00$/)
})

it('ignores stale drilldowns, resets user scope, and separates quota errors', async () => {
  const q = useWeeklyQuota(ref('2026-12-01'),ref('2026-12-16'),ref('day'))
  let resolve!: (data: unknown) => void
  getWeeklyQuota.mockImplementationOnce(() => new Promise(done => { resolve = done }))
  getWeeklyQuota.mockResolvedValueOnce({ ranking: [{ user_id: 2, name: 'second' }] })
  q.select(1)
  q.select(2)
  await flushPromises()
  resolve({ ranking: [{ user_id: 1 }] })
  await flushPromises()
  expect(q.current.value?.name).toBe('second')
  expect(q.expanded.value).toBe(true)
  getWeeklyQuota.mockResolvedValueOnce({ summary: { equivalent: 1.5 } })
  q.setView(false)
  await flushPromises()
  expect(q.current.value?.equivalent).toBe(1.5)
  expect(q.expanded.value).toBe(false)
  getWeeklyQuota.mockRejectedValueOnce(new Error('offline'))
  await q.load()
  expect(q.failed.value).toBe(true)
  expect(q.report.value).toBeUndefined()
})
