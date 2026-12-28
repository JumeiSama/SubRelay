import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { enableAutoUnmount, flushPromises, mount } from '@vue/test-utils'
import { createI18n } from 'vue-i18n'
import zh from '@/i18n/locales/zh/common'
import en from '@/i18n/locales/en/common'
import DesktopTransfer from '../DesktopTransfer.vue'

const panelToken = vi.hoisted(() => vi.fn())
vi.mock('@/desktop', () => ({ isDesktop: true, panelToken }))

const request = vi.fn()
const base = '/api/v1/admin/transfer'
const idle = { pending: false, canRevert: false }
const pending = { pending: true, canRevert: false }
const password = ' 密码🔑🔑🔑🔑 '
const reply = (data: object) => new Response(JSON.stringify({ code: 0, data }))
const failure = (status: number) => new Response(JSON.stringify({ code: status, message: 'private' }), { status })
const submit = 'button[form="desktop-transfer"]'
const opener = 'button[aria-haspopup="dialog"]'

enableAutoUnmount(afterEach)
beforeEach(() => {
  panelToken.mockReturnValue('test-session')
  vi.stubGlobal('fetch', request)
})
afterEach(() => {
  vi.useRealTimers()
  vi.restoreAllMocks()
  vi.unstubAllGlobals()
  vi.resetAllMocks()
})

async function show(data: object = idle, locale = 'zh', collapsed = false) {
  request.mockResolvedValueOnce(reply(data))
  // 保留真实对话框、表单和 fetch 封装。仅替换依赖原生控制台加载的分段控件。
  const panel = mount(DesktopTransfer, {
    props: { collapsed }, attachTo: document.body,
    global: {
      plugins: [createI18n({ legacy: false, locale, messages: { zh, en } })],
      stubs: {
        teleport: true,
        RelayControl: {
          props: ['options'], emits: ['select'],
          template: `<div><button v-for="tab in options" :key="tab.value" :data-tab="tab.value"
            @click="$emit('select', tab.value)">{{ tab.label }}</button></div>`
        }
      }
    }
  })
  await panel.get(opener).trigger('click')
  await flushPromises()
  return panel
}

type Panel = Awaited<ReturnType<typeof show>>
async function click(panel: Panel, text: string) {
  const button = panel.findAll('button').find(item => item.text() === text)
  expect(button, text).toBeDefined()
  await button!.trigger('click')
  await flushPromises()
}

async function choose(panel: Panel, name = 'example.subrelay', size = 100) {
  const input = panel.get('input[type="file"]')
  const file = new File(['test'], name)
  // 伪造边界字节数即可验证前端限制，无需为测试分配 64 MiB。
  Object.defineProperty(file, 'size', { value: size })
  Object.defineProperty(input.element, 'files', { configurable: true, value: [file] })
  await input.trigger('change')
  return file
}

describe('备份与迁移', () => {
  it('折叠后保留可访问的英文入口，没有桌面会话时不发送请求', async () => {
    panelToken.mockReturnValue(null)
    const panel = await show(idle, 'en', true)
    expect(panel.get(opener).text()).toBe('')
    expect(panel.get(opener).attributes('aria-label')).toBe(en.desktopTransfer.title)
    expect(panel.get('[role=alert]').text()).toBe(en.desktopTransfer.session)
    expect(request).not.toHaveBeenCalled()
  })

  it('按 Unicode 码点校验并确认密码，仅以同源表单发送一次，交给原生面板保存密文', async () => {
    vi.useFakeTimers({ toFake: ['setTimeout', 'clearTimeout'] })
    const createObjectURL = vi.fn(() => 'blob:test')
    const revokeObjectURL = vi.fn()
    vi.stubGlobal('URL', class extends URL {
      static createObjectURL = createObjectURL
      static revokeObjectURL = revokeObjectURL
    })
    let filename = ''
    vi.spyOn(HTMLAnchorElement.prototype, 'click').mockImplementation(function (this: HTMLAnchorElement) {
      expect(this.isConnected).toBe(true)
      filename = this.download
    })
    const panel = await show()
    expect(request).toHaveBeenCalledWith(base, expect.objectContaining({ method: 'GET', body: undefined }))
    const [first, repeat] = panel.findAll('input[type=password]')
    for (const count of [7, 257, 256]) {
      await first.setValue('🔑'.repeat(count))
      await repeat.setValue('🔑'.repeat(count))
      expect(panel.get<HTMLButtonElement>(submit).element.disabled).toBe(count !== 256)
    }
    await first.setValue(password)
    await repeat.setValue(password.trim())
    expect(panel.get('[role=alert]').text()).toBe(zh.desktopTransfer.mismatch)
    expect(panel.get<HTMLButtonElement>(submit).element.disabled).toBe(true)
    await repeat.setValue(password)
    request.mockResolvedValueOnce(new Response(new Uint8Array([1, 2, 3]),
      { headers: { 'Content-Type': 'application/octet-stream' } }))
    await panel.get(submit).trigger('click')
    await flushPromises()
    expect(request).toHaveBeenCalledTimes(2)
    const [url, init] = request.mock.calls[1]
    expect(url).toBe(base + '/export')
    expect(init).toMatchObject({ method: 'POST', mode: 'same-origin', redirect: 'error', cache: 'no-store' })
    expect(init.headers).toEqual({ Authorization: 'Bearer test-session' })
    expect(Array.from(init.body.entries())).toEqual([['password', password]])
    expect(filename).toMatch(/^SubRelay-[\dTZ-]+\.subrelay$/)
    expect(createObjectURL).toHaveBeenCalledOnce()
    expect(revokeObjectURL).not.toHaveBeenCalled()
    await vi.advanceTimersByTimeAsync(60_000)
    expect(revokeObjectURL).toHaveBeenCalledWith('blob:test')
    expect(panel.get('[role=status]').text()).toBe(zh.desktopTransfer.download)
    // 对话框在切换忙碌状态时可能替换表单节点，应核对当前仍在页面中的输入值。
    expect(panel.findAll<HTMLInputElement>('input[type=password]').map(field => field.element.value)).toEqual(['', ''])
  })

  it('恢复前检查扩展名、大小与确认，展示数量和退出提示，允许取消待切换', async () => {
    const panel = await show()
    await panel.get('[data-tab=restore]').trigger('click')
    await choose(panel, 'bad.json')
    expect(panel.get('[role=alert]').text()).toBe(zh.desktopTransfer.wrongType)
    await choose(panel, 'large.subrelay', (64 << 20) + 1)
    expect(panel.get('[role=alert]').text()).toBe(zh.desktopTransfer.tooLarge)
    const file = await choose(panel, '来自 Mac.subrelay', 64 << 20)
    await panel.get('input[type=password]').setValue(password)
    await panel.get(submit).trigger('click')
    expect(panel.text()).toContain(zh.desktopTransfer.explain.restore)
    expect(panel.text()).toContain(file.name)
    await click(panel, zh.common.back)
    expect(request).toHaveBeenCalledTimes(1)
    await panel.get(submit).trigger('click')
    const counts = { accounts: 25, groups: 7, proxies: 10, api_keys: 8, subscriptions: 1, nodes: 2 }
    request.mockResolvedValueOnce(reply({ ...pending, counts }))
    await click(panel, zh.desktopTransfer.confirm.restore)
    const [url, init] = request.mock.calls[1]
    expect(url).toBe(base + '/restore')
    expect(init.method).toBe('POST')
    expect(init.body.get('password')).toBe(password)
    expect(init.body.get('file')).toBe(file)
    expect(panel.findAll('dd').map(dd => dd.text())).toEqual(['25', '7', '1', '2', '10', '8'])
    expect(panel.text()).toContain(zh.desktopTransfer.restart)
    expect(panel.find('input[type=password]').exists()).toBe(false)
    await click(panel, zh.desktopTransfer.cancel)
    expect(request).toHaveBeenCalledTimes(2)
    request.mockResolvedValueOnce(reply(idle))
    await click(panel, zh.desktopTransfer.confirm.cancel)
    expect(request).toHaveBeenLastCalledWith(base + '/cancel', expect.objectContaining({ method: 'POST', body: undefined }))
    expect(panel.text()).toContain(zh.desktopTransfer.cancelled)
  })

  it('切回上份数据要求确认，重新打开后读取待切换状态', async () => {
    const panel = await show({ ...idle, canRevert: true })
    await click(panel, zh.desktopTransfer.revert)
    expect(request).toHaveBeenCalledTimes(1)
    request.mockResolvedValueOnce(reply(pending))
    await click(panel, zh.desktopTransfer.confirm.revert)
    expect(request).toHaveBeenLastCalledWith(base + '/revert', expect.objectContaining({ method: 'POST', body: undefined }))
    await click(panel, zh.common.close)
    request.mockResolvedValueOnce(reply(pending))
    await panel.get(opener).trigger('click')
    await flushPromises()
    expect(request).toHaveBeenLastCalledWith(base, expect.objectContaining({ method: 'GET' }))
    expect(panel.text()).toContain(zh.desktopTransfer.restart)
    expect(panel.find('form').exists()).toBe(false)
  })

  it('错误密码可重试，冲突时只刷新状态，不重复恢复或显示服务器原始内容', async () => {
    const panel = await show()
    await panel.get('[data-tab=restore]').trigger('click')
    await choose(panel)
    for (const status of [400, 409]) {
      await panel.get('input[type=password]').setValue(password)
      await panel.get(submit).trigger('click')
      request.mockResolvedValueOnce(failure(status))
      await click(panel, zh.desktopTransfer.confirm.restore)
      expect(panel.get('[role=alert]').text()).toBe(status === 400 ? zh.desktopTransfer.invalid : zh.desktopTransfer.conflict)
    }
    expect(panel.find('form').exists()).toBe(false)
    request.mockResolvedValueOnce(reply(pending))
    await click(panel, zh.common.refresh)
    expect(panel.text()).toContain(zh.desktopTransfer.pending)
    expect(request.mock.calls.map(([url]) => url)).toEqual([base, base + '/restore', base + '/restore', base])
  })
})
