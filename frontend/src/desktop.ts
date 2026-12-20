// 构建阶段决定桌面功能集。静态条件让 Vite 直接移除未用的服务器页面及支付 SDK。
export const isDesktop = import.meta.env.MODE === 'desktop'
