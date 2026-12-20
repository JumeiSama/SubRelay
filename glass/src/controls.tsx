import { createRoot } from 'react-dom/client'
import { GlassButton } from '@/components/liquid-glass/glass-button'
import { GlassTabs } from '@/components/liquid-glass/glass-tabs'
import { Switch } from '@/components/liquid-glass/controls/Switch'

type Control = {
  kind: 'create' | 'copy' | 'switch' | 'tabs' | 'download' | 'github'
  label: string
  value?: string | boolean
  options?: { value: string, label: string }[]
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
      color="#3862ed" onChange={next => { if (next !== p.value) p.change(next) }} />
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
