import { useState } from 'react'
import { useNavigate, useParams } from 'react-router'
import {
  Alert,
  App as AntdApp,
  Badge,
  Button,
  Card,
  Descriptions,
  Empty,
  Flex,
  Form,
  InputNumber,
  QRCode,
  Result,
  Select,
  Space,
  Splitter,
  Switch,
  Table,
  Tabs,
  Tag,
  Tooltip,
  Typography,
  type TableProps,
} from 'antd'
import {
  ArrowDownOutlined,
  ArrowUpOutlined,
  DeleteOutlined,
  EyeOutlined,
  ReloadOutlined,
  SafetyCertificateOutlined,
  SaveOutlined,
} from '@ant-design/icons'
import { usePendingRulesets } from '../api/rulesets'
import { useProfile, usePreviewProfile, useUpdateProfile } from '../api/profiles'
import { useRoutings } from '../api/routings'
import { useSources } from '../api/sources'
import type { PreviewResult, Profile, ProfileInput, SourceSummary } from '../api/types'
import { CodeEditor } from '../components/CodeEditor'
import { DiagnosticsTable, LoadingBlock } from '../components/DiagnosticsTable'
import { ErrorAlert } from '../components/ErrorAlert'
import { useIsMobile } from '../hooks/useIsMobile'
import { useUnsavedGuard } from '../hooks/useUnsavedGuard'
import { copyToClipboard } from '../utils/clipboard'
import { formatDateTime } from '../utils/format'
import {
  outputModeLabel,
  profileStatusMeta,
  sourceFetchStateMeta,
  sourceKindMeta,
} from '../utils/status'

interface ProfileDraft {
  name: string
  enabled: boolean
  sourceIds: string[]
  routingId: string | null
  outputMode: 'inline' | 'providers'
  providerInterval?: number
  providerHealthCheck: boolean
  base: string
}

function toDraft(profile: Profile): ProfileDraft {
  const output = profile.output as
    | { mode?: string; provider?: { interval?: number; health_check?: boolean } }
    | undefined
  return {
    name: profile.name ?? '',
    enabled: profile.enabled ?? true,
    sourceIds: profile.source_ids ?? [],
    routingId: profile.routing_id ?? null,
    outputMode: output?.mode === 'providers' ? 'providers' : 'inline',
    providerInterval: output?.provider?.interval,
    providerHealthCheck: output?.provider?.health_check ?? false,
    base: profile.base ?? '',
  }
}

function toProfileInput(draft: ProfileDraft): ProfileInput {
  const input: ProfileInput = {
    name: draft.name,
    source_ids: draft.sourceIds,
    routing_id: draft.routingId ?? '',
    base: draft.base,
    enabled: draft.enabled,
    output: { mode: draft.outputMode },
  }
  if (draft.outputMode === 'providers') {
    input.output = {
      mode: 'providers',
      provider: {
        interval: draft.providerInterval,
        health_check: draft.providerHealthCheck,
      },
    }
  }
  return input
}

interface DraftTabProps {
  draft: ProfileDraft
  updateDraft: (patch: Partial<ProfileDraft>) => void
}

function SourcesTab({ draft, updateDraft }: DraftTabProps) {
  const sources = useSources()
  const sourceMap = new Map((sources.data ?? []).map((source) => [source.id ?? '', source]))

  const orderedSelected: SourceSummary[] = draft.sourceIds.map(
    (id) => sourceMap.get(id) ?? { id, name: `${id}（源不存在）` },
  )

  const move = (sourceId: string, direction: -1 | 1) => {
    const index = draft.sourceIds.indexOf(sourceId)
    const target = index + direction
    if (index < 0 || target < 0 || target >= draft.sourceIds.length) {
      return
    }
    const next = [...draft.sourceIds]
    const [item] = next.splice(index, 1)
    if (item === undefined) {
      return
    }
    next.splice(target, 0, item)
    updateDraft({ sourceIds: next })
  }

  const columns: TableProps<SourceSummary>['columns'] = [
    { title: '顺序', key: 'order', width: 70, render: (_value, _record, index) => index + 1 },
    {
      title: '名称',
      dataIndex: 'name',
      render: (value: string | undefined, record) => value ?? record.id ?? '—',
    },
    {
      title: '拉取状态',
      dataIndex: 'last_status',
      render: (_value, record) => {
        const kind = sourceKindMeta(record.kind, record.url).kind
        const meta = sourceFetchStateMeta(kind, record.last_status)
        return <Badge status={meta.status} text={meta.text} />
      },
    },
    {
      title: '操作',
      key: 'actions',
      render: (_value, record) => (
        <Space size="small">
          <Button
            size="small"
            icon={<ArrowUpOutlined />}
            aria-label="上移"
            onClick={() => move(record.id ?? '', -1)}
          />
          <Button
            size="small"
            icon={<ArrowDownOutlined />}
            aria-label="下移"
            onClick={() => move(record.id ?? '', 1)}
          />
          <Button
            size="small"
            danger
            icon={<DeleteOutlined />}
            aria-label="移除源"
            onClick={() =>
              updateDraft({ sourceIds: draft.sourceIds.filter((id) => id !== record.id) })
            }
          />
        </Space>
      ),
    },
  ]

  const allColumns: TableProps<SourceSummary>['columns'] = [
    {
      title: '名称',
      dataIndex: 'name',
      render: (value: string | undefined, record) => value ?? record.id ?? '—',
    },
    {
      title: '位置',
      dataIndex: 'url',
      render: (_value, record) =>
        sourceKindMeta(record.kind, record.url).kind === 'content'
          ? '固定内容'
          : (record.url ?? '—'),
    },
    {
      title: '已启用',
      dataIndex: 'enabled',
      width: 90,
      render: (value: boolean | undefined) => (value ? '是' : '否'),
    },
  ]

  return (
    <Flex vertical gap="middle">
      <Alert
        type="info"
        showIcon
        title="源顺序决定节点顺序、DNS policy 顺序与最终配置里的 !!GROUPID"
        description="源参数（前缀、过滤、请求头）在源管理页面维护，Profile 不覆盖源参数。"
      />
      {sources.isError ? <ErrorAlert error={sources.error} title="源列表加载失败" /> : null}
      <Typography.Title level={5}>已选源（顺序）</Typography.Title>
      <Table<SourceSummary>
        size="small"
        rowKey={(record) => record.id ?? record.name ?? ''}
        columns={columns}
        dataSource={orderedSelected}
        pagination={false}
        loading={sources.isPending}
        locale={{ emptyText: '尚未选择源' }}
      />
      <Typography.Title level={5}>全部源</Typography.Title>
      <Table<SourceSummary>
        size="small"
        rowKey={(record) => record.id ?? record.name ?? ''}
        rowSelection={{
          selectedRowKeys: draft.sourceIds,
          onChange: (keys) => {
            updateDraft({ sourceIds: keys.map(String) })
          },
        }}
        columns={allColumns}
        dataSource={sources.data ?? []}
        pagination={false}
        loading={sources.isPending}
        locale={{ emptyText: '尚无源' }}
      />
    </Flex>
  )
}

function RoutingTab({ draft, updateDraft }: DraftTabProps) {
  const navigate = useNavigate()
  const routings = useRoutings()
  const selected = (routings.data ?? []).find((routing) => routing.id === draft.routingId)

  return (
    <Flex vertical gap="middle">
      {routings.isError ? <ErrorAlert error={routings.error} title="路由列表加载失败" /> : null}
      <Form layout="vertical">
        <Form.Item label="Routing" required>
          <Select
            value={draft.routingId ?? undefined}
            loading={routings.isPending}
            placeholder="选择原生 routing"
            options={(routings.data ?? [])
              .filter((routing) => Boolean(routing.id))
              .map((routing) => ({
                value: routing.id as string,
                label: routing.name ?? routing.id ?? '',
              }))}
            onChange={(value: string) => {
              updateDraft({ routingId: value })
            }}
          />
        </Form.Item>
      </Form>
      {selected ? (
        <Card size="small" title="Routing 计数">
          <Space wrap>
            <Tag>组 {selected.counts?.groups ?? 0}</Tag>
            <Tag>规则集 {selected.counts?.rulesets ?? 0}</Tag>
            <Tag>规则 {selected.counts?.rules ?? 0}</Tag>
            <Button
              onClick={() => navigate(`/routing/${selected.id ?? ''}`)}
              disabled={!selected.id}
            >
              编辑 Routing
            </Button>
          </Space>
        </Card>
      ) : (
        <Empty description="尚未选择 routing" />
      )}
    </Flex>
  )
}

const baseContractGapTabs = [
  { key: 'general', label: 'General' },
  { key: 'dns', label: 'DNS' },
  { key: 'tun', label: 'TUN' },
  { key: 'sniffer', label: 'Sniffer' },
  { key: 'advanced', label: 'Advanced' },
]

function BaseTab({ draft, updateDraft }: DraftTabProps) {
  return (
    <Flex vertical gap="middle">
      <Alert
        type="info"
        showIcon
        title="Base 的结构化字段编辑依赖结构化 base 契约"
        description="管理 API 目前只暴露 profile.base 文本（OpenAPI Profile.base: string）。常用字段表单在契约补齐前不提供；完整内容可在 Raw 中编辑，保存时由服务端校验。"
      />
      <Tabs
        items={[
          ...baseContractGapTabs.map((tab) => ({
            key: tab.key,
            label: tab.label,
            children: (
              <Alert
                type="warning"
                showIcon
                title={`${tab.label} 结构化表单尚未开放`}
                description="该段需要服务端提供结构化 base 或默认模板；当前请在 Raw 子页编辑完整 YAML。"
              />
            ),
          })),
          {
            key: 'raw',
            label: 'Raw',
            children: (
              <Flex vertical gap="middle">
                <Tooltip title="管理 API 未暴露内置默认 base 模板，无法在前端恢复">
                  <Button disabled>恢复内置默认</Button>
                </Tooltip>
                <CodeEditor
                  value={draft.base}
                  language="yaml"
                  onChange={(value) => {
                    updateDraft({ base: value })
                  }}
                  ariaLabel="Profile base YAML"
                />
              </Flex>
            ),
          },
        ]}
      />
    </Flex>
  )
}

function OutputTab({ draft, updateDraft }: DraftTabProps) {
  return (
    <Form layout="vertical">
      <Form.Item label="输出模式" required>
        <Select
          value={draft.outputMode}
          options={[
            { value: 'inline', label: '内联（inline）' },
            { value: 'providers', label: 'Provider 模式' },
          ]}
          onChange={(value: 'inline' | 'providers') => {
            updateDraft({ outputMode: value })
          }}
        />
      </Form.Item>
      {draft.outputMode === 'providers' ? (
        <>
          <Form.Item label="Provider interval（秒）">
            <InputNumber
              min={0}
              value={draft.providerInterval}
              onChange={(value) => {
                updateDraft({ providerInterval: value ?? undefined })
              }}
              suffix="秒"
            />
          </Form.Item>
          <Form.Item label="Provider health check">
            <Switch
              checked={draft.providerHealthCheck}
              onChange={(checked) => {
                updateDraft({ providerHealthCheck: checked })
              }}
            />
          </Form.Item>
        </>
      ) : (
        <Alert type="info" showIcon title="内联模式不生成 provider 内容" />
      )}
    </Form>
  )
}

function SubscriptionTab({ profile, draft }: { profile: Profile; draft: ProfileDraft }) {
  const navigate = useNavigate()
  const { message } = AntdApp.useApp()
  const pending = usePendingRulesets()
  const [subscriptionCopied, setSubscriptionCopied] = useState(false)
  const subscriptionUrl = profile.subscription_url
  const current = profile.current
  const meta = profileStatusMeta(current?.status, current?.stale ?? false)

  return (
    <Flex vertical gap="middle">
      <Descriptions
        size="small"
        column={1}
        items={[
          {
            key: 'name',
            label: 'Profile',
            children: draft.name || draft.sourceIds.join(', '),
          },
          {
            key: 'enabled',
            label: '启用状态',
            children: (
              <Badge
                status={draft.enabled ? 'success' : 'default'}
                text={draft.enabled ? '已启用' : '已停用'}
              />
            ),
          },
          {
            key: 'status',
            label: '当前 generation',
            children: (
              <Space>
                <Badge status={meta.status} text={meta.text} />
                {current?.generation ? (
                  <Typography.Text code copyable>
                    {current.generation}
                  </Typography.Text>
                ) : null}
              </Space>
            ),
          },
          {
            key: 'updated',
            label: '最近更新',
            children: formatDateTime(current?.updated_at),
          },
          {
            key: 'url',
            label: '订阅 URL',
            children: subscriptionUrl ? (
              <Space wrap>
                <Typography.Text copyable={{ text: subscriptionUrl }}>
                  {subscriptionUrl}
                </Typography.Text>
                <Button
                  size="small"
                  onClick={() => {
                    void (async () => {
                      const copied = await copyToClipboard(subscriptionUrl)
                      setSubscriptionCopied(copied)
                      if (!copied) {
                        message.error('复制失败，请手动复制')
                      }
                    })()
                  }}
                >
                  {subscriptionCopied ? '已复制' : '复制'}
                </Button>
              </Space>
            ) : (
              <Typography.Text type="secondary">
                未返回订阅 URL（需配置 public_base_url）
              </Typography.Text>
            ),
          },
        ]}
      />
      {subscriptionUrl ? <QRCode value={subscriptionUrl} /> : null}
      {current?.stale ? (
        <Alert type="warning" showIcon title="当前配置已过期，订阅继续返回旧 generation" />
      ) : null}
      {(pending.data?.items?.length ?? 0) > 0 ? (
        <Alert
          type="warning"
          showIcon
          title={`有 ${pending.data?.items?.length ?? 0} 个规则集待确认`}
          description="生成只使用已批准规则集；请到路由编辑器的规则集页处理。"
        />
      ) : null}
      <Space wrap>
        <Button
          icon={<EyeOutlined />}
          onClick={() => navigate(`/profiles/${profile.id ?? ''}/preview`)}
          disabled={!profile.id}
        >
          打开合并预览
        </Button>
      </Space>
    </Flex>
  )
}

function PreviewPanel({
  preview,
  loading,
  onRefresh,
  staleDraft,
}: {
  preview: PreviewResult | undefined
  loading: boolean
  onRefresh: () => void
  staleDraft: boolean
}) {
  return (
    <Card
      title="预览"
      extra={
        <Button
          size="small"
          icon={<ReloadOutlined />}
          loading={loading}
          onClick={onRefresh}
        >
          刷新预览
        </Button>
      }
    >
      <Flex vertical gap="middle">
        {staleDraft ? (
          <Alert type="warning" showIcon title="表单有未保存修改，预览结果可能已过期" />
        ) : null}
        {loading ? (
          <LoadingBlock tip="正在生成预览" />
        ) : preview ? (
          preview.ok ? (
            <Tabs
              items={[
                {
                  key: 'config',
                  label: '配置 YAML',
                  children: (
                    <CodeEditor
                      value={preview.config ?? ''}
                      language="yaml"
                      readOnly
                      ariaLabel="Profile 预览配置"
                    />
                  ),
                },
                {
                  key: 'diagnostics',
                  label: `诊断（${preview.diagnostics.length}）`,
                  children: <DiagnosticsTable diagnostics={preview.diagnostics} />,
                },
              ]}
            />
          ) : (
            <Alert
              type="error"
              showIcon
              title="校验未通过"
              description={<DiagnosticsTable diagnostics={preview.diagnostics} />}
            />
          )
        ) : (
          <Empty description="点击“刷新预览”用当前草稿生成配置" />
        )}
      </Flex>
    </Card>
  )
}

interface ProfileEditorContentProps {
  profileId: string
  profile: Profile
}

function ProfileEditorContent({ profileId, profile }: ProfileEditorContentProps) {
  const navigate = useNavigate()
  const { message } = AntdApp.useApp()
  const isMobile = useIsMobile()
  const updateProfile = useUpdateProfile(profileId)
  const preview = usePreviewProfile(profileId)
  const [draft, setDraft] = useState<ProfileDraft>(() => toDraft(profile))
  const [dirty, setDirty] = useState(false)

  useUnsavedGuard(dirty)

  const updateDraft = (patch: Partial<ProfileDraft>) => {
    setDraft((previous) => ({ ...previous, ...patch }))
    setDirty(true)
  }

  const handleSave = async () => {
    if (!draft.name.trim()) {
      message.error('Profile 名称不能为空')
      return
    }
    if (!draft.routingId) {
      message.error('请先选择 Routing')
      return
    }
    try {
      await updateProfile.mutateAsync(toProfileInput(draft))
      setDirty(false)
      message.success('Profile 已保存')
    } catch {
      // 错误通过 Header 下方 ErrorAlert 展示。
    }
  }

  const handlePreview = async () => {
    if (!draft.routingId) {
      message.error('请先选择 Routing 再预览')
      return
    }
    try {
      await preview.mutateAsync({ profile: toProfileInput(draft) })
    } catch {
      // 错误通过预览面板外的 ErrorAlert 展示。
    }
  }

  const current = profile.current
  const statusMeta = profileStatusMeta(current?.status, current?.stale ?? false)

  const tabs = [
    {
      key: 'sources',
      label: '源',
      children: <SourcesTab draft={draft} updateDraft={updateDraft} />,
    },
    {
      key: 'routing',
      label: 'Routing',
      children: <RoutingTab draft={draft} updateDraft={updateDraft} />,
    },
    ...(isMobile
      ? []
      : [
          {
            key: 'base',
            label: 'Base',
            children: <BaseTab draft={draft} updateDraft={updateDraft} />,
          },
        ]),
    {
      key: 'output',
      label: '输出',
      children: <OutputTab draft={draft} updateDraft={updateDraft} />,
    },
    {
      key: 'subscription',
      label: '订阅',
      children: <SubscriptionTab profile={profile} draft={draft} />,
    },
  ]

  return (
    <Flex vertical gap="middle">
      <Flex align="center" justify="space-between" wrap gap="small">
        <Space align="center" wrap>
          <Typography.Title level={4}>{draft.name || 'Profile 编辑器'}</Typography.Title>
          <Badge status={statusMeta.status} text={statusMeta.text} />
          <Tag>{outputModeLabel(draft.outputMode)}</Tag>
          <Switch
            checked={draft.enabled}
            checkedChildren="启用"
            unCheckedChildren="停用"
            onChange={(checked) => {
              updateDraft({ enabled: checked })
            }}
          />
          {dirty ? <Tag color="gold">有未保存修改</Tag> : null}
        </Space>
        <Space wrap>
          <Button onClick={() => navigate('/profiles')}>返回列表</Button>
          <Button icon={<EyeOutlined />} onClick={() => navigate(`/profiles/${profileId}/preview`)}>
            完整预览
          </Button>
          <Button
            icon={<SafetyCertificateOutlined />}
            onClick={() => navigate(`/profiles/${profileId}/validate`)}
          >
            配置验证
          </Button>
          <Button
            icon={<ReloadOutlined />}
            loading={preview.isPending}
            onClick={() => {
              void handlePreview()
            }}
          >
            刷新预览
          </Button>
          <Button
            type="primary"
            icon={<SaveOutlined />}
            loading={updateProfile.isPending}
            onClick={() => {
              void handleSave()
            }}
          >
            保存
          </Button>
        </Space>
      </Flex>

      {updateProfile.isError ? (
        <ErrorAlert error={updateProfile.error} title="保存 Profile 失败" />
      ) : null}
      {preview.isError ? <ErrorAlert error={preview.error} title="生成预览失败" /> : null}
      {isMobile ? (
        <Alert
          type="info"
          showIcon
          title="窄屏隐藏 Base 编辑器与常驻预览"
          description="窄屏保留源顺序、Routing、输出与订阅操作；完整编辑与预览请使用桌面端。"
        />
      ) : null}

      {isMobile ? (
        <Card>
          <Tabs items={tabs} />
        </Card>
      ) : (
        <Splitter>
          <Splitter.Panel defaultSize="58%" min="35%">
            <Card>
              <Tabs items={tabs} />
            </Card>
          </Splitter.Panel>
          <Splitter.Panel min="25%">
            <PreviewPanel
              preview={preview.data}
              loading={preview.isPending}
              staleDraft={dirty && Boolean(preview.data)}
              onRefresh={() => {
                void handlePreview()
              }}
            />
          </Splitter.Panel>
        </Splitter>
      )}
    </Flex>
  )
}

/** Profile 编辑器：Splitter 左侧表单 + 右侧常驻预览；表单改动只标记预览过期。 */
export function ProfileEditorPage() {
  const { id } = useParams<{ id: string }>()
  const navigate = useNavigate()
  const profile = useProfile(id)

  if (!id) {
    return (
      <Result
        status="404"
        title="缺少 Profile ID"
        extra={
          <Button type="primary" onClick={() => navigate('/profiles')}>
            返回 Profile 列表
          </Button>
        }
      />
    )
  }

  if (profile.isError) {
    return (
      <ErrorAlert
        error={profile.error}
        title="Profile 详情加载失败"
        onRetry={() => {
          void profile.refetch()
        }}
      />
    )
  }

  if (profile.isPending || !profile.data) {
    return <Card loading />
  }

  return <ProfileEditorContent key={id} profileId={id} profile={profile.data} />
}
