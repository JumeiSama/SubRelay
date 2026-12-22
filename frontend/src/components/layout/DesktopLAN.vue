<template>
  <button type="button" class="lan-button" :class="{ sharing: state?.active }"
    :title="t('nav.lanTitle')" aria-haspopup="dialog" :aria-expanded="open" @click="show">
    <svg class="lan-icon" aria-hidden="true" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.7">
      <rect x="8" y="2" width="8" height="6" rx="1.5"/><rect x="2" y="16" width="7" height="6" rx="1.5"/>
      <rect x="15" y="16" width="7" height="6" rx="1.5"/><path d="M12 8v4M5.5 16v-4h13v4"/>
    </svg>
    {{ t(!state || error ? 'nav.lan' : state.active ? 'nav.lanOn' : 'nav.lanOff') }}
    <span v-if="ip" class="lan-ip">{{ ip }}</span>
  </button>

  <BaseDialog :show="open" :title="t('nav.lanTitle')" width="narrow" @close="open = false">
    <section class="lan-settings">
      <div class="flex items-center justify-between gap-4">
        <strong>{{ t('nav.lanAllow') }}</strong>
        <RelayControl kind="switch" size="md" :label="t('nav.lanAllow')" :value="!!state?.active"
          :disabled="!state || (!state.active && !selected)" :pending="saving" @toggle="toggle" />
      </div>
      <p>{{ t('nav.lanHint') }}</p>
      <p v-if="error" role="alert" class="lan-error">{{ error }}</p>
      <p v-if="!state && !error" role="status">{{ t('common.loading') }}</p>
      <template v-if="state">
        <label v-if="!state.active && state.addresses.length" class="grid gap-2">
          {{ t('nav.lanAdapter') }}
          <select v-model="selected" class="input" :disabled="saving">
            <option v-for="addr in state.addresses" :key="addr.device + addr.prefix" :value="addr">
              {{ addr.device }} · {{ addr.prefix }}
            </option>
          </select>
        </label>
        <p v-else-if="!state.active" role="status">{{ t('nav.lanOffline') }}</p>
        <div v-if="ip" class="lan-address">
          <span>{{ t('nav.lanIP') }}</span>
          <RelayControl kind="copy" :label="ip" :title="t('nav.lanCopyIP')" :copied="ipCopied"
            :press="copyIP" />
        </div>
        <div v-if="state.active && state.url" class="lan-address lan-url">
          <span>{{ t('nav.lanCopy') }}</span>
          <RelayControl kind="copy" :label="state.url" :title="t('nav.lanCopy')" :copied="copied"
            :press="copyAddress" />
        </div>
      </template>
      <p>{{ t('nav.lanPrivacy') }}</p>
      <button v-if="error || !state?.addresses.length" type="button" class="btn btn-secondary"
        :disabled="loading || saving" @click="refresh">{{ t('common.refresh') }}</button>
    </section>
  </BaseDialog>
</template>

<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { apiClient } from '@/api/client'
import { useClipboard } from '@/composables/useClipboard'
import BaseDialog from '@/components/common/BaseDialog.vue'
import RelayControl from '@/components/common/RelayControl.vue'

type Address = { device: string, prefix: string }
type LANState = { addresses: Address[], active: Address | null, url: string }
const { t } = useI18n()
const { copied, copyToClipboard } = useClipboard()
const { copied: ipCopied, copyToClipboard: copyIPText } = useClipboard()
const open = ref(false)
const saving = ref(false)
const loading = ref(false)
const error = ref('')
const selected = ref<Address>()
const state = ref<LANState>()
// 网卡前缀保留了主机位。仅显示和复制时去掉掩码，绑定请求仍提交完整前缀，
// 这样多网卡切换不会改变后端校验的网段。共享期间以实际监听的网卡为准。
const ip = computed(() => {
  if (!state.value) return ''
  return (state.value.active ?? selected.value)?.prefix.split('/')[0] ?? ''
})
watch(ip, () => { ipCopied.value = false })
const endpoint = '/admin/lan'
let timer: number | undefined
let revision = 0

function apply(next: LANState) {
  // 数据源是当前监听套接字。刷新网卡时保留用户选中的项目，避免点按前突然切换网络。
  const previous = selected.value
  selected.value = next.active ?? next.addresses.find(addr =>
    addr.device === previous?.device && addr.prefix === previous?.prefix
  ) ?? next.addresses[0]
  if (next.url !== state.value?.url) copied.value = false
  state.value = next
}

async function refresh() {
  if (saving.value || loading.value) return
  const request = ++revision
  loading.value = true
  try {
    const { data } = await apiClient.get<LANState>(endpoint)
    if (request === revision) {
      apply(data)
      error.value = ''
    }
  } catch {
    if (request === revision) {
      error.value = t('nav.lanReadError')
      state.value = undefined
    }
  } finally {
    loading.value = false
  }
}

function show() {
  open.value = true
  void refresh()
}

async function toggle(enabled: boolean) {
  if (saving.value || (enabled && !selected.value)) return
  // 旧的状态查询可能在写入后才返回。忽略旧响应并等服务确认成功后再改变开关。
  ++revision
  saving.value = true
  error.value = ''
  try {
    const { data } = await apiClient.put<LANState>(endpoint, { enabled, address: selected.value })
    apply(data)
  } catch {
    error.value = t('nav.lanSaveError')
  } finally {
    saving.value = false
  }
}

async function copyIP() {
  if (ip.value) await copyIPText(ip.value)
}

async function copyAddress() {
  if (state.value?.url) await copyToClipboard(state.value.url)
}

onMounted(() => {
  void refresh()
  // 顶栏在未开启共享时也显示地址。可见时跟踪 DHCP 换址，窗口恢复时立即刷新，
  // 避免隐藏期间轮询，也避免用户从休眠唤醒后复制旧地址。
  document.addEventListener('visibilitychange', refreshVisible)
  timer = window.setInterval(refreshVisible, 5000)
})
function refreshVisible() {
  if (!document.hidden && (!open.value || !error.value || !state.value)) void refresh()
}
onBeforeUnmount(() => {
  window.clearInterval(timer)
  document.removeEventListener('visibilitychange', refreshVisible)
})
</script>

<style scoped>
.lan-button {
  display: inline-flex;
  align-items: center;
  gap: 7px;
  min-height: 32px;
  padding: 0 12px;
  border-radius: 999px;
  background: var(--pane);
  box-shadow: var(--shadow);
  color: var(--secondary);
  font-weight: 600;
  white-space: nowrap;
}
.lan-ip { font-variant-numeric: tabular-nums }
.lan-icon { width: 14px; height: 14px; flex: none }
.lan-button:hover, .lan-button.sharing { color: var(--accent); background: var(--tint) }
.lan-button:focus-visible { outline: 2px solid var(--accent); outline-offset: 2px }
.lan-settings { display: grid; gap: 16px; color: var(--ink) }
.lan-settings strong { font-size: 15px }
.lan-settings p { line-height: 1.65; color: var(--secondary) }
.lan-settings .lan-error { color: var(--danger) }
.lan-address { display: flex; align-items: center; justify-content: space-between; flex-wrap: wrap; gap: 8px }
</style>
