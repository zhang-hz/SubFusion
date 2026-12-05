import { screen, waitFor } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { describe, expect, it } from 'vitest'
import { SourceDetailPage } from '../pages/SourceDetailPage'
import type { SourceTest } from '../api/types'
import { installApiMock } from './apiMock'
import { renderRoute } from './render'

const source = {
  id: 'vpn1',
  name: 'VPN1',
  url: 'https://vpn1.example.com/sub',
  format: 'auto',
  prefix: '[VPN1] ',
  enabled: true,
  headers: { 'User-Agent': 'clash-verge/v2.6.0' },
  include: '',
  exclude: '',
  pseudo_filter: [],
  disable_pseudo_filter: false,
  hosts: 'merge',
  last_status: 'ok',
  last_error: '',
  last_fetched_at: '2026-01-01T00:00:00Z',
}

const testResult: SourceTest = {
  ok: true,
  nodes: { total: 3, types: { anytls: 3 } },
  domains: ['vpn1-node.example.test'],
  resolver: { servers: ['https://dns.example.com/dns-query'], origin: 'nameserver', warnings: [] },
  hosts: [],
  ignored: ['rules'],
  diagnostics: [],
}

describe('源详情与编辑', () => {
  it('加载源详情并允许保存修改', async () => {
    const user = userEvent.setup()
    const { requests } = installApiMock([
      { match: '/api/sources/vpn1', body: source },
      { match: '/api/sources/vpn1', method: 'PATCH', body: { ...source, name: 'VPN1-renamed' } },
    ])

    renderRoute(<SourceDetailPage />, { path: '/sources/:id', route: '/sources/vpn1' })

    expect(await screen.findByRole('heading', { name: 'VPN1' })).toBeInTheDocument()
    const nameInput = screen.getByLabelText('名称')
    await user.clear(nameInput)
    await user.type(nameInput, 'VPN1-renamed')
    await user.click(screen.getByRole('button', { name: /保\s*存/ }))

    await waitFor(() => {
      expect(requests.some((request) => request.method === 'PATCH')).toBe(true)
    })
    const patch = requests.find((request) => request.method === 'PATCH')
    expect(JSON.parse(patch?.body ?? '{}')).toMatchObject({ name: 'VPN1-renamed' })
    expect(await screen.findByText('源已保存')).toBeInTheDocument()
  })

  it('名称为空时不保存并显示必填校验', async () => {
    const user = userEvent.setup()
    const { requests } = installApiMock([{ match: '/api/sources/vpn1', body: source }])

    renderRoute(<SourceDetailPage />, { path: '/sources/:id', route: '/sources/vpn1' })

    const nameInput = await screen.findByLabelText('名称')
    await user.clear(nameInput)
    await user.click(screen.getByRole('button', { name: /保\s*存/ }))

    expect(await screen.findByText('请输入源名称')).toBeInTheDocument()
    expect(requests.some((request) => request.method === 'PATCH')).toBe(false)
  })

  it('用未保存草稿测试源并展示解析结果', async () => {
    const user = userEvent.setup()
    const { requests } = installApiMock([
      { match: '/api/sources/vpn1', body: source },
      { match: '/api/sources/test', method: 'POST', body: testResult },
    ])

    renderRoute(<SourceDetailPage />, { path: '/sources/:id', route: '/sources/vpn1' })

    await screen.findByRole('heading', { name: 'VPN1' })
    await user.clear(screen.getByLabelText('名称'))
    await user.type(screen.getByLabelText('名称'), 'VPN1-draft')
    await user.click(screen.getByRole('button', { name: /测试当前草稿/ }))

    expect(await screen.findByText('拉取与解析成功')).toBeInTheDocument()
    expect(screen.getByText('节点总数')).toBeInTheDocument()
    const testRequest = requests.find((request) => request.url === '/api/sources/test')
    expect(JSON.parse(testRequest?.body ?? '{}')).toMatchObject({ name: 'VPN1-draft' })
  })

  it('源不存在时展示 404 而不是空白页', async () => {
    installApiMock([
      {
        match: '/api/sources/missing',
        status: 404,
        body: { error: { code: 'NOT_FOUND', message: '源不存在' } },
      },
    ])

    renderRoute(<SourceDetailPage />, { path: '/sources/:id', route: '/sources/missing' })

    expect(await screen.findByText('源不存在')).toBeInTheDocument()
  })
})
