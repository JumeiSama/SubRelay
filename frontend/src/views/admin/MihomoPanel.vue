<template>
  <div v-if="stale" role="alert" class="mb-3 flex flex-wrap items-center gap-2 text-sm">
    <strong>代理状态未知</strong>
    <span>{{ checked ? '上次读取 ' + checked + '，以下为历史状态' : '暂时无法连接本机服务' }}</span>
    <button class="btn btn-secondary" :disabled="busy" @click="readHealth">重试</button>
  </div>
  <section v-if="state" class="relay-feeds mb-3 rounded-xl border border-gray-200 p-4 dark:border-gray-700">
    <div class="flex flex-wrap items-center gap-3">
      <strong>Mihomo · {{ state.feeds.length }} 个订阅</strong>
      <span v-if="!stale" :class="state.running ? 'badge badge-success' : 'badge'">{{ state.running ? '运行中' : '未运行' }}</span>
      <span v-if="!stale" class="text-sm">{{ state.status }}</span>
      <span v-if="!stale && state.abnormal" class="text-sm text-red-500">{{ state.abnormal }} 个异常节点</span>
      <span v-if="checked && !stale" class="text-xs text-gray-500">{{ checked }} 刷新</span>
      <div class="ml-auto flex flex-wrap items-center gap-2">
        <button v-if="state.ports" class="btn btn-secondary" :disabled="busy" :aria-busy="restarting"
          title="从本机配置重启 Mihomo，现有代理连接会中断。端口、订阅与账号绑定不变。"
          @click="sync('restart')">
          <svg aria-hidden="true" width="16" height="16" viewBox="0 0 24 24" fill="none" stroke="currentColor"
            stroke-width="1.9" stroke-linecap="round" stroke-linejoin="round" :class="{'motion-safe:animate-spin': restarting}">
            <path d="M20 11a8 8 0 1 0-2 6M20 4v7h-7"/>
          </svg>{{ restarting ? '重启中…' : '重启内核' }}
        </button>
        <RelayControl v-if="isDesktop" kind="create" label="添加订阅" :disabled="busy" :press="() => edit()" />
        <button v-else class="btn btn-primary" :disabled="busy" @click="edit()">添加订阅</button>
      </div>
    </div>
    <p v-if="recovered && !stale" class="mt-2 text-sm" aria-live="polite">{{ recovered }}</p>
    <p v-if="state.brokenBackups?.length" class="mt-2 text-sm text-red-500">
      代理 #{{ state.brokenBackups.join('、#') }} 的备用记录已失效，请编辑这些代理并重新选择备用节点。
    </p>
    <p v-if="state.bindingsUnknown" class="mt-2 text-sm text-red-500">暂时无法核对账号与备用代理引用。</p>
    <div v-if="state.ports" class="relay-core-info mt-2 flex flex-wrap gap-x-3 gap-y-1 text-xs" aria-live="polite">
      <details v-if="state.history?.length">
        <summary class="cursor-pointer">{{ state.lastRestart }} · 恢复记录</summary>
        <p v-for="(line, index) in state.history" :key="index">{{ line }}</p>
      </details>
      <span v-else-if="state.lastRestart">{{ state.lastRestart }}</span>
      <strong v-if="state.missing?.length" class="text-red-500">
        节点已移除，原端口已阻断
        <span v-for="port in state.missing" :key="port">{{ port }}（{{ state.bindings?.[port] ?? '—' }} 个账号） </span>
      </strong>
      <span v-if="state.sharedHostMax > 1">{{ state.sharedHostMax }} 个节点共用同一上游主机，切换端口可能仍受同一故障影响。</span>
      <strong v-if="state.warning" class="text-red-500">{{ state.warning }}</strong>
    </div>
    <div v-for="feed in state.feeds" :key="feed.id"
      class="mt-3 flex flex-wrap items-center gap-3 border-t border-gray-200 pt-3 text-sm dark:border-gray-700">
      <div class="mr-auto">
        <strong>{{ feed.name }}</strong> · {{ feed.count }} 个节点
        <p class="text-xs text-gray-500">{{ feed.auto ? '每 6 小时自动更新' : '本地 YAML' }} · {{ new Date(feed.updated).toLocaleString() }}</p>
        <p v-if="feed.auto && feed.next" class="text-xs text-gray-500">下次尝试 {{ new Date(feed.next).toLocaleString() }}</p>
        <p v-if="feed.added || feed.removed" class="text-xs">上次更新新增 {{ feed.added }} 个，移除 {{ feed.removed }} 个</p>
        <p v-if="feed.error" class="text-red-500">{{ feed.error }}</p>
      </div>
      <button class="btn btn-secondary" :disabled="busy" :aria-expanded="expanded === feed.id"
        @click="expand(expanded === feed.id ? undefined : feed.id)">
        {{ expanded === feed.id ? '收起节点' : '选择节点' }} · 已启用 {{ feed.nodes.filter(n => n.port).length }}
      </button>
      <button class="btn btn-secondary" :disabled="busy" @click="sync('refresh', feed.id)">{{ feed.auto ? '更新' : '重新加载' }}</button>
      <button class="btn btn-secondary" :disabled="busy" @click="edit(feed)">更换来源</button>
      <button class="text-red-500" :disabled="busy" @click="remove(feed)">删除</button>
      <div v-if="expanded === feed.id" class="w-full">
        <div class="mb-2 flex flex-wrap gap-2">
          <input v-model.trim="query" class="input min-w-40 flex-1" type="search"
            placeholder="搜索节点名称" aria-label="搜索节点名称" />
          <select v-model="filter" class="input w-auto" aria-label="筛选节点状态">
            <option value="all">全部状态</option>
            <option value="on">已启用</option>
            <option value="off">未启用</option>
          </select>
        </div>
        <div class="flex flex-wrap items-center gap-3 border-b border-gray-200 py-2 dark:border-gray-700">
          <label class="flex items-center gap-2">
            <input type="checkbox" :checked="visible.length > 0 && visibleSelected === visible.length"
              :indeterminate="visibleSelected > 0 && visibleSelected < visible.length"
              :disabled="busy || !visible.length" @change="toggleVisible" />
            全选结果 ({{ visible.length }})
          </label>
          <span class="text-gray-500" aria-live="polite">
            已选 {{ selected.size }}<template v-if="selected.size > visibleSelected">（含筛选外 {{ selected.size - visibleSelected }}）</template>
          </span>
          <button class="mr-auto text-primary-600 disabled:opacity-50" :disabled="busy || !selected.size"
            @click="selected.clear()">清空选择</button>
          <button class="btn btn-primary" :disabled="busy || !toEnable.length"
            @click="sync('enable', feed.id, toEnable)">批量启用 ({{ toEnable.length }})</button>
          <button class="btn btn-secondary" :disabled="busy || !toDisable.length"
            @click="sync('disable', feed.id, toDisable)">批量停用 ({{ toDisable.length }})</button>
        </div>
        <div class="max-h-72 overflow-y-auto">
          <p v-if="!visible.length" class="py-4 text-center text-gray-500">没有匹配的节点</p>
          <label v-for="node in visible" :key="node.name"
            class="flex cursor-pointer items-center gap-3 rounded px-1 py-2 hover:bg-gray-50 dark:hover:bg-gray-800"
            :class="{ 'bg-primary-50 dark:bg-primary-900/20': selected.has(node.name) }">
            <input v-model="selected" type="checkbox" :value="node.name" :disabled="busy" />
            <span class="mr-auto min-w-0 break-all">{{ node.name }}
              <span v-if="node.port && !stale" class="block text-xs text-gray-500">
                {{ state.bindings?.[node.port] ?? '—' }} 个账号 · 入口{{ node.entry ?? '待检查' }}
                <template v-if="node.checked && !node.checked.startsWith('0001')">（{{ new Date(node.checked).toLocaleTimeString() }}）</template>
                · {{ node.health?.success ? '上次连通 ' + new Date(node.health.success).toLocaleString() : '暂无上游成功记录' }}
                <strong v-if="node.health?.failures" class="text-red-500">{{ node.health.cause }} · 连续 {{ node.health.failures }} 次</strong>
              </span>
            </span>
            <span v-if="node.port" class="shrink-0 font-mono" :class="{ 'text-red-500': !stale && (node.entry !== '正常' || node.health?.failures) }">127.0.0.1:{{ node.port }}</span>
            <span v-else class="shrink-0 text-gray-500">未启用</span>
          </label>
        </div>
        <p v-if="notice" role="status" class="mt-2 max-h-24 overflow-y-auto break-all text-sm">{{ notice }}</p>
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
    <p class="mt-2 text-xs text-gray-500">切换筛选会保留勾选。停用时跳过有引用的节点。生效线路不变时保留连接，变更线路或重启内核会中断现有连接。</p>
    <p v-if="error" class="mt-2 text-sm text-red-500">{{ error }}</p>
  </section>
</template>
<script setup lang="ts">
import { computed, onMounted, onUnmounted, ref } from 'vue'
import { isDesktop } from '@/desktop'
import RelayControl from '@/components/common/RelayControl.vue'
import { apiClient } from '@/api/client'
type FeedNode = { name: string; port: number; entry?: string; checked?: string
  health?: { success: number; failed: number; failures: number; cause: string } }
type Feed = { nodes: FeedNode[]; added?: number; removed?: number; next?: string; id: number; name: string; count: number; auto: boolean; updated: string; error: string }
type Status = { running: boolean; status: string; feeds: Feed[]; error?: string
  disableResult?: { disabledIds: number[]; staleIds: number[] }
  bindings?: Record<number, number>; missing?: number[]; brokenBackups?: number[]; bindingsUnknown?: boolean
  abnormal?: number; history?: string[]; ports: number; lastRestart?: string; warning?: string; sharedHostMax: number }
const emit = defineEmits<{ changed: [] }>()
const state = ref<Status>()
const stale = ref(false)
const checked = ref('')
const recovered = ref('')
// 网络中断后保留勾选与草稿，同时撤下旧的绿色状态。通知在下次成功读取后清除。
function accept(next: Status) {
  recovered.value = stale.value ? '已重新连接本机服务' :
    state.value?.abnormal && !next.abnormal && next.running ? '异常节点已恢复' : ''
  checked.value = new Date().toLocaleTimeString()
  stale.value = false
  state.value = next
}
const source = ref('')
const name = ref('')
const id = ref<number>()
const expanded = ref<number>()
const query = ref('')
const filter = ref<'all' | 'on' | 'off'>('all')
const selected = ref(new Set<string>())
const notice = ref('')
const nodes = computed(() => state.value?.feeds.find(feed => feed.id === expanded.value)?.nodes ?? [])
const visible = computed(() => {
  const keyword = query.value.toLowerCase()
  return nodes.value.filter(node => node.name.toLowerCase().includes(keyword)
    && (filter.value === 'all' || Boolean(node.port) === (filter.value === 'on')))
})
const visibleSelected = computed(() => visible.value.filter(node => selected.value.has(node.name)).length)
// 操作范围取整个订阅的勾选，允许分几次搜索凑齐一批。按钮显示实际会变化的数量。
const chosen = computed(() => nodes.value.filter(node => selected.value.has(node.name)))
const toEnable = computed(() => chosen.value.filter(node => !node.port).map(node => node.name))
const toDisable = computed(() => chosen.value.filter(node => node.port).map(node => node.name))
function toggleVisible() {
  const all = visibleSelected.value === visible.value.length
  for (const node of visible.value) {
    if (all) selected.value.delete(node.name)
    else selected.value.add(node.name)
  }
}
function expand(target?: number) {
  // 不同来源可有同名节点，切换后不能沿用原来的选择。
  expanded.value = target
  query.value = ''
  filter.value = 'all'
  selected.value.clear()
  notice.value = ''
  error.value = ''
}
const busy = ref(false)
const restarting = ref(false)
const open = ref(false)
const error = ref('')
const path = '/admin/proxies/mihomo'
// 服务端只返回各订阅的摘要，不在浏览器中回显含密钥的地址。
let revision = 0
let reading = false
let timer: ReturnType<typeof setInterval> | undefined
async function readHealth() {
  if (busy.value || reading) return
  const ticket = revision
  reading = true
  try {
    const next = (await apiClient.get<Status>(path, { timeout: 8000 })).data
    if (revision !== ticket) return
    // 保留筛选、勾选和输入草稿，只移除后台更新后已经不存在的节点。
    accept(next)
    const available = new Set(nodes.value.map(node => node.name))
    for (const item of selected.value) if (!available.has(item)) selected.value.delete(item)
  } catch { if (isDesktop && revision === ticket) stale.value = true }
  finally { reading = false }
}
function onVisibility() {
  if (!document.hidden) void readHealth()
}
onMounted(() => {
  if (isDesktop) document.addEventListener('visibilitychange', onVisibility)
  void readHealth()
  if (isDesktop) timer = setInterval(() => { if (!document.hidden) void readHealth() }, 10000)
})
onUnmounted(() => {
  revision++
  clearInterval(timer)
  document.removeEventListener('visibilitychange', onVisibility)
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
// 表格和上方订阅共享请求锁、轮询版本和状态快照，避免晚到的轮询覆盖停用结果。
// 表格只传数据库 ID，不带入当前展开的订阅、节点勾选或正在编辑的地址。
function disableProxies(proxyIds: number[]) {
  return sync('disable-proxies', undefined, undefined, proxyIds)
}
defineExpose({ busy, disableProxies })
async function sync(action: string, target?: number, batch?: string[], proxyIds?: number[]) {
  if (busy.value) return
  notice.value = ''
  revision++
  busy.value = true
  restarting.value = action === 'restart'
  error.value = ''
  const value = source.value.trim()
  try {
    const input = action === 'add' || action === 'replace'
      ? { name: name.value, ...(/^https?:/i.test(value) ? { url: value } : { yaml: value }) } : {}
    const body = proxyIds ? { action, proxyIds } : { action, id: target, nodes: batch, ...input }
    const next = (await apiClient.post<Status>(path, body, { timeout: 60000 })).data
    accept(next)
    // 以服务端返回的端口为准。后台订阅更新可能移除节点，被引用的节点也可能无法停用。
    const current = new Set(nodes.value.map(node => node.name))
    selected.value = new Set([...selected.value].filter(node => current.has(node)))
    if (proxyIds) {
      // 即便剩余线路启动失败，数据库也可能已提交。始终刷新列表，交由表格显示实际结果。
      emit('changed')
      return next
    }
    if (next.error) {
      error.value = next.error
    } else {
      if (batch) {
        const enabled = new Set(nodes.value.filter(node => node.port).map(node => node.name))
        const retained = action === 'disable' ? batch.filter(name => enabled.has(name)) : []
        selected.value = new Set(retained)
        notice.value = action === 'enable' ? `已启用 ${batch.length} 个节点` : `已停用 ${batch.length - retained.length} 个节点`
        if (retained.length) notice.value += `，以下节点仍有引用，请先解绑：${retained.join('、')}`
      } else if (action === 'add') {
        expand(next.feeds.at(-1)?.id)
      } else if (action !== 'restart' && target === expanded.value) {
        expand(action === 'delete' ? undefined : target)
      }
      if (action === 'add' || action === 'replace') close()
      emit('changed')
    }
  } catch {
    if (isDesktop) stale.value = true
    if (proxyIds) {
      emit('changed')
      return
    }
    error.value = restarting.value ? '重启请求失败，请检查内核运行状态。' : '同步请求失败，请检查服务运行状态。'
  }
  finally { busy.value = false; restarting.value = false }
}
</script>
