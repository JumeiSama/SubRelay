import { afterEach, describe, expect, it, vi } from 'vitest'

afterEach(() => {
  vi.unstubAllGlobals()
  vi.resetModules()
  document.documentElement.classList.remove('dark')
})

describe('桌面外观', () => {
  it('默认跟随系统，手动选择后不受系统变化影响，切回跟随后立即读取当前值', async () => {
    let listener = () => {}
    const media = {
      matches: true,
      addEventListener: vi.fn((_type: string, cb: () => void) => { listener = cb })
    }
    vi.stubGlobal('matchMedia', () => media)
    const storage = new Map([['theme', 'light']])
    vi.stubGlobal('localStorage', {
      getItem: (key: string) => storage.get(key),
      setItem: (key: string, value: string) => storage.set(key, value)
    })
    const { initDesktopAppearance, chooseAppearance, desktopDark } = await import('../desktopAppearance')
    initDesktopAppearance()
    initDesktopAppearance()
    expect(media.addEventListener).toHaveBeenCalledTimes(1)
    expect(desktopDark.value).toBe(true)
    const select = document.createElement('select')
    for (const value of ['system', 'light', 'dark']) select.add(new Option(value, value))
    select.addEventListener('change', chooseAppearance)
    const selectMode = (value: string) => {
      select.value = value
      select.dispatchEvent(new Event('change'))
    }
    selectMode('light')
    listener()
    expect(document.documentElement.classList.contains('dark')).toBe(false)
    selectMode('dark')
    media.matches = false
    listener()
    expect(desktopDark.value).toBe(true)
    expect(storage.get('subrelay.appearance')).toBe('dark')
    expect(storage.get('theme')).toBe('light')
    selectMode('system')
    expect(desktopDark.value).toBe(false)
    media.matches = true
    listener()
    expect(document.documentElement.classList.contains('dark')).toBe(true)
  })
})
