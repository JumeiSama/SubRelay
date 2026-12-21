import { afterEach, describe, expect, it, vi } from 'vitest'
import { mount } from '@vue/test-utils'
import RelayControl from '../RelayControl.vue'

afterEach(() => vi.unstubAllGlobals())

function installKit() {
  // jsdom 无需模拟 WebGL。用替身检查跨框架的状态、事件和画布清理契约。
  const root = { update: vi.fn(), dispose: vi.fn() }
  const create = vi.fn(() => root)
  vi.stubGlobal('SubRelayGlass', { mount: create })
  return { create, root }
}

describe('SubRelay 桌面控件', () => {
  it('复用挂载点，支持失败回退，并在记录离开视口时释放资源', async () => {
    const { create, root } = installKit()
    const wrapper = mount(RelayControl, { props: { kind: 'switch', label: '调度', value: true } })
    root.update.mock.calls[0][0].change(false)
    expect(wrapper.emitted('toggle')).toEqual([[false]])
    await wrapper.setProps({ value: false, pending: true })
    expect(root.update).toHaveBeenLastCalledWith(expect.objectContaining({ value: false }))
    await wrapper.setProps({ value: true, pending: false })
    expect(root.update).toHaveBeenLastCalledWith(expect.objectContaining({ value: true }))
    expect(create).toHaveBeenCalledTimes(1)
    wrapper.unmount()
    expect(root.dispose).toHaveBeenCalledTimes(1)
  })

  it('等待保存时保留原手势的 click 和 Tab，只拦截新操作', () => {
    installKit()
    const wrapper = mount(RelayControl, { props: { kind: 'switch', label: '调度', pending: true } })
    const send = (event: Event) => wrapper.element.dispatchEvent(event)
    expect(send(new MouseEvent('pointerdown', { cancelable: true }))).toBe(false)
    expect(send(new KeyboardEvent('keydown', { key: ' ', cancelable: true }))).toBe(false)
    expect(send(new KeyboardEvent('keydown', { key: 'Tab', cancelable: true }))).toBe(true)
    expect(send(new MouseEvent('click', { cancelable: true }))).toBe(true)
    wrapper.unmount()
  })

  it('侧栏切页和收起时复用同一块玻璃画布，路由确认后才更新选中项', async () => {
    const { create, root } = installKit()
    const options = [
      { value: '/admin/accounts', label: '账号池', icon: 'accounts' },
      { value: '/keys', label: 'API 密钥', icon: 'keys' }
    ]
    const wrapper = mount(RelayControl, {
      props: { kind: 'navigation', label: 'SubRelay', value: '/admin/accounts', options }
    })
    root.update.mock.calls[0][0].change('/keys')
    expect(wrapper.emitted('select')).toEqual([['/keys']])
    expect(root.update).toHaveBeenLastCalledWith(expect.objectContaining({ value: '/admin/accounts' }))
    await wrapper.setProps({ value: '/keys' })
    await wrapper.setProps({ collapsed: true })
    expect(root.update).toHaveBeenLastCalledWith(expect.objectContaining({ value: '/keys', options, collapsed: true }))
    expect(create).toHaveBeenCalledTimes(1)
    expect(root.dispose).not.toHaveBeenCalled()
    wrapper.unmount()
  })

  it('分段选择器传递实际选项值', () => {
    const { root } = installKit()
    const wrapper = mount(RelayControl, { props: { kind: 'tabs', label: '使用记录', value: 'usage' } })
    root.update.mock.calls[0][0].change('errors')
    expect(wrapper.emitted('select')).toEqual([['errors']])
    wrapper.unmount()
  })
})
