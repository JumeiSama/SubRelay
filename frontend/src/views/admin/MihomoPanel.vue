<template>
  <section v-if="state" class="mb-3 rounded-xl border border-gray-200 p-4 dark:border-gray-700">
    <div class="flex flex-wrap items-center gap-3">
      <strong>Mihomo</strong>
      <span :class="state.running ? 'badge badge-success' : 'badge'">{{ state.running ? '运行中' : '未运行' }}</span>
      <span class="text-sm">{{ state.status }}</span>
      <span v-if="state.auto" class="text-xs text-gray-500">每 6 小时更新 · {{ new Date(state.updated).toLocaleString() }}</span>
      <button class="btn btn-secondary ml-auto" :disabled="busy" @click="sync('refresh')"
        v-if="state.running || state.auto">{{ state.auto ? '立即更新' : '重新加载' }}</button>
      <button class="btn btn-primary" @click="open = !open">{{ open ? '收起' : '导入订阅' }}</button>
    </div>
    <div v-if="open" class="mt-3 space-y-3">
      <p class="text-sm">导入会替换当前订阅。同名节点沿用原账号绑定，移除的节点将阻断连接。仅导入可信来源。</p>
      <textarea v-model="source" class="input w-full" rows="3" autocomplete="off" spellcheck="false"
        placeholder="HTTPS 订阅地址，或粘贴含 proxies 的 Clash YAML（文本不自动更新）" />
      <button class="btn btn-primary" :disabled="busy || !source.trim()" @click="sync('import')">
        {{ busy ? '同步中…' : '导入并应用' }}
      </button>
    </div>
    <p class="mt-2 text-xs text-gray-500">在下表测试延迟和出口 IP。编辑账号时，选择 M · 开头的代理即可固定出口。节点失效时阻断该线路。</p>
    <p v-if="error" class="mt-2 text-sm text-red-500">{{ error }}</p>
  </section>
</template>
<script setup lang="ts">
import { onMounted, ref } from 'vue'
import { apiClient } from '@/api/client'
type Status = { running: boolean; status: string; auto: boolean; updated: string }
const emit = defineEmits<{ changed: [] }>()
const state = ref<Status>()
const source = ref('')
const busy = ref(false)
const open = ref(false)
const error = ref('')
const path = '/admin/proxies/mihomo'
// 服务端仅返回状态，避免在页面重新显示含密钥的订阅地址。
onMounted(async () => {
  try { state.value = (await apiClient.get<Status>(path)).data } catch { /* 非桌面版本没有内核 */ }
})
async function sync(action: string) {
  busy.value = true
  error.value = ''
  const value = source.value.trim()
  try {
    const body = action === 'refresh' ? { action } : /^https?:/i.test(value) ? { url: value } : { yaml: value }
    state.value = (await apiClient.post<Status>(path, body, { timeout: 60000 })).data
    if (state.value.status.includes('个可用配置')) {
      source.value = ''
      open.value = false
    }
    emit('changed')
  } catch { error.value = '同步请求失败，请检查服务运行状态。' }
  finally { busy.value = false }
}
</script>
