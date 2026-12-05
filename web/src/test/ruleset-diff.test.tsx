import { screen, waitFor } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { describe, expect, it, vi } from 'vitest'
import { installApiMock } from './apiMock'
import { renderRoute } from './render'

vi.mock('../components/CodeDiff', () => ({
  CodeDiff: ({ diff }: { diff: string }) => <div data-testid="ruleset-diff">{diff}</div>,
}))

import { RoutingEditorPage } from '../pages/RoutingEditorPage'

const routing = {
  id: 'acl4ssr',
  name: 'ACL4SSR DIY',
  model: 'version: 1\ngroups: []\n',
  counts: { groups: 2, rulesets: 1, rules: 3 },
}

const unifiedDiff = ['--- approved', '+++ pending', '@@ -1,2 +1,2 @@', ' keep', '-old-rule', '+new-rule'].join(
  '\n',
)

describe('路由编辑器规则集 pending', () => {
  it('展示待确认数量，打开 MergeView diff 并批准', async () => {
    const user = userEvent.setup()
    const { requests } = installApiMock([
      { match: '/api/routings/acl4ssr', body: routing },
      { match: '/api/profiles', body: [] },
      {
        match: '/api/rulesets/pending',
        body: {
          items: [
            {
              ruleset_id: 'sha256:abc',
              url: 'https://example.com/rules.list',
              approved_hash: 'hash-a',
              pending_hash: 'hash-b',
              approved_bytes: 100,
              pending_bytes: 120,
              fetched_at: '2026-01-01T00:00:00Z',
            },
          ],
        },
      },
      {
        match: '/api/rulesets/sha256%3Aabc/diff',
        body: { ruleset_id: 'sha256:abc', url: 'https://example.com/rules.list', unified_diff: unifiedDiff },
      },
      { match: '/api/rulesets/sha256%3Aabc/approve', method: 'POST', body: {} },
    ])

    renderRoute(<RoutingEditorPage />, { path: '/routing/:id', route: '/routing/acl4ssr' })

    await screen.findByRole('heading', { name: 'ACL4SSR DIY' })
    await user.click(screen.getByRole('tab', { name: '规则集' }))

    expect(await screen.findByText('有 1 个规则集等待确认')).toBeInTheDocument()
    await user.click(screen.getByRole('button', { name: /查看差异/ }))

    const dialog = await screen.findByRole('dialog')
    expect(dialog.closest('.ant-modal-centered')).not.toBeNull()
    const diffView = await screen.findByTestId('ruleset-diff')
    expect(diffView).toHaveTextContent('new-rule')

    await user.click(screen.getByRole('button', { name: /批\s*准/ }))

    await waitFor(() => {
      expect(
        requests.some(
          (request) =>
            request.method === 'POST' &&
            request.url === '/api/rulesets/sha256%3Aabc/approve',
        ),
      ).toBe(true)
    })
    expect(await screen.findByText('规则集已批准')).toBeInTheDocument()
  })

  it('规则集加载失败时展示真实错误', async () => {
    const user = userEvent.setup()
    installApiMock([
      { match: '/api/routings/acl4ssr', body: routing },
      { match: '/api/profiles', body: [] },
      {
        match: '/api/rulesets/pending',
        status: 500,
        body: { error: { code: 'INTERNAL', message: '规则集状态读取失败' } },
      },
    ])

    renderRoute(<RoutingEditorPage />, { path: '/routing/:id', route: '/routing/acl4ssr' })

    await screen.findByRole('heading', { name: 'ACL4SSR DIY' })
    await user.click(screen.getByRole('tab', { name: '规则集' }))

    expect(await screen.findByText(/规则集状态读取失败/)).toBeInTheDocument()
  })
})
