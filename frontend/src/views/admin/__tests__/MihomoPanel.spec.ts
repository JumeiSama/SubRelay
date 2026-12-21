import { flushPromises, mount } from '@vue/test-utils'
import { describe, expect, it, vi } from 'vitest'
import MihomoPanel from '../MihomoPanel.vue'

const { get, post } = vi.hoisted(() => ({ get: vi.fn(), post: vi.fn() }))
vi.mock('@/api/client', () => ({ apiClient: { get, post } }))

function result(ports: number[]) {
  const nodes = ['HK 1', 'HK 2', 'Tokyo', 'Other'].map((name, i) => ({ name, port: ports[i] || 0 }))
  return { data: { running: true, feeds: [{ id: 1, name: 'Test', count: nodes.length, nodes }] } }
}

describe('MihomoPanel', () => {
  it('keeps selections across searches and submits one request per batch', async () => {
    get.mockResolvedValueOnce(result([]))
    post.mockResolvedValueOnce(result([31000, 31001, 31002])).mockResolvedValueOnce(result([0, 31001]))
    const panel = mount(MihomoPanel)
    await flushPromises()
    const click = async (name: string) => {
      await panel.findAll('button').find(b => b.text().includes(name))!.trigger('click')
      await flushPromises()
    }
    await click('选择节点')
    const search = panel.get('input[type=search]')
    const all = panel.get('input[type=checkbox]')
    await search.setValue('hk')
    await all.setValue(true)
    await search.setValue('Tokyo')
    await all.setValue(true)
    expect(panel.text()).toContain('含筛选外 2')
    expect(post).not.toHaveBeenCalled()
    await click('批量启用 (3)')
    expect(post).toHaveBeenCalledTimes(1)
    expect(post.mock.calls[0][1]).toEqual({ action: 'enable', id: 1, nodes: ['HK 1', 'HK 2', 'Tokyo'] })
    await search.setValue('')
    await panel.get('select').setValue('on')
    await all.setValue(true)
    await click('批量停用 (3)')
    expect(post).toHaveBeenCalledTimes(2)
    expect(post.mock.calls[1][1]).toEqual({ action: 'disable', id: 1, nodes: ['HK 1', 'HK 2', 'Tokyo'] })
    expect(panel.get('[role=status]').text()).toContain('已停用 2 个节点')
    expect(panel.get('[role=status]').text()).toContain('HK 2')
    expect(panel.text()).toContain('已选 1')
    expect(panel.emitted('changed')).toHaveLength(2)
  })
  it('restarts offline without sending a subscription draft or dropping the current selection', async () => {
    const data = { ...result([31000, 31001]).data, ports: 2, sharedHostMax: 2, warning: '上游连接超时' }
    get.mockResolvedValueOnce({ data })
    post.mockResolvedValueOnce({ data: { ...data, warning: '', lastRestart: '手动重启完成' } })
    const panel = mount(MihomoPanel)
    await flushPromises()
    expect(panel.text()).toContain('共用同一上游主机')
    expect(panel.text()).toContain('上游连接超时')
    const action = (name: string) => panel.findAll('button').find(b => b.text().includes(name))!
    await action('选择节点').trigger('click')
    await panel.get('input[type=search]').setValue('Tokyo')
    await panel.get('input[type=checkbox]').setValue(true)
    await action('重启内核').trigger('click')
    await flushPromises()
    expect(JSON.parse(JSON.stringify(post.mock.calls.at(-1)![1]))).toEqual({ action: 'restart' })
    expect(panel.text()).toContain('手动重启完成')
    expect(panel.text()).toContain('已选 1')
    expect(panel.text()).not.toContain('上游连接超时')
    expect((panel.get('input[type=search]').element as HTMLInputElement).value).toBe('Tokyo')
    panel.unmount()
  })

})
