import { useEffect, useRef, useState } from 'react'
import { useNavigate, useParams, useSearchParams } from 'react-router'
import {
  Alert,
  App as AntdApp,
  Button,
  Card,
  Flex,
  Space,
  Table,
  Tabs,
  Tag,
  Typography,
  type TableProps,
} from 'antd'
import {
  CopyOutlined,
  DownloadOutlined,
  ReloadOutlined,
  SafetyCertificateOutlined,
  SyncOutlined,
} from '@ant-design/icons'
import { useProfile, usePreviewProfile, useRefreshProfile } from '../api/profiles'
import type {
  DnsMatrixEntry,
  PreviewProvider,
  PreviewReference,
  PreviewResult,
  RefreshResult,
} from '../api/types'
import { CodeEditor } from '../components/CodeEditor'
import { DiagnosticsTable, LoadingBlock } from '../components/DiagnosticsTable'
import { ErrorAlert } from '../components/ErrorAlert'
import { useIsMobile } from '../hooks/useIsMobile'
import { copyToClipboard } from '../utils/clipboard'
import { formatBytes, formatDateTime } from '../utils/format'
import { errorMessage } from '../utils/errors'

function DnsMatrixTable({ entries }: { entries: DnsMatrixEntry[] }) {
  const columns: TableProps<DnsMatrixEntry>['columns'] = [
    { title: '源', dataIndex: 'source', render: (value: string | undefined) => value ?? '—' },
    { title: '节点域名', dataIndex: 'domain', render: (value: string | undefined) => value ?? '—' },
    {
      title: '解析器',
      dataIndex: 'servers',
      render: (value: string[] | undefined) =>
        value?.length ? (
          <Space wrap size="small">
            {value.map((server) => (
              <Typography.Text code key={server}>
                {server}
              </Typography.Text>
            ))}
          </Space>
        ) : (
          '—'
        ),
    },
    { title: '来源', dataIndex: 'origin', render: (value: string | undefined) => value ?? '—' },
    {
      title: '冲突',
      dataIndex: 'conflicts',
      render: (value: string[] | undefined) =>
        value?.length ? (
          <Space wrap size="small">
            {value.map((conflict) => (
              <Tag color="red" key={conflict}>
                {conflict}
              </Tag>
            ))}
          </Space>
        ) : (
          '无'
        ),
    },
  ]
  return (
    <Table<DnsMatrixEntry>
      size="small"
      rowKey={(record) => `${record.source ?? ''}-${record.domain ?? ''}`}
      columns={columns}
      dataSource={entries}
      pagination={{ pageSize: 20, showSizeChanger: false }}
      scroll={{ x: 'max-content' }}
      locale={{ emptyText: '没有 DNS 作用域条目' }}
    />
  )
}

function ReferencesTable({ entries }: { entries: PreviewReference[] }) {
  const columns: TableProps<PreviewReference>['columns'] = [
    { title: 'From', dataIndex: 'from', render: (value: string | undefined) => value ?? '—' },
    { title: 'To', dataIndex: 'to', render: (value: string | undefined) => value ?? '—' },
    {
      title: '状态',
      dataIndex: 'status',
      render: (value: string | undefined) => <Tag>{value ?? '—'}</Tag>,
    },
  ]
  return (
    <Table<PreviewReference>
      size="small"
      rowKey={(record) => `${record.from ?? ''}-${record.to ?? ''}`}
      columns={columns}
      dataSource={entries}
      pagination={{ pageSize: 20, showSizeChanger: false }}
      locale={{ emptyText: '没有引用重写记录' }}
    />
  )
}

function ProvidersTable({ entries }: { entries: PreviewProvider[] }) {
  const columns: TableProps<PreviewProvider>['columns'] = [
    {
      title: '源',
      dataIndex: 'source_id',
      render: (value: string | undefined) => value ?? '—',
    },
    {
      title: 'URL',
      dataIndex: 'url',
      render: (value: string | undefined) =>
        value ? (
          <Typography.Text copyable={{ text: value }}>{value}</Typography.Text>
        ) : (
          '—'
        ),
    },
    {
      title: '大小',
      dataIndex: 'bytes',
      render: (value: number | undefined) => formatBytes(value),
    },
    {
      title: '校验',
      dataIndex: 'valid',
      render: (value: boolean | undefined) =>
        value ? <Tag color="green">有效</Tag> : <Tag color="red">无效</Tag>,
    },
    {
      title: 'Hash',
      dataIndex: 'hash',
      render: (value: string | undefined) =>
        value ? <Typography.Text code>{value.slice(0, 16)}…</Typography.Text> : '—',
    },
  ]
  return (
    <Table<PreviewProvider>
      size="small"
      rowKey={(record) => record.source_id ?? record.url ?? ''}
      columns={columns}
      dataSource={entries}
      pagination={false}
      scroll={{ x: 'max-content' }}
      locale={{ emptyText: '没有 provider 内容（内联模式不生成 provider）' }}
    />
  )
}

function PreviewTabs({
  preview,
  isMobile,
  activeTab,
  onTabChange,
}: {
  preview: PreviewResult
  isMobile: boolean
  activeTab: string
  onTabChange: (key: string) => void
}) {
  return (
    <>
      {!preview.ok ? (
        <Alert
          type="error"
          showIcon
          title="校验未通过，预览不能发布"
          description={<DiagnosticsTable diagnostics={preview.diagnostics} />}
        />
      ) : null}
      <Tabs
        activeKey={activeTab}
        onChange={onTabChange}
        items={[
          {
            key: 'config',
            label: 'Config',
            children: isMobile ? (
              <Alert
                type="info"
                showIcon
                title="窄屏不展示完整配置编辑器"
                description="请在桌面端查看配置 YAML；窄屏可继续查看诊断、DNS 矩阵与引用。"
              />
            ) : (
              <CodeEditor
                value={preview.config ?? ''}
                language="yaml"
                readOnly
                ariaLabel="最终 mihomo YAML"
              />
            ),
          },
          {
            key: 'diff',
            label: 'Diff',
            children: (
              <Alert
                type="info"
                showIcon
                title="缺少当前 generation 的配置文本与差异 API"
                description="管理 API 只提供预览结果，未暴露当前 generation 的 YAML 或 approved/preview diff 端点；Diff 待契约补齐后实现。"
              />
            ),
          },
          {
            key: 'diagnostics',
            label: `Diagnostics（${preview.diagnostics.length}）`,
            children: <DiagnosticsTable diagnostics={preview.diagnostics} />,
          },
          {
            key: 'dns',
            label: 'DNS Matrix',
            children: <DnsMatrixTable entries={preview.dns_matrix ?? []} />,
          },
          {
            key: 'references',
            label: 'References',
            children: <ReferencesTable entries={preview.references ?? []} />,
          },
          {
            key: 'providers',
            label: 'Providers',
            children: <ProvidersTable entries={preview.providers ?? []} />,
          },
        ]}
      />
    </>
  )
}

/** 合并预览：Config/Diff/Diagnostics/DNS Matrix/References/Providers 与刷新发布。 */
export function ProfilePreviewPage() {
  const { id } = useParams<{ id: string }>()
  const navigate = useNavigate()
  const [searchParams] = useSearchParams()
  const { message } = AntdApp.useApp()
  const isMobile = useIsMobile()
  const profile = useProfile(id)
  const preview = usePreviewProfile(id)
  const refresh = useRefreshProfile(id)
  const [activeTab, setActiveTab] = useState(searchParams.get('tab') ?? 'config')
  const autoStartedRef = useRef(false)
  const [refreshResult, setRefreshResult] = useState<RefreshResult | null>(null)

  useEffect(() => {
    if (!id || autoStartedRef.current) {
      return
    }
    autoStartedRef.current = true
    void preview.mutateAsync({}).catch(() => {
      // 失败由 ErrorAlert 展示；预览页不静默伪造成功。
    })
  }, [id, preview])

  const handleCopy = async () => {
    const config = preview.data?.config
    if (!config) {
      message.warning('没有可复制的配置')
      return
    }
    const copied = await copyToClipboard(config)
    if (copied) {
      message.success('配置已复制')
    } else {
      message.error('复制失败，请手动复制')
    }
  }

  const handleDownload = () => {
    const config = preview.data?.config
    if (!config) {
      message.warning('没有可下载的配置')
      return
    }
    const blob = new Blob([config], { type: 'application/yaml' })
    const url = URL.createObjectURL(blob)
    const anchor = document.createElement('a')
    anchor.href = url
    anchor.download = `${profile.data?.id ?? 'profile'}.yaml`
    anchor.click()
    URL.revokeObjectURL(url)
  }

  const handleRefresh = async () => {
    try {
      const result = await refresh.mutateAsync()
      setRefreshResult(result)
      if (result.status === 'published') {
        message.success('刷新成功，当前配置已发布')
      } else if (result.status === 'stale') {
        message.warning('刷新失败，继续使用当前配置')
      } else {
        message.error('生成或校验失败，诊断见下方')
      }
    } catch (error) {
      message.error(errorMessage(error))
    }
  }

  if (!id) {
    return (
      <Alert
        type="error"
        showIcon
        title="缺少 Profile ID"
        action={
          <Button size="small" onClick={() => navigate('/profiles')}>
            返回列表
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

  return (
    <Flex vertical gap="middle">
      <Flex align="center" justify="space-between" wrap gap="small">
        <Space align="center" wrap>
          <Typography.Title level={4}>
            合并预览{profile.data?.name ? `：${profile.data.name}` : ''}
          </Typography.Title>
          {profile.data?.current?.updated_at ? (
            <Tag>当前 generation：{profile.data.current.generation ?? '未生成'}</Tag>
          ) : null}
          {profile.data?.current?.stale ? <Tag color="gold">stale</Tag> : null}
          <Typography.Text type="secondary">
            最近更新：{formatDateTime(profile.data?.current?.updated_at)}
          </Typography.Text>
        </Space>
        <Space wrap>
          <Button onClick={() => navigate(`/profiles/${id}`)}>返回编辑器</Button>
          <Button
            icon={<SafetyCertificateOutlined />}
            onClick={() => navigate(`/profiles/${id}/validate`)}
          >
            配置验证
          </Button>
          <Button
            icon={<CopyOutlined />}
            onClick={() => {
              void handleCopy()
            }}
            disabled={!preview.data?.config}
          >
            复制
          </Button>
          <Button
            icon={<DownloadOutlined />}
            onClick={handleDownload}
            disabled={!preview.data?.config}
          >
            下载
          </Button>
          <Button
            icon={<ReloadOutlined />}
            loading={preview.isPending}
            onClick={() => {
              void preview.mutateAsync({}).catch(() => {
                // 失败通过 ErrorAlert 展示。
              })
            }}
          >
            重新校验
          </Button>
          <Button
            type="primary"
            icon={<SyncOutlined />}
            loading={refresh.isPending}
            onClick={() => {
              void handleRefresh()
            }}
          >
            刷新发布
          </Button>
        </Space>
      </Flex>

      {preview.isError ? <ErrorAlert error={preview.error} title="生成预览失败" /> : null}
      {refreshResult ? (
        <Alert
          type={
            refreshResult.status === 'published'
              ? 'success'
              : refreshResult.status === 'stale'
                ? 'warning'
                : 'error'
          }
          showIcon
          title={
            refreshResult.status === 'published'
              ? '刷新成功，当前配置已发布'
              : refreshResult.status === 'stale'
                ? '刷新失败，继续使用当前配置'
                : '生成或校验失败'
          }
          description={
            refreshResult.diagnostics.length > 0 ? (
              <DiagnosticsTable diagnostics={refreshResult.diagnostics} />
            ) : refreshResult.generation ? (
              `generation：${refreshResult.generation}`
            ) : undefined
          }
        />
      ) : null}
      {refresh.isError ? <ErrorAlert error={refresh.error} title="刷新发布失败" /> : null}

      {preview.isPending ? (
        <Card>
          <LoadingBlock tip="正在生成预览与校验" />
        </Card>
      ) : preview.data ? (
        <Card>
          <PreviewTabs
            preview={preview.data}
            isMobile={isMobile}
            activeTab={activeTab}
            onTabChange={setActiveTab}
          />
        </Card>
      ) : (
        <Card>
          <Alert
            type="info"
            showIcon
            title="尚未生成预览"
            description="点击“重新校验”生成最终配置、诊断、DNS 矩阵、引用与 provider 信息。"
          />
        </Card>
      )}
    </Flex>
  )
}
