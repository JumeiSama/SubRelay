import { isDesktop, panelToken } from '@/desktop'

export const maxBackupSize = 64 * 1024 * 1024
export const countFields = ['accounts', 'groups', 'subscriptions', 'nodes', 'proxies', 'api_keys'] as const

export type TransferState = {
  pending: boolean
  canRevert: boolean
  counts?: Record<typeof countFields[number], number> | null
}

// 按操作区分参数。取消或切回上一份数据时，旧表单中的密码和文件不应随请求发送。
export type TransferRequest =
  | { action: 'status' | 'cancel' | 'revert' }
  | { action: 'export'; password: string }
  | { action: 'restore'; password: string; file: File }

export class TransferError extends Error {
  constructor(readonly status: number) {
    super('SubRelay transfer failed')
  }
}

export async function transfer(request: TransferRequest, signal: AbortSignal): Promise<TransferState | { backup: Blob }> {
  // 凭据由应用启动时注入。只允许同源请求并禁止跟随跳转，避免将密码或文件转发至其他地址。
  const token = isDesktop && panelToken()
  if (!token) throw new TransferError(401)

  const { action } = request
  const path = '/api/v1/admin/transfer' + (action === 'status' ? '' : '/' + action)
  let body: FormData | undefined
  if (action === 'export' || action === 'restore') {
    // 浏览器生成 multipart 边界。密码不做 trim 或 Unicode 归一化，保留用户输入。
    body = new FormData()
    body.append('password', request.password)
    if (action === 'restore') body.append('file', request.file)
  }
  const response = await fetch(path, {
    method: action === 'status' ? 'GET' : 'POST',
    headers: { Authorization: 'Bearer ' + token },
    mode: 'same-origin', redirect: 'error', cache: 'no-store', credentials: 'omit',
    body, signal
  })
  // 错误按状态码本地化，不记录请求体、服务端原始响应或任何凭据。
  if (!response.ok) throw new TransferError(response.status)
  if (action === 'export') {
    // 阻止错误页面或 JSON 提示被当作可恢复的文件交给用户。
    if (response.status !== 200 || response.headers.get('Content-Type')?.split(';')[0] !== 'application/octet-stream') {
      throw new TransferError(0)
    }
    const backup = await response.blob()
    if (backup.size > maxBackupSize) throw new TransferError(413)
    if (!backup.size) throw new TransferError(0)
    return { backup }
  }
  const result: { code: number; data?: TransferState } = await response.json()
  const data = result.data
  if (result.code !== 0 || typeof data?.pending !== 'boolean' || typeof data.canRevert !== 'boolean') {
    throw new TransferError(0)
  }
  return data
}

export function saveBackup(backup: Blob) {
  const url = URL.createObjectURL(backup)
  const link = document.createElement('a')
  link.href = url
  // 文件名不含账号信息。去掉冒号，确保同一份文件能直接复制到 Windows。
  link.download = 'SubRelay-' + new Date().toISOString().slice(0, 19).replace(/:/g, '-') + 'Z.subrelay'
  document.body.appendChild(link)
  try {
    link.click()
  } finally {
    link.remove()
    // WKWebView 将下载异步转交原生保存面板。同步撤销 URL 可能令尚未读取的文件失效。
    window.setTimeout(() => URL.revokeObjectURL(url), 60_000)
  }
}
