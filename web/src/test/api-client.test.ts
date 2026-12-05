import { afterEach, describe, expect, it, vi } from 'vitest'
import { ApiError, apiRequest, setCsrfToken, setUnauthorizedHandler } from '../api/client'

function jsonResponse(body: unknown, status = 200): Response {
  return new Response(JSON.stringify(body), {
    status,
    headers: { 'Content-Type': 'application/json' },
  })
}

afterEach(() => {
  setCsrfToken(null)
  setUnauthorizedHandler(null)
})

describe('管理 API fetch 封装', () => {
  it('变更请求携带 CSRF 头并返回 JSON', async () => {
    const fetchMock = vi.fn<(input: string, init: RequestInit) => Promise<Response>>(
      async () => jsonResponse({ id: 'vpn1', name: 'VPN1', enabled: true }, 201),
    )
    vi.stubGlobal('fetch', fetchMock)
    setCsrfToken('csrf-token')

    const created = await apiRequest<{ id: string }>('/sources', {
      method: 'POST',
      json: { name: 'VPN1' },
    })

    expect(created.id).toBe('vpn1')
    const [, init] = fetchMock.mock.calls[0] as [string, RequestInit]
    const headers = new Headers(init.headers)
    expect(headers.get('X-CSRF-Token')).toBe('csrf-token')
    expect(headers.get('Content-Type')).toBe('application/json')
    expect(init.body).toBe(JSON.stringify({ name: 'VPN1' }))
  })

  it('解析错误 envelope 的 code/message/details', async () => {
    vi.stubGlobal(
      'fetch',
      vi.fn(async () =>
        jsonResponse(
          {
            error: {
              code: 'SRC_PARSE',
              message: '源解析失败',
              details: [{ severity: 'error', code: 'SRC_YAML', message: 'duplicate mapping key' }],
            },
          },
          422,
        ),
      ),
    )

    await expect(apiRequest('/sources', { method: 'POST', json: {} })).rejects.toMatchObject({
      status: 422,
      code: 'SRC_PARSE',
      message: '源解析失败',
    })
    try {
      await apiRequest('/sources', { method: 'POST', json: {} })
    } catch (error) {
      expect(error).toBeInstanceOf(ApiError)
      expect((error as ApiError).details).toHaveLength(1)
    }
  })

  it('401 清空 CSRF 并触发会话失效回调', async () => {
    const unauthorized = vi.fn()
    setUnauthorizedHandler(unauthorized)
    setCsrfToken('old-token')
    vi.stubGlobal(
      'fetch',
      vi.fn(async () =>
        jsonResponse({ error: { code: 'AUTH_REQUIRED', message: '未登录' } }, 401),
      ),
    )

    await expect(apiRequest('/profiles')).rejects.toBeInstanceOf(ApiError)
    expect(unauthorized).toHaveBeenCalledTimes(1)
  })

  it('204 返回 undefined，网络失败转换为 NETWORK 错误', async () => {
    vi.stubGlobal('fetch', vi.fn(async () => new Response(null, { status: 204 })))
    await expect(apiRequest('/auth/logout', { method: 'POST' })).resolves.toBeUndefined()

    vi.stubGlobal(
      'fetch',
      vi.fn(async () => {
        throw new TypeError('Failed to fetch')
      }),
    )
    await expect(apiRequest('/sources')).rejects.toMatchObject({ status: 0, code: 'NETWORK' })
  })
})
