import { screen } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { describe, expect, it, vi } from 'vitest'
import { installApiMock } from './apiMock'
import { renderRoute } from './render'

vi.mock('../hooks/useIsMobile', () => ({
  useIsMobile: () => true,
}))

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
})
