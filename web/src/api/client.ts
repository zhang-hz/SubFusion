import type { Diagnostic } from './types'

export type ApiMethod = 'GET' | 'POST' | 'PUT' | 'PATCH' | 'DELETE'

export interface ApiRequestOptions {
  method?: ApiMethod
  /** JSON 请求体；与 formData 互斥。 */
  json?: unknown
  /** multipart 请求体；仅用于 INI 导入的文件/zip 上传。 */
  formData?: FormData
  signal?: AbortSignal
}

interface ErrorPayload {
  error?: {
    code?: string
    message?: string
    details?: Diagnostic[]
  }
}

/** 管理 API 返回的非 2xx 响应；保留 code/message/details 供页面展示诊断。 */
export class ApiError extends Error {
  readonly status: number
  readonly code: string
  readonly details: Diagnostic[]

  constructor(status: number, code: string, message: string, details: Diagnostic[] = []) {
    super(message)
    this.name = 'ApiError'
    this.status = status
    this.code = code
    this.details = details
  }
}

let csrfToken: string | null = null
let unauthorizedHandler: (() => void) | null = null

/** 登录或会话查询成功后注入 CSRF token；401 时清空。 */
export function setCsrfToken(token: string | null): void {
  csrfToken = token
}

/** 会话失效时的统一回调：由根组件重置会话查询，RequireAuth 负责跳登录。 */
export function setUnauthorizedHandler(handler: (() => void) | null): void {
  unauthorizedHandler = handler
}

async function parseError(response: Response): Promise<ApiError> {
  const fallbackMessage = `请求失败（HTTP ${response.status}）`
  const contentType = response.headers.get('content-type') ?? ''
  if (!contentType.includes('application/json')) {
    const text = await response.text().catch(() => '')
    const message = text ? `${fallbackMessage}: ${text.slice(0, 200)}` : fallbackMessage
    return new ApiError(response.status, `HTTP_${response.status}`, message)
  }
  let payload: ErrorPayload
  try {
    payload = (await response.json()) as ErrorPayload
  } catch {
    return new ApiError(response.status, 'BAD_ERROR_ENVELOPE', '服务返回了无法解析的错误响应')
  }
  const code = payload?.error?.code ?? `HTTP_${response.status}`
  const message = payload?.error?.message ?? fallbackMessage
  const details = payload?.error?.details ?? []
  return new ApiError(response.status, code, message, details)
}

/**
 * 管理 API 请求封装：相对 `/api` 前缀、会话 cookie、CSRF 头与错误 envelope 解析。
 * 网络失败与非 2xx 都抛 ApiError，页面据此展示真实错误，不伪造成功。
 */
export async function apiRequest<T>(path: string, options: ApiRequestOptions = {}): Promise<T> {
  const method = options.method ?? 'GET'
  const headers = new Headers({ Accept: 'application/json' })
  let body: BodyInit | undefined

  if (options.json !== undefined) {
    headers.set('Content-Type', 'application/json')
    body = JSON.stringify(options.json)
  }
  if (options.formData !== undefined) {
    // 让浏览器生成 multipart boundary，不能手动设置 Content-Type。
    body = options.formData
  }
  if (method !== 'GET' && csrfToken) {
    headers.set('X-CSRF-Token', csrfToken)
  }

  let response: Response
  try {
    response = await fetch(`/api${path}`, {
      method,
      headers,
      body,
      credentials: 'same-origin',
      signal: options.signal,
    })
  } catch (error) {
    if (error instanceof DOMException && error.name === 'AbortError') {
      throw error
    }
    throw new ApiError(0, 'NETWORK', '无法连接 SubFusion 服务，请确认服务已启动')
  }

  if (response.status === 204) {
    return undefined as T
  }
  if (!response.ok) {
    if (response.status === 401) {
      csrfToken = null
      unauthorizedHandler?.()
    }
    throw await parseError(response)
  }

  const contentType = response.headers.get('content-type') ?? ''
  if (!contentType.includes('application/json')) {
    const text = await response.text()
    return text as T
  }
  try {
    return (await response.json()) as T
  } catch {
    throw new ApiError(response.status, 'BAD_JSON', '服务返回了无法解析的 JSON')
  }
}
