import { flushPromises, mount } from '@vue/test-utils'
import { describe, expect, it, vi } from 'vitest'
import MihomoPanel from '../MihomoPanel.vue'

const { get } = vi.hoisted(() => ({ get: vi.fn() }))
vi.mock('@/desktop', () => ({ isDesktop: true }))
vi.mock('@/api/client', () => ({ apiClient: { get } }))

describe('Mihomo 桌面健康状态', () => {
  it('服务失联时撤下绿色状态，重试后保留筛选与勾选并展示恢复提示', async () => {
    vi.useFakeTimers()
    const data = {
      feeds: [{ id: 1, name: 'Demo', count: 1, nodes: [
        { name: 'A', port: 31000, entry: '端口冲突', health: { failures: 2, cause: '连接超时' } }
      ] }],
      bindings: { 31000: 3 }, brokenBackups: [18], running: true, abnormal: 1, ports: 1
    }
    get.mockResolvedValueOnce({ data }).mockRejectedValueOnce(new Error('offline'))
      .mockResolvedValueOnce({ data: { ...data, abnormal: 0 } })
    const panel = mount(MihomoPanel, { global: { stubs: { RelayControl: true } } })
    try {
      await flushPromises()
      await panel.findAll('button').find(btn => btn.text().includes('选择节点'))!.trigger('click')
      await panel.get('input[type=search]').setValue('A')
      await panel.get('input[type=checkbox]').setValue(true)
      expect(panel.text()).toContain('3 个账号')
      expect(panel.text()).toContain('连续 2 次')
      expect(panel.text()).toContain('#18')
      await vi.advanceTimersByTimeAsync(10000)
      expect(panel.text()).toContain('代理状态未知')
      expect(panel.find('.badge-success').exists()).toBe(false)
      await panel.get('[role=alert] button').trigger('click')
      await flushPromises()
      expect(panel.text()).toContain('已重新连接')
      expect(panel.text()).toContain('已选 1')
      expect((panel.get('input[type=search]').element as HTMLInputElement).value).toBe('A')
    } finally {
      panel.unmount()
      vi.useRealTimers()
    }
  })
})
