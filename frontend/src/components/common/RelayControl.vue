<template>
  <span ref="host" class="relay-glass" :data-control="kind" :title="title"
    :aria-busy="pending || undefined" @pointerdown.capture="guardPending" @keydown.capture="guardPending" />
</template>

<script setup lang="ts">
import { desktopDark } from '@/desktopAppearance'
import { onBeforeUnmount, onMounted, ref, watchEffect } from 'vue'

const props = withDefaults(defineProps<{
  kind: 'create' | 'switch' | 'copy' | 'tabs' | 'navigation'
  label: string
  title?: string
  value?: boolean | string
  options?: Array<{value: string, label: string, icon?: string}>
  collapsed?: boolean
  size?: 'sm' | 'md' | 'lg'
  disabled?: boolean
  pending?: boolean
  copied?: boolean
  press?: () => void | Promise<void>
}>(), { size: 'sm' })
const emit = defineEmits<{
  toggle: [value: boolean]
  select: [value: string]
}>()
const host = ref<HTMLElement>()
type MountedControl = { update: (props: object) => void, dispose: () => void }
let control: MountedControl | undefined

// 滑动在 pointerup 提交。立即禁用原生按钮会吞掉随后的 click，令组件把下一次
// 空格键误认为同一次点击。只拦截新的按下操作，允许焦点、Tab 和原手势正常结束。
function guardPending(event: PointerEvent | KeyboardEvent) {
  if (!props.pending || (event instanceof KeyboardEvent && ![' ', 'Enter'].includes(event.key))) return
  event.preventDefault()
  event.stopPropagation()
}

onMounted(() => {
  // 桌面打包时在 Vue 启动前加载本机控件包，服务器构建不需要 React 或 WebGL。
  const kit = (window as Window & { SubRelayGlass?: { mount: (host: HTMLElement) => MountedControl } }).SubRelayGlass
  if (!host.value || !kit) throw new Error('Missing SubRelay controls')
  control = kit.mount(host.value)
  // 解构读取每个 prop，Vue 会在语言、禁用状态和选中值变化时同步刷新控件。
  watchEffect(() => control?.update({
    ...props,
    // 只让滑动开关订阅主题变化，避免重建其它控件并中断手势。
    theme: props.kind === 'switch' ? (desktopDark.value ? 'dark' : 'light') : undefined,
    change: (next: boolean | string) => {
      if (typeof next === 'boolean') emit('toggle', next)
      else emit('select', next)
    }
  }))
})
onBeforeUnmount(() => control?.dispose())
</script>
