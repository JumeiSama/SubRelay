import { isDesktop } from '@/desktop'
import { getLocale } from '@/i18n'
import type { AccountListItem } from '@/types'

type Identity = Pick<AccountListItem, 'name' | 'extra' | 'credentials' | 'parent_email'>

// 导入、OAuth 和影子账号的邮箱来源不同，跳过空白和非字符串字段。
// 显示名与存储的别名分离，编辑、导出和服务器端仍可使用原名。
export function accountDisplayEmail(row: Identity): string {
  for (const candidate of [row.extra?.email_address, row.extra?.email, row.credentials?.email, row.parent_email]) {
    if (typeof candidate === 'string' && candidate.trim()) return candidate.trim()
  }
  return ''
}

export function accountTitle(row: Identity): string {
  return (isDesktop && accountDisplayEmail(row)) || row.name
}

type GroupLabel = { name: string; platform?: string; description?: string | null }
const brands: Record<string, string> = {
  anthropic: 'Claude', openai: 'OpenAI', gemini: 'Gemini', antigravity: 'Antigravity', grok: 'Grok'
}

// 旧安装里有仍被密钥或账号引用的历史分组。名称、平台和预置描述必须
// 同时匹配，避免翻译同名的自建分组。保留历史编号，方便区分两组绑定。
function presetBrand(group: GroupLabel): string | undefined {
  if (!isDesktop || !group.platform) return
  const { name, platform, description } = group
  if (platform === 'anthropic' && name === 'default' && description === 'Default group') return 'Claude'
  if (description !== 'Auto-created default group') return
  if (name === platform + '-default' || (platform === 'antigravity' && /^antigravity-default-[12]$/.test(name))) {
    return brands[platform]
  }
}

export function groupLabel(group: GroupLabel): string {
  const brand = presetBrand(group)
  if (!brand) return group.name
  const zh = getLocale() === 'zh'
  if (group.name === 'default') return zh ? 'Claude 初始分组' : 'Claude Initial Group'
  const suffix = group.name.endsWith('-2') ? ' 2' : ''
  return brand + (zh ? ' 默认分组' : ' Default Group') + suffix
}

export function groupDescription(group: GroupLabel) {
  if (!presetBrand(group)) return group.description
  return getLocale() === 'zh' ? '系统自动创建的默认分组' : 'Auto-created default group'
}
