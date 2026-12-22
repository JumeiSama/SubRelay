import { createRoot } from 'react-dom/client'
import { GlassButton } from '@/components/liquid-glass/glass-button'
import { GlassTabs } from '@/components/liquid-glass/glass-tabs'
import { Switch } from '@/components/liquid-glass/controls/Switch'

type Control = {
  kind: 'create' | 'copy' | 'switch' | 'tabs' | 'navigation' | 'download' | 'github'
  label: string
  value?: string | boolean
  options?: { value: string, label: string, icon?: string }[]
  collapsed?: boolean
  theme?: 'dark' | 'light'
  disabled?: boolean
  copied?: boolean
  title?: string
  href?: string
  size?: 'sm' | 'md' | 'lg'
  change: (value: boolean | string) => void
  press: () => void | Promise<void>
}

function Glyph({ name }: { name: string }) {
  const paths: Record<string, string> = {
    accounts: 'M15 21v-2a6 6 0 0 0-12 0v2M13 7a4 4 0 1 1-8 0 4 4 0 0 1 8 0M16 4a3.5 3.5 0 0 1 0 7m1 3a6 6 0 0 1 4 5v2',
    groups: 'M3 10V6a2 2 0 0 1 2-2h5l3 3h6a2 2 0 0 1 2 2v9a2 2 0 0 1-2 2H5a2 2 0 0 1-2-2v-8h18',
    proxies: 'M5 4h14a2 2 0 0 1 2 2v4a2 2 0 0 1-2 2H5a2 2 0 0 1-2-2V6a2 2 0 0 1 2-2Zm0 8a2 2 0 0 0-2 2v4a2 2 0 0 0 2 2h14a2 2 0 0 0 2-2v-4a2 2 0 0 0-2-2M7 8h1m-1 8h1',
    keys: 'M9 11a6 6 0 1 1 4 4l-2 2H8v3H3v-3l6-6M16 8h.01',
    usage: 'M3 13h4v8H3zM10 8h4v13h-4zM17 3h4v18h-4z',
    create: 'M12 5v14M5 12h14',
    copy: 'M8 8h12v13H8zM16 5V3H4v13h1',
    done: 'm4 12 5 5L20 6',
    download: 'M12 3v12m-5-5 5 5 5-5M4 16v4h16v-4',
    github: 'M6 18 18 6M7 6h11v11'
  }
  return <svg viewBox="0 0 24 24" aria-hidden="true" fill="none" stroke="currentColor"
    strokeWidth="2" strokeLinecap="round" strokeLinejoin="round"><path d={paths[name]} /></svg>
}

function ControlView(p: Control) {
  if (p.kind === 'switch') {
    return <Switch size={p.size} label={p.label} checked={!!p.value} disabled={p.disabled}
      theme={p.theme} color="#4958e3" onChange={next => { if (next !== p.value) p.change(next) }} />
  }
  if (p.kind === 'navigation') {
    // 收起时只隐藏文案，保留选项的键值和读屏名称，避免打断键盘焦点和镜片动画。
    const options = (p.options ?? []).map(({ value, label, icon }) => ({
      value, 'aria-label': label, label: p.collapsed ? null : label,
      icon: icon && <span title={p.collapsed ? label : undefined}><Glyph name={icon} /></span>
    }))
    return <GlassTabs orientation="vertical" aria-label={p.label} size={p.size}
      className="relay-navigation" highlightClassName="relay-selection"
      options={options} value={String(p.value)} onValueChange={p.change} />
  }
  if (p.kind === 'tabs') {
    return <GlassTabs aria-label={p.label} size={p.size} className="relay-tabs"
      options={p.options ?? []} value={String(p.value)} onValueChange={p.change} />
  }
  const icon = <Glyph name={p.copied ? 'done' : p.kind} />
  if (p.href) {
    return <GlassButton asChild material="tinted" size={p.size} icon={icon}
      className={p.kind === 'github' ? 'relay-paper' : 'relay-blue'}>
      <a href={p.href}>{p.label}</a>
    </GlassButton>
  }
  return <GlassButton material="tinted" size={p.size} icon={icon} tempo="quick"
    iconPosition={p.kind === 'create' ? 'start' : 'end'} disabled={p.disabled}
    title={p.title} aria-label={p.title || p.label} onClick={p.press}
    className={p.kind === 'copy' ? 'relay-copy' : 'relay-blue'}>{p.label}</GlassButton>
}

// Vue 和静态官网只负责提供状态和事件。保留同一个 React 根才能让焦点、弹簧
// 和手势跨更新连续，虚拟列表移出视口时调用 dispose 释放画布和事件监听。
export function mount(host: HTMLElement) {
  host.classList.add('relay-glass')
  const root = createRoot(host)
  return {
    update: (props: Control) => root.render(<ControlView {...props} />),
    dispose: () => root.unmount()
  }
}
