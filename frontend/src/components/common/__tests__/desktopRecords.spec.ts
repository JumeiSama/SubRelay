import { describe, expect, it } from 'vitest'
import { organizeRecord, type DesktopLayout } from '../desktopRecords'

const fields = (...keys: string[]) => keys.map(key => ({ key, label: key }))

describe('Mac 分区记录', () => {
  // 选择框由行首的专用插槽渲染。新增列必须进入详情，避免改布局时无意丢失数据。
  const layouts: DesktopLayout[] = ['accounts', 'groups', 'proxies', 'keys', 'usage', 'errors']
  it.each(layouts)('%s 中所有可见数据列恰好出现一次', layout => {
    const columns = fields('select', 'id', 'name', 'model', 'status', 'actions', 'future_column')
    const { sections, details } = organizeRecord(layout, columns)
    expect([...sections.flat(), ...details].map(c => c.key).sort()).toEqual(columns.slice(1).map(c => c.key).sort())
    expect(details).toContain(columns[6])
    expect([...sections.flat(), ...details].map(c => c.key)).not.toContain('usage')
  })

  it('密钥状态下保留并发，隐藏分组和时间时操作区仍在最后一列', () => {
    const columns = fields('name', 'key', 'group', 'current_concurrency', 'status', 'last_used_at', 'created_at', 'actions')
    const { sections, details } = organizeRecord('keys', columns)
    expect(sections).toEqual([
      fields('name', 'key'), fields('group', 'last_used_at'), fields('status', 'current_concurrency'), fields('actions')
    ])
    expect(details).toEqual(fields('created_at'))
    const compact = organizeRecord('keys', fields('name', 'current_concurrency', 'actions'))
    expect(compact.sections).toEqual([fields('name'), [], fields('current_concurrency'), fields('actions')])
  })

  it('账号用量与操作分区独立，详情按原有列顺序展示', () => {
    const { sections, details } = organizeRecord('accounts', fields('actions', 'notes', 'usage', 'priority', 'name', 'created_at', 'status', 'capacity', 'schedulable'))
    expect(sections.map(section => section.map(c => c.key))).toEqual([['name'], ['status', 'capacity'], ['usage'], ['schedulable'], ['actions']])
    expect(details).toEqual(fields('notes', 'priority', 'created_at'))
  })
})
