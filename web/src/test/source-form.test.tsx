import { fireEvent, screen, waitFor } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { describe, expect, it, vi } from 'vitest'

// jsdom 无法可靠支持 CodeMirror 的坐标测量；这里用受控 textarea 替身验证
// 编辑器与草稿 ref/父级状态的接线，真实 CodeMirror 交互由 Playwright 覆盖。
vi.mock('../components/CodeEditor', () => ({
  CodeEditor: ({
    value,
    onChange,
    ariaLabel,
    readOnly,
  }: {
    value: string
    onChange?: (value: string) => void
    ariaLabel?: string
    readOnly?: boolean
  }) => (
    <textarea
      aria-label={ariaLabel}
      readOnly={readOnly}
      value={value}
      onChange={(event) => {
        onChange?.(event.target.value)
      }}
    />
  ),
}))

import { SourceDetailPage } from '../pages/SourceDetailPage'
import type { SourceTest } from '../api/types'
import { installApiMock } from './apiMock'
import { renderRoute } from './render'

const source = {
  id: 'vpn1',
  name: 'VPN1',
  kind: 'url',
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
  content: '',
}

const contentSource = {
  ...source,
  id: 'fixed',
  name: '固定源',
  kind: 'content',
  url: undefined,
  content: 'proxies: []\n',
  content_bytes: 12,
  headers: {},
  last_status: 'never',
  last_fetched_at: undefined,
}

const testResult: SourceTest = {
  ok: true,
  kind: 'url',
  refreshed: true,
  nodes: { total: 3, types: { anytls: 3 } },
  domains: ['vpn1-node.example.test'],
  resolver: { servers: ['https://dns.example.com/dns-query'], origin: 'nameserver', warnings: [] },
  hosts: [],
  ignored: ['rules'],
  diagnostics: [],
}

const contentTestResult: SourceTest = {
  ...testResult,
  kind: 'content',
  refreshed: false,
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
    expect(screen.getByLabelText('订阅 URL')).toBeInTheDocument()
    expect(screen.getByRole('button', { name: /刷新缓存/ })).toBeInTheDocument()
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

  it('固定内容源隐藏 URL/请求头/超时/刷新，保存只提交 content', async () => {
    const user = userEvent.setup()
    const { requests } = installApiMock([
      { match: '/api/sources/fixed', body: contentSource },
      { match: '/api/sources/fixed', method: 'PATCH', body: contentSource },
    ])

    renderRoute(<SourceDetailPage />, { path: '/sources/:id', route: '/sources/fixed' })

    expect(await screen.findByRole('heading', { name: '固定源' })).toBeInTheDocument()
    expect(screen.queryByLabelText('订阅 URL')).not.toBeInTheDocument()
    expect(screen.queryByText('请求头')).not.toBeInTheDocument()
    expect(screen.queryByLabelText('拉取超时')).not.toBeInTheDocument()
    expect(screen.queryByRole('button', { name: /刷新缓存/ })).not.toBeInTheDocument()
    expect(screen.getAllByText('无需刷新').length).toBeGreaterThan(0)
    expect(screen.getByRole('textbox', { name: '固定内容' })).toHaveValue('proxies: []\n')

    await user.click(screen.getByRole('button', { name: /保\s*存/ }))

    await waitFor(() => {
      expect(requests.some((request) => request.method === 'PATCH')).toBe(true)
    })
    const patch = requests.find((request) => request.method === 'PATCH')
    expect(JSON.parse(patch?.body ?? '{}')).toMatchObject({
      url: '',
      content: 'proxies: []\n',
    })
  })

  it('URL 源切到固定内容：编辑正文后保存清空 url', async () => {
    const user = userEvent.setup()
    const { requests } = installApiMock([
      { match: '/api/sources/vpn1', body: source },
      { match: '/api/sources/vpn1', method: 'PATCH', body: contentSource },
    ])

    renderRoute(<SourceDetailPage />, { path: '/sources/:id', route: '/sources/vpn1' })
    await screen.findByRole('heading', { name: 'VPN1' })

    await user.click(screen.getByText('固定内容'))
    expect(screen.queryByLabelText('订阅 URL')).not.toBeInTheDocument()
    const editor = screen.getByRole('textbox', { name: '固定内容' })
    fireEvent.change(editor, { target: { value: 'proxies: []\n' } })
    await user.click(screen.getByRole('button', { name: /保\s*存/ }))

    await waitFor(() => {
      expect(requests.some((request) => request.method === 'PATCH')).toBe(true)
    })
    const patch = requests.find((request) => request.method === 'PATCH')
    expect(JSON.parse(patch?.body ?? '{}')).toMatchObject({
      url: '',
      content: 'proxies: []\n',
    })
  })

  it('固定内容源切到订阅链接：填写 URL 后保存清空 content', async () => {
    const user = userEvent.setup()
    const { requests } = installApiMock([
      { match: '/api/sources/fixed', body: contentSource },
      { match: '/api/sources/fixed', method: 'PATCH', body: source },
    ])

    renderRoute(<SourceDetailPage />, { path: '/sources/:id', route: '/sources/fixed' })
    await screen.findByRole('heading', { name: '固定源' })

    await user.click(screen.getByText('订阅链接'))
    expect(screen.getByLabelText('订阅 URL')).toBeInTheDocument()
    expect(screen.getByText('请求头')).toBeInTheDocument()
    expect(screen.queryByRole('textbox', { name: '固定内容' })).not.toBeInTheDocument()
    await user.type(screen.getByLabelText('订阅 URL'), 'https://example.test/sub')
    await user.click(screen.getByRole('button', { name: /保\s*存/ }))

    await waitFor(() => {
      expect(requests.some((request) => request.method === 'PATCH')).toBe(true)
    })
    const patch = requests.find((request) => request.method === 'PATCH')
    expect(JSON.parse(patch?.body ?? '{}')).toMatchObject({
      url: 'https://example.test/sub',
      content: '',
    })
  })

  it('固定内容源测试草稿提交 content 并说明无需刷新', async () => {
    const user = userEvent.setup()
    const { requests } = installApiMock([
      { match: '/api/sources/fixed', body: contentSource },
      { match: '/api/sources/test', method: 'POST', body: contentTestResult },
    ])

    renderRoute(<SourceDetailPage />, { path: '/sources/:id', route: '/sources/fixed' })
    await screen.findByRole('heading', { name: '固定源' })
    await user.click(screen.getByRole('button', { name: /测试当前草稿/ }))

    expect(
      await screen.findByText('固定内容解析成功（无网络请求，无需刷新）'),
    ).toBeInTheDocument()
    expect(screen.getAllByText('无需刷新').length).toBeGreaterThan(0)
    const testRequest = requests.find((request) => request.url === '/api/sources/test')
    const body = JSON.parse(testRequest?.body ?? '{}')
    expect(body).toMatchObject({ content: 'proxies: []\n', url: '' })
  })

  it('300KB 级固定正文可加载并随保存提交', async () => {
    const user = userEvent.setup()
    const bigContent = `${'proxies: []\n'.repeat(28000)}# tail-marker\n`
    const bigSource = {
      ...contentSource,
      content: bigContent,
      content_bytes: bigContent.length,
    }
    const { requests } = installApiMock([
      { match: '/api/sources/fixed', body: bigSource },
      { match: '/api/sources/fixed', method: 'PATCH', body: bigSource },
    ])

    renderRoute(<SourceDetailPage />, { path: '/sources/:id', route: '/sources/fixed' })
    await screen.findByRole('heading', { name: '固定源' })

    const editor = screen.getByRole('textbox', { name: '固定内容' }) as HTMLTextAreaElement
    expect(editor.value.length).toBe(bigContent.length)
    await user.click(screen.getByRole('button', { name: /保\s*存/ }))

    await waitFor(() => {
      expect(requests.some((request) => request.method === 'PATCH')).toBe(true)
    })
    const patch = requests.find((request) => request.method === 'PATCH')
    const body = JSON.parse(patch?.body ?? '{}')
    expect(body.content).toBe(bigContent)
  })
})
