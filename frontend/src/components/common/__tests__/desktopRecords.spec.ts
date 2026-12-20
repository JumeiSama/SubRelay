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

  it('账号用量与操作分区独立，详情按原有列顺序展示', () => {
    const { sections, details } = organizeRecord('accounts', fields('actions', 'notes', 'usage', 'priority', 'name', 'created_at', 'status', 'capacity', 'schedulable'))
    expect(sections.map(section => section.map(c => c.key))).toEqual([['name'], ['status', 'capacity'], ['usage'], ['schedulable'], ['actions']])
    expect(details).toEqual(fields('notes', 'priority', 'created_at'))
  })
})
