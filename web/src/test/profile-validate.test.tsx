import { screen, waitFor } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { describe, expect, it } from 'vitest'
import { installApiMock } from './apiMock'
import { renderApp, renderRoute } from './render'

import { ProfileEditorPage } from '../pages/ProfileEditorPage'
import { ProfileValidatePage } from '../pages/ProfileValidatePage'

const profile = {
  id: 'router',
  name: 'Router',
  enabled: true,
  source_ids: ['vpn1'],
  routing_id: 'rt',
  base: '',
  output: { mode: 'inline' },
  subscription_url: 'https://sub.example.test/sub/router.yaml',
  current: {
    generation: 'g-current',
    status: 'published',
    stale: false,
    updated_at: '2026-01-02T03:04:05Z',
  },
}

const baseValidation = {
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
  diagnostics: [] as unknown[],
}

/** 构造 preview 响应；两个参数分别覆盖 validation 与顶层字段，便于构造失败路径。 */
function previewBody(
  validationOverrides: Record<string, unknown> = {},
  previewOverrides: Record<string, unknown> = {},
) {
  return {
    ok: true,
    generation: 'g-preview',
    config: 'mixed-port: 7890\n',
    diagnostics: [] as unknown[],
    dns_matrix: [],
    references: [],
    providers: [],
    stale: false,
    ...previewOverrides,
    validation: { ...baseValidation, ...validationOverrides },
  }
}

function renderValidatePage() {
  return renderRoute(<ProfileValidatePage />, {
    path: '/profiles/:id/validate',
    route: '/profiles/router/validate',
  })
}

describe('配置验证页', () => {
  it('展示四步真实校验、汇总与未发布说明', async () => {
    const { requests } = installApiMock([
      { match: '/api/profiles/router', body: profile },
      { match: '/api/profiles/router/preview', method: 'POST', body: previewBody() },
    ])

    renderValidatePage()

    expect(await screen.findByText('验证通过（未发布）')).toBeInTheDocument()
    expect(screen.getByText('生成候选')).toBeInTheDocument()
    expect(screen.getByText('内部语义校验')).toBeInTheDocument()
    expect(screen.getByText('mihomo -t')).toBeInTheDocument()
    expect(screen.getByText('provider 合成校验')).toBeInTheDocument()

    expect(screen.getByText('通过 · 内部耗时 6 ms')).toBeInTheDocument()
    expect(screen.getByText('通过：版本 1.19.34 · 退出码 0 · 118 ms')).toBeInTheDocument()
    expect(screen.getByText('不适用（内联模式不执行 provider 合成校验）')).toBeInTheDocument()

    // 汇总：generation、配置字节数与 mihomo 版本/退出码来自真实响应。
    expect(screen.getAllByText('g-preview').length).toBeGreaterThan(0)
    expect(screen.getByText('17 字节')).toBeInTheDocument()
    expect(screen.getAllByText('1.19.34').length).toBeGreaterThan(0)
    expect(screen.getByText('mihomo 退出码')).toBeInTheDocument()
    expect(screen.getByText(/耗时 42 ms/)).toBeInTheDocument()

    // 页面只调用一次 preview，不提供发布入口，也不调用 refresh。
    const previewCalls = requests.filter((request) => request.url.endsWith('/preview'))
    expect(previewCalls).toHaveLength(1)
    expect(requests.some((request) => request.url.endsWith('/refresh'))).toBe(false)
    expect(screen.queryByRole('button', { name: /刷新发布/ })).not.toBeInTheDocument()
  })

  it('mihomo 失败时展示失败步骤、真实输出与“未发布”说明', async () => {
    const user = userEvent.setup()
    installApiMock([
      { match: '/api/profiles/router', body: profile },
      {
        match: '/api/profiles/router/preview',
        method: 'POST',
        body: previewBody(
          {
            mihomo_ok: false,
            mihomo: {
              version: '1.19.34',
              exit_code: 1,
              timed_out: false,
              output: 'level=error msg="error: invalid rule"',
              duration_ms: 95,
            },
            diagnostics: [
              { severity: 'error', code: 'MIMO_EXIT', scope: 'render', message: 'mihomo -t rejected' },
            ],
          },
          {
            ok: false,
            config: undefined,
            diagnostics: [
              {
                severity: 'error',
                code: 'MIMO_EXIT',
                scope: 'render',
                message: 'mihomo -t rejected the configuration (exit code 1)',
              },
            ],
          },
        ),
      },
    ])

    renderValidatePage()

    expect(await screen.findByText('验证未通过：未发布，当前配置保持不变')).toBeInTheDocument()
    expect(screen.getByText('失败：版本 1.19.34 · 退出码 1 · 95 ms')).toBeInTheDocument()
    expect(screen.getByText(/mihomo -t rejected the configuration/)).toBeInTheDocument()

    // 原始输出折叠在 Collapse 中，展开后才能看到。
    await user.click(screen.getByText('mihomo -t 输出（退出码 1）'))
    expect(await screen.findByText('level=error msg="error: invalid rule"')).toBeInTheDocument()
  })

  it('未运行验证时不伪造步骤结果，只展示生成失败原因', async () => {
    installApiMock([
      { match: '/api/profiles/router', body: profile },
      {
        match: '/api/profiles/router/preview',
        method: 'POST',
        body: {
          ok: false,
          diagnostics: [
            { severity: 'error', code: 'SRC_NONE', scope: 'source', message: 'profile has no enabled sources' },
          ],
          dns_matrix: [],
          references: [],
          providers: [],
          stale: false,
        },
      },
    ])

    renderValidatePage()

    expect(await screen.findByText('未运行配置验证')).toBeInTheDocument()
    expect(screen.getByText('生成阶段失败，未进入配置校验；失败原因见下方诊断。')).toBeInTheDocument()
    // 未运行阶段不显示通过/失败结果。
    expect(screen.queryByText(/^通过：版本/)).not.toBeInTheDocument()
    expect(screen.getAllByText('未运行（生成未进入校验）').length).toBeGreaterThan(0)
    expect(screen.getByText(/profile has no enabled sources/)).toBeInTheDocument()
    expect(screen.queryByText('验证通过（未发布）')).not.toBeInTheDocument()
  })

  it('内部校验失败时标记失败步骤，后续阶段与汇总不伪造 mihomo 结果', async () => {
    installApiMock([
      { match: '/api/profiles/router', body: profile },
      {
        match: '/api/profiles/router/preview',
        method: 'POST',
        body: previewBody(
          {
            internal_ok: false,
            mihomo_ok: false,
            checked_at: '2026-01-02T03:04:05Z',
          },
          {
            ok: false,
            config: undefined,
            diagnostics: [
              { severity: 'error', code: 'CFG_HOSTS', scope: 'render', message: 'hosts alias cycle detected' },
            ],
          },
        ),
      },
    ])

    renderValidatePage()

    expect(await screen.findByText('失败 · 内部耗时 6 ms')).toBeInTheDocument()
    expect(screen.getByText('未运行（内部语义校验未通过）')).toBeInTheDocument()
    expect(screen.getAllByText('未运行').length).toBeGreaterThan(0)
    expect(screen.getByText('验证未通过：未发布，当前配置保持不变')).toBeInTheDocument()
    expect(screen.queryByText(/^失败：版本/)).not.toBeInTheDocument()
  })

  it('provider 模式展示第 4 步 provider 合成校验结果', async () => {
    installApiMock([
      { match: '/api/profiles/router', body: profile },
      {
        match: '/api/profiles/router/preview',
        method: 'POST',
        body: previewBody(
          {
            output_mode: 'providers',
            provider_mihomo: {
              version: '1.19.34',
              exit_code: 0,
              timed_out: false,
              output: 'configuration file test is successful',
              duration_ms: 87,
            },
          },
          {
            providers: [{ source_id: 'vpn1', url: '', bytes: 120, hash: 'abc', valid: true }],
          },
        ),
      },
    ])

    renderValidatePage()

    expect(await screen.findByText('通过：版本 1.19.34 · 退出码 0 · 87 ms')).toBeInTheDocument()
    expect(screen.getByText('provider 退出码')).toBeInTheDocument()
    expect(screen.getByText('providers')).toBeInTheDocument()
    expect(screen.queryByText('不适用（内联模式不执行 provider 合成校验）')).not.toBeInTheDocument()
  })

  it('“重新验证”再次调用 preview', async () => {
    const user = userEvent.setup()
    const { requests } = installApiMock([
      { match: '/api/profiles/router', body: profile },
      { match: '/api/profiles/router/preview', method: 'POST', body: previewBody() },
    ])

    renderValidatePage()
    await screen.findByText('验证通过（未发布）')

    await user.click(screen.getByRole('button', { name: /重新验证/ }))
    await waitFor(() => {
      expect(requests.filter((request) => request.url.endsWith('/preview'))).toHaveLength(2)
    })
  })
})

describe('配置验证入口', () => {
  it('Profile 编辑器的“配置验证”按钮导航到验证页', async () => {
    const user = userEvent.setup()
    installApiMock([
      { match: '/api/profiles/router', body: profile },
      { match: '/api/profiles/router/preview', method: 'POST', body: previewBody() },
      { match: '/api/sources', body: [] },
      { match: '/api/routings', body: [] },
      { match: '/api/rulesets/pending', body: { items: [] } },
    ])

    renderApp(
      [
        { path: '/profiles/:id', element: <ProfileEditorPage /> },
        { path: '/profiles/:id/validate', element: <ProfileValidatePage /> },
      ],
      { route: '/profiles/router' },
    )

    await user.click(await screen.findByRole('button', { name: /配置验证/ }))
    expect(await screen.findByRole('heading', { name: /配置验证/ })).toBeInTheDocument()
  })
})
