<template>
  <section v-if="state" class="mb-3 rounded-xl border border-gray-200 p-4 dark:border-gray-700">
    <div class="flex flex-wrap items-center gap-3">
      <strong>Mihomo · {{ state.feeds.length }} 个订阅</strong>
      <span :class="state.running ? 'badge badge-success' : 'badge'">{{ state.running ? '运行中' : '未运行' }}</span>
      <span class="text-sm">{{ state.status }}</span>
      <button class="btn btn-primary ml-auto" :disabled="busy" @click="edit()">添加订阅</button>
    </div>
    <div v-for="feed in state.feeds" :key="feed.id"
      class="mt-3 flex flex-wrap items-center gap-3 border-t border-gray-200 pt-3 text-sm dark:border-gray-700">
      <div class="mr-auto">
        <strong>{{ feed.name }}</strong> · {{ feed.count }} 个节点
        <p class="text-xs text-gray-500">{{ feed.auto ? '每 6 小时自动更新' : '本地 YAML' }} · {{ new Date(feed.updated).toLocaleString() }}</p>
        <p v-if="feed.error" class="text-red-500">{{ feed.error }}</p>
      </div>
      <button class="btn btn-secondary" :disabled="busy" :aria-expanded="expanded === feed.id"
        @click="expanded = expanded === feed.id ? undefined : feed.id; query = ''">
        {{ expanded === feed.id ? '收起节点' : '选择节点' }} · 已启用 {{ feed.nodes.filter(n => n.port).length }}
      </button>
      <button class="btn btn-secondary" :disabled="busy" @click="sync('refresh', feed.id)">{{ feed.auto ? '更新' : '重新加载' }}</button>
      <button class="btn btn-secondary" :disabled="busy" @click="edit(feed)">更换来源</button>
      <button class="text-red-500" :disabled="busy" @click="remove(feed)">删除</button>
      <div v-if="expanded === feed.id" class="w-full">
        <input v-model.trim="query" class="input mb-2 w-full" type="search" placeholder="搜索节点名称" aria-label="搜索节点名称" />
        <div class="max-h-72 overflow-y-auto">
          <div v-for="node in feed.nodes.filter(n => n.name.toLowerCase().includes(query.toLowerCase()))"
            :key="node.name" class="flex items-center gap-3 py-1">
            <span class="mr-auto break-all">{{ node.name }}</span>
            <span v-if="node.port" class="font-mono">127.0.0.1:{{ node.port }}</span>
            <button :class="node.port ? 'btn btn-secondary' : 'btn btn-primary'" :disabled="busy"
              @click="sync(node.port ? 'disable' : 'enable', feed.id, node.name)">
              {{ node.port ? '停用' : '启用' }}
            </button>
          </div>
        </div>
      </div>
    </div>
    <div v-if="open" class="mt-3 space-y-3">
      <input v-model.trim="name" class="input w-full" placeholder="订阅名称，例如 香港专线" maxlength="24" :disabled="id !== undefined" />
      <p class="text-sm">{{ id === undefined ? '新节点默认关闭。保存后选择需要的节点并启用。' : '仅替换当前来源，同名节点沿用账号绑定，消失的节点将被阻断。' }}</p>
      <textarea v-model="source" class="input w-full" rows="3" autocomplete="off" spellcheck="false"
        placeholder="可信 HTTPS 订阅地址，或粘贴含 proxies 的 Clash YAML" />
      <div class="flex gap-2">
        <button class="btn btn-primary" :disabled="busy || !source.trim() || !name" @click="sync(id === undefined ? 'add' : 'replace', id)">
          {{ busy ? '同步中…' : '保存并应用' }}
        </button>
        <button class="btn btn-secondary" :disabled="busy" @click="close">取消</button>
      </div>
    </div>
    <p class="mt-2 text-xs text-gray-500">点击「选择节点」，仅启用的节点分配本机端口。停用前请先解除绑定。编辑账号时，选择 M · 开头的代理即可固定出口。应用变更会短暂重启内核。</p>
    <p v-if="error" class="mt-2 text-sm text-red-500">{{ error }}</p>
  </section>
</template>
<script setup lang="ts">
import { onMounted, ref } from 'vue'
import { apiClient } from '@/api/client'
type Feed = { nodes: {name: string; port: number}[]; id: number; name: string; count: number; auto: boolean; updated: string; error: string }
type Status = { running: boolean; status: string; feeds: Feed[]; error?: string }
const emit = defineEmits<{ changed: [] }>()
const state = ref<Status>()
const source = ref('')
const name = ref('')
const id = ref<number>()
const expanded = ref<number>()
const query = ref('')
const busy = ref(false)
const open = ref(false)
const error = ref('')
const path = '/admin/proxies/mihomo'
// 服务端只返回各订阅的摘要，不在浏览器中回显含密钥的地址。
onMounted(async () => {
  try { state.value = (await apiClient.get<Status>(path)).data } catch { /* 非桌面版本没有内核 */ }
})
function close() {
  open.value = false
  source.value = ''
  error.value = ''
}
function edit(feed?: Feed) {
  close()
  id.value = feed?.id
  name.value = feed?.name ?? ''
  open.value = true
}
function remove(feed: Feed) {
  if (window.confirm('删除「' + feed.name + '」？已绑定该订阅的账号将阻断连接，重新添加不会恢复旧绑定。')) {
    void sync('delete', feed.id)
  }
}
async function sync(action: string, target?: number, node?: string) {
  busy.value = true
  error.value = ''
  const value = source.value.trim()
  try {
    const input = action === 'add' || action === 'replace'
      ? { name: name.value, ...(/^https?:/i.test(value) ? { url: value } : { yaml: value }) } : {}
    state.value = (await apiClient.post<Status>(path, { action, id: target, node, ...input }, { timeout: 60000 })).data
    if (state.value.error) error.value = state.value.error
    else {
      // 导入完成后直接显示节点，避免用户误以为空代理表表示导入失败。
      if (action === 'add') {
        expanded.value = state.value.feeds.at(-1)?.id
        query.value = ''
      }
      if (action === 'add' || action === 'replace') close()
      emit('changed')
    }
  } catch { error.value = '同步请求失败，请检查服务运行状态。' }
  finally { busy.value = false }
}
</script>
