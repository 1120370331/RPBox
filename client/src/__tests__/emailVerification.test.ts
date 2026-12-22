import { flushPromises, mount } from '@vue/test-utils'
import { describe, expect, it, vi } from 'vitest'
import i18n from '@/i18n'
import { createEmailVerification, type EmailPurpose } from '@shared/api/emailVerification'
import EmailCodeDialog from '@shared/components/EmailCodeDialog.vue'

const address = 'player@example.com'
const image = { required: true, captcha_id: 'first', media: 'data:image/png;base64,QQ==' }
const sent = { message: 'sent' }
const failure = (status: number) => Object.assign(new Error('service error'), { status })

function setup(purpose: EmailPurpose = 'verify') {
  const request = vi.fn()
  const wrapper = mount(EmailCodeDialog, {
    props: { api: createEmailVerification(request), purpose },
    global: { plugins: [i18n], stubs: { teleport: true } },
  })
  const payload = (n: number) => JSON.parse(request.mock.calls[n][1].body)
  return { wrapper, request, payload }
}

describe('Email verification', () => {
  it('does not send before confirmation, prevents duplicate submission, and preserves leading zeroes', async () => {
    const { wrapper, request, payload } = setup()
    request.mockResolvedValueOnce(image).mockResolvedValueOnce(sent)
    const result = wrapper.vm.send(address)
    await flushPromises()
    expect(request).toHaveBeenCalledTimes(1)
    expect(request.mock.calls[0][0]).toBe('/auth/captcha')
    expect(payload(0)).toMatchObject({ email: address, purpose: 'verify', format: 'image' })
    expect(wrapper.get('.r-dialog__btn--confirm').attributes('disabled')).toBeDefined()
    const input = wrapper.get('input')
    await input.setValue('01234')
    await Promise.all([input.trigger('keydown.enter'), input.trigger('keydown.enter')])
    expect(await result).toEqual(sent)
    expect(request).toHaveBeenCalledTimes(2)
    expect(request.mock.calls[1][0]).toBe('/auth/send-code')
    expect(payload(1)).toEqual({ email: address, captcha_id: 'first', captcha_answer: '01234' })
    wrapper.unmount()
  })

  it('refreshes a spent challenge and uses the reset endpoint after a retry', async () => {
    const { wrapper, request, payload } = setup('reset')
    request.mockResolvedValueOnce(image).mockRejectedValueOnce(failure(422))
      .mockResolvedValueOnce({ ...image, captcha_id: 'second' }).mockResolvedValueOnce(sent)
    const result = wrapper.vm.send(address)
    await flushPromises()
    await wrapper.get('input').setValue('01234')
    await wrapper.get('.r-dialog__btn--confirm').trigger('click')
    await flushPromises()
    expect(payload(2).purpose).toBe('reset')
    expect(wrapper.get('[role="alert"]').text()).toBeTruthy()
    expect(wrapper.get('input').element.value).toBe('')
    await wrapper.get('input').setValue('23456')
    await wrapper.get('.r-dialog__btn--confirm').trigger('click')
    expect(await result).toEqual(sent)
    expect(request.mock.calls[3][0]).toBe('/auth/forgot-password')
    expect(payload(3).captcha_id).toBe('second')
    wrapper.unmount()
  })

  it('allows a spoken challenge and cancellation without a send', async () => {
    const { wrapper, request, payload } = setup()
    request.mockResolvedValueOnce(image).mockResolvedValueOnce({ ...image, media: 'data:audio/wav;base64,QQ==' })
    const result = wrapper.vm.send(address)
    await flushPromises()
    await wrapper.findAll('.actions button')[1].trigger('click')
    await flushPromises()
    expect(payload(1).format).toBe('audio')
    expect(wrapper.find('audio').exists()).toBe(true)
    await wrapper.get('.r-dialog__btn--cancel').trigger('click')
    expect(await result).toBeNull()
    expect(request).toHaveBeenCalledTimes(2)
    wrapper.unmount()
  })

  it('supports disabled and legacy servers, but never falls back on an outage or throttle', async () => {
    const { wrapper, request, payload } = setup()
    request.mockResolvedValueOnce({ required: false }).mockResolvedValueOnce(sent)
      .mockRejectedValueOnce(failure(404)).mockResolvedValueOnce(sent)
      .mockRejectedValueOnce(failure(503)).mockRejectedValueOnce(failure(429))
    expect(await wrapper.vm.send(address)).toEqual(sent)
    expect(payload(1)).toEqual({ email: address })
    expect(await wrapper.vm.send(address)).toEqual(sent)
    expect(payload(3)).toEqual({ email: address })
    await expect(wrapper.vm.send(address)).rejects.toMatchObject({ status: 503 })
    await expect(wrapper.vm.send(address)).rejects.toMatchObject({ status: 429 })
    expect(request).toHaveBeenCalledTimes(6)
    wrapper.unmount()
  })
})
