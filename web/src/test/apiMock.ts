import { vi } from 'vitest'

export interface ApiMockRoute {
  method?: 'GET' | 'POST' | 'PUT' | 'PATCH' | 'DELETE'
  /** 完整路径（含 /api 前缀）精确匹配，或用正则匹配完整 URL。 */
  match: string | RegExp
  status?: number
  /** 响应体；函数形式在请求时求值，用于模拟会被写操作改变的服务端状态。 */
  body?: unknown | (() => unknown)
  headers?: Record<string, string>
  /** 可选延迟（毫秒），用于断言 loading 态。 */
  delayMs?: number
  /**
   * 可选响应闸门：响应在 Promise 完成后返回，用于精确控制请求保持 pending 的
   * 时机，避免依赖固定延迟去猜慢速环境下的交互耗时。
   */
  gate?: Promise<void>
}

export interface RecordedRequest {
  url: string
  method: string
  headers: Headers
  body: string | null
}

function toRequest(input: RequestInfo | URL, init?: RequestInit): Request {
  const url = input instanceof Request ? input.url : String(input)
  // 管理 API 使用相对路径；Node 的 Request 需要绝对 URL。
  return new Request(new URL(url, 'http://localhost'), init)
}

function matches(route: ApiMockRoute, url: string, method: string): boolean {
  if ((route.method ?? 'GET').toUpperCase() !== method) {
    return false
  }
  if (route.match instanceof RegExp) {
    return route.match.test(url)
  }
  return url === route.match
}

/**
 * 用路由表 mock 管理 API 的 fetch：未命中的请求返回 404 envelope，
 * 让页面按真实错误处理，而不是误判为空态。
 */
export function installApiMock(routes: ApiMockRoute[]) {
  const requests: RecordedRequest[] = []
  const fetchMock = vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
    const request = toRequest(input, init)
    const url = request.url.replace(/^https?:\/\/[^/]+/, '')
    const method = request.method.toUpperCase()
    const body = init?.body && typeof init.body === 'string' ? init.body : null
    requests.push({ url, method, headers: request.headers, body })
    const route = routes.find((candidate) => matches(candidate, url, method))
    if (!route) {
      return new Response(
        JSON.stringify({
          error: { code: 'TEST_NOT_MOCKED', message: `未 mock 的请求：${method} ${url}` },
        }),
        { status: 404, headers: { 'Content-Type': 'application/json' } },
      )
    }
    if (route.delayMs) {
      await new Promise((resolve) => setTimeout(resolve, route.delayMs))
    }
    if (route.gate) {
      await route.gate
    }
    const status = route.status ?? 200
    const resolvedBody = typeof route.body === 'function' ? route.body() : route.body
    const payload = resolvedBody === undefined ? undefined : JSON.stringify(resolvedBody)
    return new Response(payload, {
      status,
      headers: { 'Content-Type': 'application/json', ...route.headers },
    })
  })
  vi.stubGlobal('fetch', fetchMock)
  return { requests, fetchMock }
}
