import { describe, expect, it, vi } from 'vitest'
import { accountTitle, groupDescription, groupLabel } from '../desktopLabels'

const env = vi.hoisted(() => ({ locale: 'zh', desktop: true }))
vi.mock('@/desktop', () => ({ get isDesktop() { return env.desktop } }))
vi.mock('@/i18n', () => ({ getLocale: () => env.locale }))

const preset = { platform: 'openai', name: 'openai-default', description: 'Auto-created default group' }
const account = { name: '自用号', credentials: { email: 'me@example.test' } }

describe('SubRelay desktop labels', () => {
  it('uses the email without overwriting aliases and falls back to the name', () => {
    expect(accountTitle(account)).toBe('me@example.test')
    expect(accountTitle({ ...account, extra: { email_address: ' work@example.test ' } })).toBe('work@example.test')
    expect(accountTitle({ ...account, extra: { email_address: '  ', email: 123 } })).toBe('me@example.test')
    expect(accountTitle({ name: '副账号', parent_email: 'parent@example.test' })).toBe('parent@example.test')
    expect(accountTitle({ name: 'API' })).toBe('API')
    expect(account.name).toBe('自用号')
  })

  it('only translates presets, including retained legacy groups', () => {
    expect(groupLabel(preset)).toBe('OpenAI 默认分组')
    expect(groupLabel({ ...preset, name: '自建组' })).toBe('自建组')
    expect(groupLabel({ ...preset, description: null })).toBe('openai-default')
    expect(groupLabel({ ...preset, platform: 'antigravity', name: 'antigravity-default-2' })).toBe('Antigravity 默认分组 2')
    expect(groupDescription(preset)).toBe('系统自动创建的默认分组')
    env.locale = 'en'
    expect(groupLabel(preset)).toBe('OpenAI Default Group')
    env.locale = 'zh'
    expect(preset.name).toBe('openai-default')
  })

  it('keeps server labels unchanged', () => {
    env.desktop = false
    expect(accountTitle(account)).toBe(account.name)
    expect(groupLabel(preset)).toBe(preset.name)
    env.desktop = true
  })
})
