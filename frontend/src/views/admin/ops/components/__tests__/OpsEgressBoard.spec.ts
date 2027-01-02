import { flushPromises, shallowMount } from '@vue/test-utils'
import { expect, it, vi } from 'vitest'
import OpsEgressBoard from '../OpsEgressBoard.vue'
import OpsEgressReport from '../OpsEgressReport.vue'
import OpsErrorDetailModal from '../OpsErrorDetailModal.vue'

vi.mock('vue-i18n', async (importOriginal) => ({
  ...await importOriginal<typeof import('vue-i18n')>(),
  useI18n: () => ({ t: (key: string) => key })
}))

it('returns to the same mounted IP report and scroll position after each log', async () => {
  const view = shallowMount(OpsEgressBoard, { props: { params: {}, refresh: 0 } })
  const drawer = view.get('dialog').element
  drawer.showModal = vi.fn()
  drawer.close = vi.fn()
  view.getComponent(OpsEgressReport).vm.$emit('select', '203.0.113.1')
  await flushPromises()
  const list = view.findAllComponents(OpsEgressReport)[1]
  drawer.scrollTop = 120
  for (const id of [17, 23]) {
    list.vm.$emit('openLog', id)
    await flushPromises()
    const detail = view.getComponent(OpsErrorDetailModal)
    expect(detail.props('errorId')).toBe(id)
    drawer.scrollTop = 0
    detail.vm.$emit('update:show', false)
    await flushPromises()
    expect(view.findAllComponents(OpsEgressReport)[1].vm).toBe(list.vm)
    expect(drawer.scrollTop).toBe(120)
  }
  expect(drawer.showModal).toHaveBeenCalledTimes(3)
  await view.get('dialog button').trigger('click')
  expect(view.findAllComponents(OpsEgressReport)).toHaveLength(1)
  view.unmount()
})

it('emits the selected upstream protocol and follows changes from the trend chart', async () => {
  const view = shallowMount(OpsEgressBoard, {
    props: { params: {}, refresh: 0, protocol: '' },
    global: { stubs: { OpsProtocolFilter: false } }
  })
  const buttons = view.findAll('[role="group"] button')
  expect(buttons[0].attributes('aria-pressed')).toBe('true')
  await buttons[2].trigger('click')
  expect(view.emitted('update:protocol')).toEqual([['ws']])
  await view.setProps({ protocol: 'http' })
  expect(buttons[1].attributes('aria-pressed')).toBe('true')
  expect(buttons[2].attributes('aria-pressed')).toBe('false')
  view.unmount()
})
