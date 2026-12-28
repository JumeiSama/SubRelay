import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { flushPromises, shallowMount } from '@vue/test-utils'
import ProxiesView from '../ProxiesView.vue'

const { list, getAllWithCount, batchDelete, get, post, store } = vi.hoisted(() => ({
  list: vi.fn(), getAllWithCount: vi.fn(), batchDelete: vi.fn(), get: vi.fn(), post: vi.fn(),
  store: { showError: vi.fn(), showSuccess: vi.fn(), showInfo: vi.fn() }
}))
vi.mock('@/desktop', () => ({ isDesktop: true }))
vi.mock('@/api/admin', () => ({ adminAPI: { proxies: { list, getAllWithCount, batchDelete } } }))
vi.mock('@/api/client', () => ({ apiClient: { get, post } }))
vi.mock('@/stores/app', () => ({ useAppStore: () => store }))
vi.mock('vue-i18n', async () => ({
  ...await vi.importActual<typeof import('vue-i18n')>('vue-i18n'),
  useI18n: () => ({ t: (key: string, args?: { count: number }) => args ? key + '=' + args.count : key })
}))

// 保留真实订阅面板，确保表格使用同一把请求锁和同一份状态，且不会带上编辑中的订阅。
const mountView = () => shallowMount(ProxiesView, {
  global: { stubs: {
    MihomoPanel: false,
    AppLayout: { template: '<div><slot /></div>' },
    TablePageLayout: {
      template: '<div><slot name="filters" /><slot name="table" /><slot name="pagination" /></div>'
    },
    DataTable: {
      inheritAttrs: false,
      props: ['data'],
      template: '<div v-for="row in data" :key="row.id" :data-id="row.id"><slot name="cell-select" :row="row" /></div>'
    },
    Pagination: {
      props: ['page'], emits: ['update:page'],
      template: '<button data-test="page" @click="$emit(\'update:page\', 2)">{{ page }}</button>'
    },
    ConfirmDialog: {
      props: ['show', 'message'], emits: ['confirm', 'cancel'],
      template: `<div v-if="show" data-test="dialog">{{ message }}
        <button data-test="cancel" @click="$emit('cancel')" />
        <button data-test="confirm" @click="$emit('confirm')" /></div>`
    }
  } }
})

const managed = (id: number) => ({ id, host: '127.0.0.1', username: 'desktop', protocol: 'http', port: 31000 + id })
const ordinary = { id: 1, host: 'proxy.example', username: 'user', protocol: 'http', port: 80 }
const disableButton = 'button[title="admin.proxies.disableSelected"]'
const deleteButton = 'button[title="admin.proxies.batchDeleteAction"]'
let view: ReturnType<typeof mountView>
beforeEach(async () => {
  vi.clearAllMocks()
  getAllWithCount.mockResolvedValue([])
  get.mockResolvedValue({ data: { feeds: [], running: true, ports: 3, status: 'Before' } })
  list.mockImplementation(async page => ({
    items: page === 1 ? [ordinary, managed(2)] : [managed(3), managed(4)], total: 4, pages: 2
  }))
  view = mountView()
  await flushPromises()
})
afterEach(() => view.unmount())

describe('IP 管理中的订阅节点停用', () => {
  it('跨页提交托管 ID，保留普通代理和被引用的勾选，清理过期 ID 并刷新空末页', async () => {
    await view.get('[data-id="1"] input').setValue(true)
    expect(view.find(disableButton).exists()).toBe(false)
    await view.get('[data-id="2"] input').setValue(true)
    await view.get('[data-test="page"]').trigger('click')
    await flushPromises()
    await view.get('[data-id="3"] input').setValue(true)
    await view.get('[data-id="4"] input').setValue(true)
    expect(view.get(disableButton).text()).toContain('(3)')
    expect(view.get(deleteButton).attributes('disabled')).toBeUndefined()
    await view.get(disableButton).trigger('click')
    expect(view.get('[data-test="dialog"]').text()).toContain('disableConfirm=3')
    await view.get('[data-test="cancel"]').trigger('click')
    expect(post).not.toHaveBeenCalled()
    list.mockImplementation(async page => ({ items: page === 1 ? [ordinary, managed(2)] : [], total: 2, pages: 1 }))
    post.mockResolvedValueOnce({ data: {
      feeds: [], running: true, ports: 1, status: 'After',
      disableResult: { disabledIds: [3], staleIds: [4] }
    } })
    await view.get(disableButton).trigger('click')
    await view.get('[data-test="confirm"]').trigger('click')
    await flushPromises()

    expect(post).toHaveBeenCalledTimes(1)
    expect(post).toHaveBeenCalledWith('/admin/proxies/mihomo',
      { action: 'disable-proxies', proxyIds: [2, 3, 4] }, expect.any(Object))
    expect(batchDelete).not.toHaveBeenCalled()
    expect(view.text()).toContain('After')
    expect(view.get('[data-test="page"]').text()).toBe('1')
    expect(view.get<HTMLInputElement>('[data-id="1"] input').element.checked).toBe(true)
    expect(view.get<HTMLInputElement>('[data-id="2"] input').element.checked).toBe(true)
    expect(view.get(disableButton).text()).toContain('(1)')
    expect(getAllWithCount).toHaveBeenCalledTimes(2)
    expect(store.showInfo.mock.calls[0][0]).toContain('disableDone=1')
    expect(store.showInfo.mock.calls[0][0]).toContain('disableSkipped=1')
    expect(store.showInfo.mock.calls[0][0]).toContain('disableStale=1')
  })

  it('提交时阻止重复操作，成功时移除勾选并保留订阅', async () => {
    await view.get('[data-id="2"] input').setValue(true)
    expect(view.find(deleteButton).exists()).toBe(false)
    let finish!: () => void
    post.mockImplementationOnce(() => new Promise(resolve => {
      finish = () => resolve({ data: {
        feeds: [{ id: 2, name: 'Demo', nodes: [], count: 0 }], ports: 0, running: false,
        disableResult: { disabledIds: [2], staleIds: [] }
      } })
    }))
    await view.get(disableButton).trigger('click')
    await view.get('[data-test="confirm"]').trigger('click')
    expect(view.get(disableButton).attributes('disabled')).toBeDefined()
    list.mockResolvedValueOnce({ items: [ordinary], total: 1, pages: 1 })
    finish()
    await flushPromises()
    expect(view.text()).toContain('Demo')
    expect(view.find(disableButton).exists()).toBe(false)
    expect(store.showSuccess).toHaveBeenCalledWith('admin.proxies.disableDone=1')
  })

  it('网络失败不假报成功或清空勾选', async () => {
    post.mockRejectedValueOnce(new Error('offline'))
    await view.get('[data-id="2"] input').setValue(true)
    await view.get(disableButton).trigger('click')
    await view.get('[data-test="confirm"]').trigger('click')
    await flushPromises()
    expect(store.showError).toHaveBeenCalledWith('admin.proxies.disableFailed')
    expect(store.showSuccess).not.toHaveBeenCalled()
    expect(view.get<HTMLInputElement>('[data-id="2"] input').element.checked).toBe(true)
    expect(view.get(disableButton).attributes('disabled')).toBeUndefined()
  })
})
