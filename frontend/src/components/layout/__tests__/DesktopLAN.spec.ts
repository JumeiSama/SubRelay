import { afterEach, describe, expect, it, vi } from 'vitest'
import { enableAutoUnmount, flushPromises, mount } from '@vue/test-utils'
import DesktopLAN from '../DesktopLAN.vue'

const { get, put, copy } = vi.hoisted(() => ({ get: vi.fn(), put: vi.fn(), copy: vi.fn() }))
vi.mock('@/api/client', () => ({ apiClient: { get, put } }))
vi.mock('vue-i18n', () => ({ useI18n: () => ({ t: (key: string) => key }) }))
vi.mock('@/composables/useClipboard', async () => {
  const { ref } = await import('vue')
  return { useClipboard: () => ({ copied: ref(false), copyToClipboard: copy }) }
})

const wifi = { device: 'en0', prefix: '192.168.1.20/24' }
const wired = { device: 'en5', prefix: '10.0.0.25/16' }
const idle = { active: null, addresses: [wifi, wired], url: '' }

enableAutoUnmount(afterEach)
afterEach(() => {
  vi.resetAllMocks()
  vi.useRealTimers()
})

async function openPanel() {
  // 仅替换玻璃控件的绘制层，保留真实的选择、轮询和复制逻辑。
  get.mockResolvedValue({ data: idle })
  const panel = mount(DesktopLAN, { global: { stubs: {
    BaseDialog: { props: ['show'], template: '<section v-if="show"><slot /></section>' },
    RelayControl: {
      props: ['kind', 'label', 'press'],
      template: `<button :class="kind" @click="press ? press() : $emit('toggle', true)">{{ label }}</button>`
    }
  } } })
  await flushPromises()
  expect(panel.get('.lan-ip').text()).toBe('192.168.1.20')
  await panel.get('.lan-button').trigger('click')
  await flushPromises()
  return panel
}

describe('桌面局域网 IP', () => {
  it('切换网卡后复制纯 IP，绑定时保留掩码，开启后另可复制完整网关地址', async () => {
    const panel = await openPanel()
    expect(panel.find('.lan-url').exists()).toBe(false)
    await panel.findAll('option')[1].setSelected()
    expect(panel.get('.lan-ip').text()).toBe('10.0.0.25')
    await panel.get('.copy').trigger('click')
    expect(copy).toHaveBeenCalledWith('10.0.0.25')
    const url = 'http://10.0.0.25:8081/v1'
    put.mockResolvedValue({ data: { ...idle, active: wired, url } })
    await panel.get('.switch').trigger('click')
    await flushPromises()
    expect(put).toHaveBeenCalledWith('/admin/lan', { enabled: true, address: wired })
    await panel.get('.lan-url .copy').trigger('click')
    expect(copy).toHaveBeenLastCalledWith(url)
  })

  it('共享关闭时也跟踪换址，断网后清空旧 IP', async () => {
    vi.useFakeTimers({ toFake: ['setInterval', 'clearInterval'] })
    const panel = await openPanel()
    get.mockResolvedValueOnce({ data: { ...idle, addresses: [wired] } })
    await vi.advanceTimersByTimeAsync(5000)
    expect(panel.get('.lan-ip').text()).toBe('10.0.0.25')
    get.mockResolvedValueOnce({ data: { ...idle, addresses: [] } })
    await vi.advanceTimersByTimeAsync(5000)
    expect(panel.find('.lan-ip').exists()).toBe(false)
    expect(panel.find('.copy').exists()).toBe(false)
    expect(panel.text()).toContain('nav.lanOffline')
  })
})
