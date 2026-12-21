<template>
  <button type="button" class="lan-button" :class="{ sharing: state?.active }"
    aria-haspopup="dialog" :aria-expanded="open" @click="show">
    <span aria-hidden="true" />
    {{ t(state?.active ? 'nav.lanOn' : 'nav.lan') }}
  </button>

  <BaseDialog :show="open" :title="t('nav.lanTitle')" width="narrow" @close="open = false">
    <section class="lan-settings">
      <div class="flex items-center justify-between gap-4">
        <strong>{{ t('nav.lanAllow') }}</strong>
        <RelayControl kind="switch" size="md" :label="t('nav.lanAllow')" :value="!!state?.active"
          :disabled="!state?.active && !selected" :pending="saving" @toggle="toggle" />
      </div>
      <p>{{ t('nav.lanHint') }}</p>
      <p v-if="error" role="alert" class="lan-error">{{ error }}</p>
      <p v-if="!state && !error" role="status">{{ t('common.loading') }}</p>
      <template v-if="state">
        <div v-if="state.active" class="lan-url">
          <span>{{ t('nav.lanCopy') }}</span>
          <RelayControl kind="copy" :label="state.url" :title="t('nav.lanCopy')" :copied="copied"
            :press="copyAddress" />
        </div>
        <label v-else-if="state.addresses.length" class="grid gap-2">
          {{ t('nav.lanAdapter') }}
          <select v-model="selected" class="input" :disabled="saving">
            <option v-for="addr in state.addresses" :key="addr.device + addr.prefix" :value="addr">
              {{ addr.device }} · {{ addr.prefix }}
            </option>
          </select>
        </label>
        <p v-else role="status">{{ t('nav.lanOffline') }}</p>
      </template>
      <p>{{ t('nav.lanPrivacy') }}</p>
      <button v-if="error || !state?.addresses.length" type="button" class="btn btn-secondary"
        :disabled="loading || saving" @click="refresh">{{ t('common.refresh') }}</button>
    </section>
  </BaseDialog>
</template>

<script setup lang="ts">
import { onBeforeUnmount, onMounted, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { apiClient } from '@/api/client'
import { useClipboard } from '@/composables/useClipboard'
import BaseDialog from '@/components/common/BaseDialog.vue'
import RelayControl from '@/components/common/RelayControl.vue'

type Address = { device: string, prefix: string }
type LANState = { addresses: Address[], active: Address | null, url: string }
const { t } = useI18n()
const { copied, copyToClipboard } = useClipboard()
const open = ref(false)
const saving = ref(false)
const loading = ref(false)
const error = ref('')
const selected = ref<Address>()
const state = ref<LANState>()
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
    if (request === revision) error.value = t('nav.lanReadError')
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

async function copyAddress() {
  if (state.value?.url) await copyToClipboard(state.value.url)
}

onMounted(() => {
  void refresh()
  // 后端在 DHCP 换址时主动停止共享，仅在需要时同步可见状态。
  timer = window.setInterval(() => {
    if ((state.value?.active || open.value) && !error.value) void refresh()
  }, 5000)
})
onBeforeUnmount(() => window.clearInterval(timer))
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
.lan-button span { width: 7px; height: 7px; border-radius: 50%; background: currentColor }
.lan-button:hover, .lan-button.sharing { color: var(--accent); background: var(--tint) }
.lan-button:focus-visible { outline: 2px solid var(--accent); outline-offset: 2px }
.lan-settings, .lan-url { display: grid; gap: 16px; color: var(--ink) }
.lan-settings strong { font-size: 15px }
.lan-settings p { line-height: 1.65; color: var(--secondary) }
.lan-settings .lan-error { color: var(--danger) }
.lan-url { justify-items: start; gap: 8px }
</style>
