import type { Column } from './types'

// 每条记录按使用场景分区。行内只排列需要同时比对的字段，其余已开启的列
// 自动进入详情，新加字段也不会因没有配置布局而丢失。沿用用户的列可见性设置。
const layouts = {
  accounts: [
    // 状态与并发共用一列。用量组件始终挂载，展开时复用已有的采集结果。
    ['name'],
    ['status', 'capacity'],
    ['usage'],
    ['schedulable'],
    ['actions']
  ],
  groups: [['name', 'id'], ['platform'], ['account_count', 'status'], ['actions']],
  proxies: [['name', 'address', 'protocol'], ['location', 'latency'], ['status', 'account_count'], ['actions']],
  keys: [['name', 'key', 'id'], ['group', 'current_concurrency'], ['status', 'last_used_at'], ['actions']],
  usage: [['model', 'reasoning_effort'], ['api_key', 'group'], ['tokens', 'stream'], ['created_at', 'latency']],
  errors: [['model', 'key_name'], ['status', 'category'], ['message'], ['created_at']]
}

export type DesktopLayout = keyof typeof layouts

export function organizeRecord(layout: DesktopLayout, columns: Column[]) {
  const remaining = new Map(columns.map(column => [column.key, column]))
  remaining.delete('select')
  const sections = layouts[layout].map(keys => {
    const fields: Column[] = []
    for (const key of keys) {
      const column = remaining.get(key)
      if (column) fields.push(column)
      remaining.delete(key)
    }
    return fields
  })
  return { sections, details: Array.from(remaining.values()) }
}
