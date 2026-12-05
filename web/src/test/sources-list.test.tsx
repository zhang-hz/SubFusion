import { screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { describe, expect, it } from 'vitest'
import { SourcesPage } from '../pages/SourcesPage'
import { installApiMock } from './apiMock'
import { renderRoute } from './render'

const source = {
  id: 'vpn1',
  name: 'VPN1',
  url: 'https://vpn1.example.com/sub',
  format: 'auto',
  prefix: '[VPN1] ',
  enabled: true,
  last_status: 'ok',
  last_fetched_at: '2026-12-05T07:55:00Z',
}

describe('源列表', () => {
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
})
