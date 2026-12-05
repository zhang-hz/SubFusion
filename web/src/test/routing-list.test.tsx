import { screen, waitFor, within } from '@testing-library/react'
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

const createdRouting = {
  id: 'rt-new',
  name: '新路由',
  counts: { groups: 1, rulesets: 0, rules: 1 },
  created_at: '2026-01-01T00:00:00Z',
  updated_at: '2026-01-01T00:00:00Z',
  model: 'version: 1\ngroups:\n  - name: Proxy\n    type: select\n    members:\n      - all: true\nrules:\n  - "MATCH,Proxy"\n',
}

function installListMocks() {
  return installApiMock([
    { match: '/api/auth/me', body: session },
    { match: '/api/profiles', body: [] },
    { match: '/api/routings', body: [] },
    { match: '/api/routings', method: 'POST', status: 201, body: createdRouting },
    { match: '/api/routings/rt-new', body: createdRouting },
  ])
}

describe('路由列表新建路由', () => {
  it('提交最小 native routing 模板后创建成功并进入编辑器', async () => {
    const user = userEvent.setup()
    const { requests } = installListMocks()
    const { router } = renderApp(appRoutes, { route: '/routing' })

    await screen.findByRole('heading', { name: '路由' })
    await user.click(screen.getByRole('button', { name: /新建路由/ }))

    const dialog = await screen.findByRole('dialog')
    expect(dialog.closest('.ant-modal-centered')).not.toBeNull()

    await user.type(within(dialog).getByLabelText('路由名称'), '新路由')
    await user.click(within(dialog).getByRole('button', { name: /创\s*建/ }))

    await waitFor(() => {
      expect(router.state.location.pathname).toBe('/routing/rt-new')
    })
    expect(await screen.findByRole('heading', { name: '新路由' })).toBeInTheDocument()

    const post = requests.find(
      (request) => request.method === 'POST' && request.url === '/api/routings',
    )
    expect(post).toBeDefined()
    const body = JSON.parse(post?.body ?? '{}') as { name?: string; model?: string }
    expect(body.name).toBe('新路由')
    expect(body.model).toContain('version: 1')
    expect(body.model).toContain('type: select')
    expect(body.model).toContain('members:')
    expect(body.model).toContain('MATCH,Proxy')
  })

  it('创建失败时保留弹窗并展示服务端错误，不伪造成功', async () => {
    const user = userEvent.setup()
    installApiMock([
      { match: '/api/auth/me', body: session },
      { match: '/api/profiles', body: [] },
      { match: '/api/routings', body: [] },
      {
        match: '/api/routings',
        method: 'POST',
        status: 422,
        body: {
          error: { code: 'ROUTING_INVALID', message: 'routing model is invalid' },
        },
      },
    ])
    const { router } = renderApp(appRoutes, { route: '/routing' })

    await screen.findByRole('heading', { name: '路由' })
    await user.click(screen.getByRole('button', { name: /新建路由/ }))
    const dialog = await screen.findByRole('dialog')
    await user.type(within(dialog).getByLabelText('路由名称'), '坏路由')
    await user.click(within(dialog).getByRole('button', { name: /创\s*建/ }))

    expect(await screen.findByText(/routing model is invalid/)).toBeInTheDocument()
    expect(screen.getByRole('dialog')).toBeInTheDocument()
    expect(router.state.location.pathname).toBe('/routing')
  })
})
