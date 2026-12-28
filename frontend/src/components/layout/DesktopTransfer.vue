<template>
  <button type="button" class="sidebar-link w-full" :class="{ 'sidebar-link-collapsed': collapsed }"
    :title="t('desktopTransfer.title')" :aria-label="t('desktopTransfer.title')"
    aria-haspopup="dialog" :aria-expanded="open" @click="show">
    <Icon name="database" class="shrink-0" aria-hidden="true" />
    <span v-if="!collapsed">{{ t('desktopTransfer.title') }}</span>
  </button>

  <BaseDialog :show="open" :title="t('desktopTransfer.title')"
    :show-close-button="!busy" :close-on-escape="!busy" @close="close">
    <section class="transfer" :aria-busy="busy">
      <p v-if="!state && busy" role="status">{{ t('common.loading') }}</p>
      <div v-if="confirming" class="transfer-content" role="status">
        <strong>{{ t('desktopTransfer.confirm.' + confirming) }}</strong>
        <p v-if="confirming === 'restore'" class="break-all">{{ file?.name }}</p>
        <p>{{ t('desktopTransfer.explain.' + confirming) }}</p>
      </div>
      <div v-else-if="state?.pending" class="transfer-content" role="status">
        <strong class="transfer-success">
          <Icon name="checkCircle" aria-hidden="true" />{{ t('desktopTransfer.pending') }}
        </strong>
        <dl v-if="state.counts" class="transfer-counts">
          <div v-for="field in countFields" :key="field">
            <dt>{{ t('desktopTransfer.counts.' + field) }}</dt>
            <dd>{{ state.counts[field] }}</dd>
          </div>
        </dl>
        <p>{{ t('desktopTransfer.restart') }}</p>
      </div>

      <!-- 确认时保留输入，返回上一步无需再次选文件。切换模式、完成或关闭时清空敏感字段。 -->
      <div v-if="state && !state.pending" v-show="!confirming" class="transfer-content">
        <RelayControl kind="tabs" size="md" :label="t('desktopTransfer.title')" :value="mode"
          :options="modes" :inert="busy || undefined" @select="selectMode" />
        <p v-if="mode === 'export'">{{ t('desktopTransfer.scope') }}</p>
        <p v-else>{{ t('desktopTransfer.restoreHint') }}</p>

        <form id="desktop-transfer" class="transfer-content" autocomplete="off" @submit.prevent="submit" @input="clearMessage">
          <div v-if="mode === 'restore'">
            <label class="input-label" for="transfer-file">{{ t('desktopTransfer.file') }}</label>
            <div class="transfer-file">
              <input id="transfer-file" ref="picker" type="file" class="hidden" accept=".subrelay"
                :disabled="busy" @change="selectFile" />
              <button type="button" class="btn btn-secondary shrink-0" :disabled="busy" @click="picker?.click()">
                <Icon name="upload" aria-hidden="true" />{{ t('common.chooseFile') }}
              </button>
              <span class="truncate" aria-live="polite" :title="file?.name">{{ file?.name || t('common.noFileSelected') }}</span>
            </div>
          </div>
          <label>
            <span class="input-label">{{ t('desktopTransfer.password') }}</span>
            <input v-model="password" type="password" class="input" :disabled="busy"
              :autocomplete="mode === 'export' ? 'new-password' : 'off'"
              :placeholder="t(mode === 'export' ? 'desktopTransfer.length' : 'desktopTransfer.restorePassword')" />
          </label>
          <label v-if="mode === 'export'">
            <span class="input-label">{{ t('desktopTransfer.repeat') }}</span>
            <input v-model="repeat" type="password" class="input" autocomplete="new-password" :disabled="busy" />
          </label>
          <p v-if="password && !validPassword" class="transfer-error" role="alert">{{ t('desktopTransfer.length') }}</p>
          <p v-else-if="mode === 'export' && repeat && password !== repeat" class="transfer-error" role="alert">
            {{ t('desktopTransfer.mismatch') }}
          </p>
        </form>
        <div v-if="mode === 'export'" class="transfer-privacy">
          <Icon name="lock" size="sm" class="mt-0.5 shrink-0" aria-hidden="true" />
          <p>{{ t('desktopTransfer.privacy') }}</p>
        </div>
      </div>

      <p v-if="notice && !confirming" class="transfer-success" role="status">{{ notice }}</p>
      <p v-if="error" class="transfer-error" role="alert">{{ error }}</p>
    </section>
    <template #footer>
      <template v-if="confirming">
        <button type="button" class="btn btn-secondary" :disabled="busy" @click="confirming = undefined">{{ t('common.back') }}</button>
        <button type="button" class="btn btn-primary" :disabled="busy" @click="confirmSwitch">
          {{ busy ? t('common.processing') : t('desktopTransfer.confirm.' + confirming) }}
        </button>
      </template>
      <template v-else-if="state?.pending">
        <button type="button" class="btn btn-secondary" @click="confirming = 'cancel'">{{ t('desktopTransfer.cancel') }}</button>
        <button type="button" class="btn btn-primary" @click="close">{{ t('common.close') }}</button>
      </template>
      <template v-else>
        <button v-if="state?.canRevert" type="button" class="transfer-revert mr-auto" :disabled="busy"
          @click="review('revert')">{{ t('desktopTransfer.revert') }}</button>
        <button type="button" class="btn btn-secondary" :disabled="busy" @click="close">{{ t('common.close') }}</button>
        <button v-if="state" type="submit" form="desktop-transfer" class="btn btn-primary" :disabled="!ready">
          <Icon v-if="mode === 'export'" name="download" aria-hidden="true" />
          {{ busy ? t('common.processing') : t(mode === 'export' ? 'desktopTransfer.save' : 'desktopTransfer.restore') }}
        </button>
        <button v-else type="button" class="btn btn-primary" :disabled="busy" @click="run({ action: 'status' })">
          {{ t('common.refresh') }}
        </button>
      </template>
    </template>
  </BaseDialog>
</template>

<script setup lang="ts">
import { computed, onBeforeUnmount, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import {
  countFields, maxBackupSize, saveBackup, transfer, TransferError,
  type TransferRequest, type TransferState
} from '@/api/desktopTransfer'
import BaseDialog from '@/components/common/BaseDialog.vue'
import RelayControl from '@/components/common/RelayControl.vue'
import Icon from '@/components/icons/Icon.vue'

defineProps<{ collapsed: boolean }>()
const { t } = useI18n()
const open = ref(false)
const busy = ref(false)
const mode = ref<'export' | 'restore'>('export')
const modes = computed(() => [
  { value: 'export', label: t('desktopTransfer.export') },
  { value: 'restore', label: t('desktopTransfer.restore') }
])
const state = ref<TransferState>()
const confirming = ref<'restore' | 'cancel' | 'revert'>()
const password = ref('')
const repeat = ref('')
const file = ref<File>()
const picker = ref<HTMLInputElement>()
const notice = ref('')
const error = ref('')
let controller: AbortController | undefined

// 与 Go 按 Unicode 码点计数的规则一致。HTML maxlength 按 UTF-16 单元计算，
// 会错误截断含表情等补充字符的密码，导致换机器后无法解密。
const validPassword = computed(() => {
  const length = Array.from(password.value).length
  return length >= 8 && length <= 256
})
const ready = computed(() => !busy.value && !!state.value && !state.value.pending && validPassword.value &&
  (mode.value === 'export' ? password.value === repeat.value : !!file.value))

function clearFields() {
  password.value = ''
  repeat.value = ''
  file.value = undefined
  if (picker.value) picker.value.value = ''
}

function clearMessage() {
  notice.value = ''
  error.value = ''
}

function show() {
  if (open.value) return
  open.value = true
  mode.value = 'export'
  void run({ action: 'status' })
}

function close() {
  if (busy.value) return
  open.value = false
  state.value = undefined
  confirming.value = undefined
  clearFields()
  clearMessage()
}

function selectMode(next: string) {
  if (busy.value || next === mode.value || (next !== 'export' && next !== 'restore')) return
  clearFields()
  clearMessage()
  mode.value = next
}

function selectFile(event: Event) {
  const input = event.target as HTMLInputElement
  const selected = input.files?.[0]
  if (!selected) return
  clearMessage()
  // 只做大小和扩展名提示，加密文件的真实性和内容由本机服务校验。
  input.value = ''
  file.value = undefined
  if (selected.size > maxBackupSize) error.value = t('desktopTransfer.tooLarge')
  else if (!selected.size || !/\.subrelay$/i.test(selected.name)) error.value = t('desktopTransfer.wrongType')
  else file.value = selected
}

function review(action: 'restore' | 'revert') {
  clearMessage()
  confirming.value = action
}

function submit() {
  if (!ready.value || confirming.value) return
  if (mode.value === 'export') void run({ action: 'export', password: password.value })
  else review('restore')
}

function confirmSwitch() {
  const action = confirming.value
  if (!action || busy.value) return
  if (action === 'restore') {
    if (file.value && ready.value) void run({ action, password: password.value, file: file.value })
  } else {
    void run({ action })
  }
}

async function run(request: TransferRequest) {
  if (busy.value) return
  busy.value = true
  clearMessage()
  controller = new AbortController()
  // 服务端恢复最长可执行两分钟。请求中断后只刷新状态，不自动重复创建数据库。
  const timeout = window.setTimeout(() => controller?.abort(), request.action === 'status' ? 10_000 : 135_000)
  try {
    const result = await transfer(request, controller.signal)
    if ('backup' in result) {
      saveBackup(result.backup)
      // 原生保存面板仍可取消。此时只能说明已请求保存，不能声称文件已经落盘。
      notice.value = t('desktopTransfer.download')
    } else {
      state.value = result
      if (request.action === 'cancel') notice.value = t('desktopTransfer.cancelled')
    }
    clearFields()
  } catch (cause) {
    const status = cause instanceof TransferError ? cause.status : 0
    if (status === 400 && request.action === 'restore') {
      password.value = ''
      error.value = t('desktopTransfer.invalid')
    } else if (status === 413) {
      error.value = t('desktopTransfer.tooLarge')
    } else {
      // 无法确认时撤下旧状态，要求重新读取，避免用已过期的“切回”或“恢复”按钮。
      state.value = undefined
      clearFields()
      if (status === 401 || status === 403) error.value = t('desktopTransfer.session')
      else if (status === 409) error.value = t('desktopTransfer.conflict')
      else if (status === 500 || status === 400) error.value = t('desktopTransfer.storage')
      else error.value = t('desktopTransfer.unavailable')
    }
  } finally {
    window.clearTimeout(timeout)
    controller = undefined
    busy.value = false
    confirming.value = undefined
  }
}

onBeforeUnmount(() => controller?.abort())
</script>

<style scoped>
.transfer, .transfer-content { display: grid; gap: 14px; color: var(--ink); min-width: 0 }
.transfer p, .transfer-file, .transfer-counts dt { color: var(--secondary); line-height: 1.6 }
.transfer strong { display: flex; align-items: center; gap: 7px; font-size: 15px }
.transfer label { min-width: 0 }
.transfer-file, .transfer-privacy { display: flex; gap: 10px; min-width: 0 }
.transfer-file { align-items: center }
.transfer-privacy { color: var(--secondary); font-size: 12px }
.transfer-counts { display: grid; grid-template-columns: repeat(3, minmax(0, 1fr)); gap: 14px;
  padding: 16px; border-radius: 12px; background: var(--hover) }
.transfer-counts dd { font-variant-numeric: tabular-nums; font-size: 18px; font-weight: 600 }
.transfer-revert { font-size: 13px; color: var(--accent) }
.transfer-revert:hover { text-decoration: underline }
.transfer .transfer-success { color: var(--success) }
.transfer .transfer-error { color: var(--danger) }
</style>
