import { ref } from 'vue'

// 桌面会话和浏览器后台可以共用域名。用独立的键，避免覆盖服务器页面的个人外观。
type Appearance = 'system' | 'light' | 'dark'
const key = 'subrelay.appearance'
export const desktopAppearance = ref<Appearance>('system')
export const desktopDark = ref(false)
let system: MediaQueryList | undefined

function sync() {
  const mode = desktopAppearance.value
  desktopDark.value = mode === 'dark' || (mode === 'system' && !!system?.matches)
  // 弹窗、菜单和提示可能挂在 body 上，在根节点切换可让它们与主窗口同时变化。
  document.documentElement.classList.toggle('dark', desktopDark.value)
}

export function initDesktopAppearance() {
  if (system) return
  const saved = localStorage.getItem(key)
  desktopAppearance.value = saved === 'light' || saved === 'dark' ? saved : 'system'
  system = window.matchMedia('(prefers-color-scheme: dark)')
  system.addEventListener('change', sync)
  sync()
}

export function chooseAppearance(event: Event) {
  const value = (event.target as HTMLSelectElement).value
  if (value !== 'system' && value !== 'dark' && value !== 'light') return
  desktopAppearance.value = value
  localStorage.setItem(key, value)
  sync()
}
