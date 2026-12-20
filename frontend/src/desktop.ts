// 构建阶段决定桌面功能集。静态条件让 Vite 直接移除未用的服务器页面及支付 SDK。
export const isDesktop = import.meta.env.MODE === 'desktop'

// 桌面凭据由本次启动的原生窗口注入，普通浏览器和旧版登录缓存不能提供会话。
// 流式账号测试使用 fetch，需与常规 Axios 请求取用同一凭据。
export function panelToken(): string | null {
  if (!isDesktop) return localStorage.getItem('auth_token')
  return (window as Window & { __SUBRELAY_SESSION__?: string }).__SUBRELAY_SESSION__ ?? null
}
