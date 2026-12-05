import { fireEvent, screen, waitFor, within } from '@testing-library/react'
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

import { SourcesPage } from '../pages/SourcesPage'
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
  last_status: 'ok',
  last_fetched_at: '2026-12-05T07:55:00Z',
}

const contentSource = {
  id: 'fixed',
  name: '固定内容源',
  kind: 'content',
  content_bytes: 2048,
  format: 'auto',
  prefix: '[固定内容源] ',
  enabled: true,
  last_status: 'never',
}

describe('源列表', () => {
  it('渲染类型与位置：订阅链接显示 host，固定内容显示类型与正文大小', async () => {
    installApiMock([{ match: '/api/sources', body: [source, contentSource] }])

    renderRoute(<SourcesPage />, { path: '/sources', route: '/sources' })

    expect(await screen.findByRole('button', { name: 'VPN1' })).toBeInTheDocument()
    expect(screen.getByText('vpn1.example.com')).toBeInTheDocument()
    expect(screen.getByText('订阅链接')).toBeInTheDocument()
    expect(screen.getByText('固定内容 · 2.0 KB')).toBeInTheDocument()
    // 固定内容行标注无需刷新，且没有拉取按钮；URL 行保留拉取。
    expect(screen.getByText('无需刷新')).toBeInTheDocument()
    expect(screen.getAllByRole('button', { name: /拉\s*取/ })).toHaveLength(1)
    expect(screen.getAllByText('固定内容无需刷新')).toHaveLength(1)
  })

  it('渲染源表格并提交启用状态 PATCH 到正确的源 ID', async () => {
    const user = userEvent.setup()
    const { requests } = installApiMock([
      { match: '/api/sources', body: [source] },
      { match: '/api/sources/vpn1', method: 'PATCH', body: { ...source, enabled: false } },
    ])

    renderRoute(<SourcesPage />, { path: '/sources', route: '/sources' })

    expect(await screen.findByRole('button', { name: 'VPN1' })).toBeInTheDocument()
    expect(screen.getByText('vpn1.example.com')).toBeInTheDocument()

    await user.click(screen.getByRole('switch'))

    await waitFor(() => {
      expect(
        requests.some(
          (request) => request.method === 'PATCH' && request.url === '/api/sources/vpn1',
        ),
      ).toBe(true)
    })
    const patch = requests.find(
      (request) => request.method === 'PATCH' && request.url === '/api/sources/vpn1',
    )
    expect(JSON.parse(patch?.body ?? '{}')).toMatchObject({ name: 'VPN1', enabled: false })
  })

  it('列表加载失败时展示真实错误', async () => {
    installApiMock([
      {
        match: '/api/sources',
        status: 500,
        body: { error: { code: 'INTERNAL', message: '源列表读取失败' } },
      },
    ])

    renderRoute(<SourcesPage />, { path: '/sources', route: '/sources' })

    expect(await screen.findByText(/源列表读取失败/)).toBeInTheDocument()
  })

  it('新建源使用居中 Modal，空名称不提交', async () => {
    const user = userEvent.setup()
    const { requests } = installApiMock([{ match: '/api/sources', body: [] }])

    renderRoute(<SourcesPage />, { path: '/sources', route: '/sources' })

    await user.click(await screen.findByRole('button', { name: /新建源/ }))
    const dialog = await screen.findByRole('dialog')
    expect(dialog.closest('.ant-modal-centered')).not.toBeNull()

    await user.click(within(dialog).getByRole('button', { name: /创建并编辑/ }))
    expect(await screen.findByText('请输入源名称')).toBeInTheDocument()
    expect(requests.some((request) => request.method === 'POST')).toBe(false)
    expect(within(dialog).getByRole('button', { name: /取\s*消/ })).toBeInTheDocument()
  })

  it('新建固定内容源：切换位置类型隐藏 URL，只提交 content', async () => {
    const user = userEvent.setup()
    const created = {
      ...contentSource,
      id: 'fixed-new',
      name: '新固定源',
      content: 'proxies: []\n',
    }
    const { requests } = installApiMock([
      { match: '/api/sources', body: [] },
      { match: '/api/sources', method: 'POST', status: 201, body: created },
      { match: '/api/sources/fixed-new', body: created },
    ])

    renderRoute(<SourcesPage />, { path: '/sources', route: '/sources' })

    await user.click(await screen.findByRole('button', { name: /新建源/ }))
    const dialog = await screen.findByRole('dialog')
    expect(within(dialog).getByLabelText('订阅 URL')).toBeInTheDocument()

    await user.click(within(dialog).getByText('固定内容'))
    expect(within(dialog).queryByLabelText('订阅 URL')).not.toBeInTheDocument()
    const editor = within(dialog).getByRole('textbox', { name: '固定内容' })
    expect(editor).toBeInTheDocument()

    await user.type(within(dialog).getByLabelText('名称'), '新固定源')
    fireEvent.change(editor, { target: { value: 'proxies: []\n' } })
    await user.click(within(dialog).getByRole('button', { name: /创建并编辑/ }))

    await waitFor(() => {
      expect(requests.some((request) => request.method === 'POST')).toBe(true)
    })
    const post = requests.find((request) => request.method === 'POST')
    const body = JSON.parse(post?.body ?? '{}')
    expect(body).toMatchObject({ name: '新固定源', content: 'proxies: []\n' })
    expect(body.url).toBeUndefined()
  })

  it('新建固定内容源时缺内容不提交', async () => {
    const user = userEvent.setup()
    const { requests } = installApiMock([{ match: '/api/sources', body: [] }])

    renderRoute(<SourcesPage />, { path: '/sources', route: '/sources' })

    await user.click(await screen.findByRole('button', { name: /新建源/ }))
    const dialog = await screen.findByRole('dialog')
    await user.click(within(dialog).getByText('固定内容'))
    await user.type(within(dialog).getByLabelText('名称'), '空内容源')
    await user.click(within(dialog).getByRole('button', { name: /创建并编辑/ }))

    expect(await screen.findByText('请粘贴固定内容')).toBeInTheDocument()
    expect(requests.some((request) => request.method === 'POST')).toBe(false)
  })

  it('新建订阅链接源提交 url 且不提交 content', async () => {
    const user = userEvent.setup()
    const created = { ...source, id: 'url-new', name: '新订阅源' }
    const { requests } = installApiMock([
      { match: '/api/sources', body: [] },
      { match: '/api/sources', method: 'POST', status: 201, body: created },
      { match: '/api/sources/url-new', body: created },
    ])

    renderRoute(<SourcesPage />, { path: '/sources', route: '/sources' })

    await user.click(await screen.findByRole('button', { name: /新建源/ }))
    const dialog = await screen.findByRole('dialog')
    await user.type(within(dialog).getByLabelText('名称'), '新订阅源')
    await user.type(within(dialog).getByLabelText('订阅 URL'), 'https://example.test/sub')
    await user.click(within(dialog).getByRole('button', { name: /创建并编辑/ }))

    await waitFor(() => {
      expect(requests.some((request) => request.method === 'POST')).toBe(true)
    })
    const post = requests.find((request) => request.method === 'POST')
    const body = JSON.parse(post?.body ?? '{}')
    expect(body).toMatchObject({ name: '新订阅源', url: 'https://example.test/sub' })
    expect(body.content).toBeUndefined()
  })
})
