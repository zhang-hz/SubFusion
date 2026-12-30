import { screen, waitFor } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { describe, expect, it, vi } from 'vitest'
import { appRoutes } from '../router'
import { installApiMock } from './apiMock'
import { renderApp, renderRoute } from './render'

vi.mock('../hooks/useIsMobile', () => ({
  useIsMobile: () => true,
}))

import { ProfilePreviewPage } from '../pages/ProfilePreviewPage'
import { ProfileValidatePage } from '../pages/ProfileValidatePage'
import { ProfileEditorPage } from '../pages/ProfileEditorPage'
import { RoutingImportPage } from '../pages/RoutingImportPage'
import { SourceDetailPage } from '../pages/SourceDetailPage'

describe('窄屏隐藏复杂编辑器', () => {
  it('源详情在窄屏用提示替代源码编辑器', async () => {
    const user = userEvent.setup()
    installApiMock([
      {
        match: '/api/sources/vpn1',
        body: {
          id: 'vpn1',
          name: 'VPN1',
          format: 'yaml',
          content: 'proxies: []',
          enabled: true,
          last_status: 'ok',
        },
      },
    ])

    renderRoute(<SourceDetailPage />, { path: '/sources/:id', route: '/sources/vpn1' })
    await screen.findByRole('heading', { name: 'VPN1' })

    await user.click(screen.getByRole('tab', { name: '原始内容' }))

    expect(await screen.findByText('窄屏不展示源码编辑器')).toBeInTheDocument()
    expect(document.querySelector('.cm-editor')).toBeNull()
  })

  it('INI 导入向导在窄屏展示桌面端提示', async () => {
    installApiMock([])
    renderRoute(<RoutingImportPage />, { path: '/routing/import', route: '/routing/import' })

    expect(await screen.findByText('窄屏不展示 INI 导入向导')).toBeInTheDocument()
    expect(screen.queryByText('导入输入')).not.toBeInTheDocument()
  })

  it('Profile 编辑器在窄屏隐藏 Base 结构化编辑器且不请求 Base API', async () => {
    const { requests } = installApiMock([
      {
        match: '/api/profiles/router',
        body: {
          id: 'router',
          name: 'Router',
          enabled: true,
          source_ids: ['vpn1'],
          routing_id: 'rt',
          base: 'mixed-port: 7891\n',
          output: { mode: 'inline' },
        },
      },
      { match: '/api/sources', body: [] },
    ])

    renderRoute(<ProfileEditorPage />, { path: '/profiles/:id', route: '/profiles/router' })

    expect(await screen.findByText('窄屏隐藏 Base 编辑器与常驻预览')).toBeInTheDocument()
    expect(screen.queryByRole('tab', { name: 'Base' })).not.toBeInTheDocument()
    expect(requests.some((request) => request.url.endsWith('/base'))).toBe(false)
  })

  it('顶层 DNS/GeoIP 页面在窄屏隐藏编辑器、保留导航入口，隐藏提示可关闭', async () => {
    const user = userEvent.setup()
    const { requests } = installApiMock([
      {
        match: '/api/auth/me',
        body: {
          authenticated: true,
          csrf_token: 'csrf-test',
          expires_at: '2099-01-01T00:00:00Z',
        },
      },
      {
        match: '/api/profiles',
        body: [
          {
            id: 'router',
            name: 'Router',
            enabled: true,
            source_count: 1,
            routing_id: 'rt',
          },
        ],
      },
    ])
    renderApp(appRoutes, { route: '/dns' })

    expect(await screen.findByText('当前 Profile：Router')).toBeInTheDocument()
    const hiddenAlert = screen.getByText('窄屏隐藏 DNS 编辑器').closest<HTMLElement>('.ant-alert')
    if (!hiddenAlert) {
      throw new Error('未找到窄屏隐藏编辑器提示')
    }
    expect(screen.queryByText('这些配置归属于当前 Profile')).not.toBeInTheDocument()
    expect(screen.queryByText(/归属 Profile：Router。/)).not.toBeInTheDocument()
    // 窄屏提示不再是永久提示：关闭后本页内不再显示。
    const closeButton = hiddenAlert.querySelector<HTMLElement>('.ant-alert-close-icon')
    if (!closeButton) {
      throw new Error('窄屏提示缺少关闭按钮')
    }
    await user.click(closeButton)
    await waitFor(() => {
      expect(hiddenAlert).toHaveAttribute('data-show', 'false')
    })
    expect(screen.getByRole('menuitem', { name: /DNS 配置/ })).toBeInTheDocument()
    expect(screen.queryByRole('tab', { name: 'DNS 源' })).not.toBeInTheDocument()
    expect(screen.queryByRole('tab', { name: 'DNS 分组' })).not.toBeInTheDocument()
    expect(screen.getByRole('button', { name: /返回 Profile 编辑/ })).toBeInTheDocument()
    expect(screen.getByRole('button', { name: /打开预览/ })).toBeInTheDocument()
    expect(requests.some((request) => request.url.endsWith('/base'))).toBe(false)
    expect(requests.some((request) => request.url.endsWith('/dns'))).toBe(false)
    expect(requests.some((request) => request.url === '/api/profiles/router')).toBe(false)

    await user.click(screen.getByRole('menuitem', { name: /GeoIP 配置/ }))
    expect(await screen.findByRole('heading', { name: 'GeoIP 配置' })).toBeInTheDocument()
    expect(await screen.findByText('窄屏隐藏 GeoIP 编辑器')).toBeInTheDocument()
    expect(screen.queryByRole('tab', { name: 'GeoIP' })).not.toBeInTheDocument()
    expect(requests.some((request) => request.url.endsWith('/base'))).toBe(false)
  })

  it('配置验证页在窄屏保留结果摘要与步骤、隐藏 mihomo 原始输出', async () => {
    installApiMock([
      {
        match: '/api/profiles/router',
        body: { id: 'router', name: 'Router', source_ids: ['vpn1'], routing_id: 'rt' },
      },
      {
        match: '/api/profiles/router/preview',
        method: 'POST',
        body: {
          ok: true,
          generation: 'g-mobile',
          config: 'mixed-port: 7890\n',
          diagnostics: [],
          dns_matrix: [],
          references: [],
          providers: [],
          stale: false,
          validation: {
            output_mode: 'inline',
            internal_ok: true,
            mihomo_ok: true,
            mihomo: {
              version: '1.19.34',
              exit_code: 0,
              timed_out: false,
              output: 'configuration file test is successful',
              duration_ms: 118,
            },
            checked_at: '2026-01-02T03:04:05Z',
            generation_ms: 42,
            internal_ms: 6,
            diagnostics: [],
          },
        },
      },
    ])

    renderRoute(<ProfileValidatePage />, {
      path: '/profiles/:id/validate',
      route: '/profiles/router/validate',
    })

    expect(await screen.findByText('验证通过（未发布）')).toBeInTheDocument()
    expect(screen.getByText('内部语义校验')).toBeInTheDocument()
    expect(screen.getByText('窄屏隐藏 mihomo 原始输出')).toBeInTheDocument()
    expect(screen.queryByText('原始输出')).not.toBeInTheDocument()
    expect(screen.queryByText(/mihomo -t 输出（退出码/)).not.toBeInTheDocument()
  })

  it('合并预览页的“配置验证”按钮在窄屏导航到验证页', async () => {
    const user = userEvent.setup()
    installApiMock([
      {
        match: '/api/profiles/router',
        body: { id: 'router', name: 'Router', source_ids: ['vpn1'], routing_id: 'rt' },
      },
      {
        match: '/api/profiles/router/preview',
        method: 'POST',
        body: {
          ok: true,
          generation: 'g-mobile',
          config: 'mixed-port: 7890\n',
          diagnostics: [],
          dns_matrix: [],
          references: [],
          providers: [],
          stale: false,
          validation: {
            output_mode: 'inline',
            internal_ok: true,
            mihomo_ok: true,
            mihomo: {
              version: '1.19.34',
              exit_code: 0,
              timed_out: false,
              output: 'configuration file test is successful',
              duration_ms: 118,
            },
            checked_at: '2026-01-02T03:04:05Z',
            generation_ms: 42,
            internal_ms: 6,
            diagnostics: [],
          },
        },
      },
    ])

    renderApp(
      [
        { path: '/profiles/:id/preview', element: <ProfilePreviewPage /> },
        { path: '/profiles/:id/validate', element: <ProfileValidatePage /> },
      ],
      { route: '/profiles/router/preview' },
    )

    await user.click(await screen.findByRole('button', { name: /配置验证/ }))
    expect(await screen.findByRole('heading', { name: /配置验证/ })).toBeInTheDocument()
  })
})
