import { screen, waitFor } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { describe, expect, it } from 'vitest'
import { appRoutes } from '../router'
import { installApiMock } from './apiMock'
import { renderApp } from './render'

const session = {
  authenticated: true,
  csrf_token: 'csrf-test',
  expires_at: '2099-01-01T00:00:00Z',
}

function unauthenticatedMock() {
  return installApiMock([
    {
      match: '/api/auth/me',
      status: 401,
      body: { error: { code: 'AUTH_REQUIRED', message: '未登录' } },
    },
  ])
}

describe('登录页', () => {
  it('未登录访问受保护页面时跳转登录页', async () => {
    unauthenticatedMock()
    const { router } = renderApp(appRoutes, { route: '/sources' })

    await waitFor(() => {
      expect(router.state.location.pathname).toBe('/login')
    })
    expect(await screen.findByRole('heading', { name: '管理员登录' })).toBeInTheDocument()
  })

  it('空密码提交时显示必填校验，不发起登录请求', async () => {
    const user = userEvent.setup()
    const { requests } = unauthenticatedMock()
    renderApp(appRoutes, { route: '/login' })

    await screen.findByRole('heading', { name: '管理员登录' })
    await user.click(screen.getByRole('button', { name: /登\s*录/ }))

    expect(await screen.findByText('请输入管理员密码')).toBeInTheDocument()
    expect(requests.some((request) => request.url === '/api/auth/login')).toBe(false)
  })

  it('密码错误时展示服务端真实错误', async () => {
    const user = userEvent.setup()
    installLoginFailureMock()
    renderApp(appRoutes, { route: '/login' })

    await screen.findByRole('heading', { name: '管理员登录' })
    await user.type(screen.getByPlaceholderText('管理员密码'), 'wrong-password')
    await user.click(screen.getByRole('button', { name: /登\s*录/ }))

    expect(await screen.findByText(/密码错误/)).toBeInTheDocument()
  })

  it('登录成功后回到目标页面', async () => {
    const user = userEvent.setup()
    installApiMock([
      {
        match: '/api/auth/me',
        status: 401,
        body: { error: { code: 'AUTH_REQUIRED', message: '未登录' } },
      },
      { match: '/api/auth/login', method: 'POST', body: session },
      { match: '/api/profiles', body: [] },
      { match: '/api/sources', body: [] },
      { match: '/api/rulesets/pending', body: { items: [] } },
    ])
    const { router } = renderApp(appRoutes, { route: '/login' })

    await screen.findByRole('heading', { name: '管理员登录' })
    await user.type(screen.getByPlaceholderText('管理员密码'), 'correct-password')
    await user.click(screen.getByRole('button', { name: /登\s*录/ }))

    await waitFor(() => {
      expect(router.state.location.pathname).toBe('/')
    })
    expect(await screen.findByRole('heading', { name: '概览' })).toBeInTheDocument()
  })
})

function installLoginFailureMock() {
  installApiMock([
    {
      match: '/api/auth/me',
      status: 401,
      body: { error: { code: 'AUTH_REQUIRED', message: '未登录' } },
    },
    {
      match: '/api/auth/login',
      method: 'POST',
      status: 401,
      body: { error: { code: 'AUTH_INVALID', message: '密码错误' } },
    },
  ])
}
