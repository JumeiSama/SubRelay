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
})
