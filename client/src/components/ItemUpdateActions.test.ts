import { flushPromises, mount } from '@vue/test-utils'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import i18n from '@/i18n'
import ItemUpdateActions from './ItemUpdateActions.vue'
import { previewItemUpdate, submitItemUpdate } from '@/api/item'

vi.mock('@/api/item', () => ({ previewItemUpdate: vi.fn(), submitItemUpdate: vi.fn() }))
beforeEach(() => {
  vi.resetAllMocks()
  vi.mocked(previewItemUpdate).mockResolvedValue({ submitted: false, import_code: '!test', release: '2.3.7' })
  vi.mocked(submitItemUpdate).mockResolvedValue({ submitted: true })
})

describe('item update notification', () => {
  it('copies independently and submits only after the publication dialog is confirmed', async () => {
    const copyText = vi.fn().mockResolvedValue(undefined)
    const wrapper = mount(ItemUpdateActions, { props: { id: 15, copyText }, global: { plugins: [i18n], stubs: { teleport: true } } })
    const [copy, confirm] = wrapper.findAll('button')
    await copy.trigger('click')
    await flushPromises()
    expect(copyText).toHaveBeenCalledWith('!test')
    await confirm.trigger('click')
    await flushPromises()
    expect(wrapper.get('[role="dialog"]').text()).toContain('2.3.7')
    await wrapper.get('.r-dialog__btn--cancel').trigger('click')
    expect(submitItemUpdate).not.toHaveBeenCalled()
    await confirm.trigger('click')
    await flushPromises()
    await wrapper.get('.r-dialog__btn--confirm').trigger('click')
    await flushPromises()
    expect(submitItemUpdate).toHaveBeenCalledExactlyOnceWith(15)
    expect(wrapper.find('button').exists()).toBe(false)
    wrapper.unmount()
  })
})
