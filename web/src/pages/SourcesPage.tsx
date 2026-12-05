import { useEffect, useRef, useState } from 'react'
import { useNavigate } from 'react-router'
import { useMutation, useQueryClient } from '@tanstack/react-query'
import {
  App as AntdApp,
  Badge,
  Button,
  Card,
  Empty,
  Flex,
  Form,
  Input,
  Modal,
  Popconfirm,
  Segmented,
  Select,
  Space,
  Switch,
  Table,
  Tag,
  Typography,
  type TableProps,
} from 'antd'
import { PlusOutlined, ReloadOutlined } from '@ant-design/icons'
import {
  updateSourceRequest,
  useCreateSource,
  useDeleteSource,
  useFetchSource,
  useSources,
} from '../api/sources'
import { queryKeys } from '../api/keys'
import type { SourceInput, SourceSummary } from '../api/types'
import { DiagnosticsTable, LoadingBlock } from '../components/DiagnosticsTable'
import { ErrorAlert } from '../components/ErrorAlert'
import { SourceContentEditor } from '../components/SourceContentEditor'
import { useIsMobile } from '../hooks/useIsMobile'
import { errorMessage } from '../utils/errors'
import { formatBytes, formatDateTime, hostOfUrl } from '../utils/format'
import {
  sourceFetchStateMeta,
  sourceFormatLabel,
  sourceKindMeta,
  type SourceLocationKind,
} from '../utils/status'

interface SourceFormValues {
  name: string
  location: SourceLocationKind
  format: 'auto' | 'yaml' | 'links'
  url?: string
}

const locationOptions = [
  { value: 'url', label: '订阅链接' },
  { value: 'content', label: '固定内容' },
]

const statusFilterOptions = [
  { value: 'all', label: '全部状态' },
  { value: 'ok', label: '正常' },
  { value: 'stale', label: '过期' },
  { value: 'error', label: '失败' },
  { value: 'never', label: '未拉取' },
]

function CreateSourceModal({ open, onClose }: { open: boolean; onClose: () => void }) {
  const [form] = Form.useForm<SourceFormValues>()
  const createSource = useCreateSource()
  const navigate = useNavigate()
  const isMobile = useIsMobile()
  const { message } = AntdApp.useApp()
  const contentDraft = useRef('')
  const location = Form.useWatch('location', form) ?? 'url'
  const isContent = location === 'content'

  const resetForm = () => {
    form.resetFields()
    createSource.reset()
    contentDraft.current = ''
  }

  // 每次打开都从干净的草稿开始；位置类型默认订阅链接。
  useEffect(() => {
    if (open) {
      contentDraft.current = ''
    }
  }, [open])

  const handleCreate = async () => {
    let values: SourceFormValues
    try {
      values = await form.validateFields()
    } catch {
      return
    }
    const input: SourceInput = {
      name: values.name,
      format: values.format,
      enabled: true,
    }
    if (isContent) {
      const content = contentDraft.current
      if (!content.trim()) {
        message.error('请粘贴固定内容')
        return
      }
      input.content = content
    } else {
      input.url = (values.url ?? '').trim()
    }
    try {
      const created = await createSource.mutateAsync(input)
      if (!created.id) {
        throw new Error('服务未返回新源 id，无法进入详情页')
      }
      resetForm()
      onClose()
      navigate(`/sources/${created.id}`)
    } catch {
      // 创建失败保留表单并展示服务端错误。
    }
  }

  return (
    <Modal
      title="新建源"
      open={open}
      centered
      destroyOnHidden
      width={isMobile ? '100%' : 720}
      onCancel={() => {
        resetForm()
        onClose()
      }}
      footer={
        <Space>
          <Button
            onClick={() => {
              resetForm()
              onClose()
            }}
          >
            取消
          </Button>
          <Button
            type="primary"
            loading={createSource.isPending}
            onClick={() => {
              void handleCreate()
            }}
          >
            创建并编辑
          </Button>
        </Space>
      }
    >
      {createSource.isError ? <ErrorAlert error={createSource.error} title="创建源失败" /> : null}
      <Form
        form={form}
        layout="vertical"
        initialValues={{ format: 'auto', location: 'url' }}
        onValuesChange={(changed: Partial<SourceFormValues>) => {
          // 切换位置类型时丢弃未提交的内联正文，避免编辑器与草稿不一致。
          if (changed.location !== undefined) {
            contentDraft.current = ''
          }
        }}
      >
        <Form.Item name="name" label="名称" rules={[{ required: true, message: '请输入源名称' }]}>
          <Input placeholder="例如 VPN1" />
        </Form.Item>
        <Form.Item name="location" label="位置类型" rules={[{ required: true }]}>
          <Segmented options={locationOptions} />
        </Form.Item>
        <Form.Item name="format" label="格式" rules={[{ required: true }]}>
          <Select
            options={[
              { value: 'auto', label: '自动识别' },
              { value: 'yaml', label: 'mihomo YAML' },
              { value: 'links', label: '分享链接' },
            ]}
          />
        </Form.Item>
        {isContent ? (
          <Form.Item
            label="固定内容"
            required
            tooltip="保存后直接解析内联正文；不访问网络、无需刷新，与订阅 URL 二选一"
          >
            <SourceContentEditor
              initialValue=""
              ariaLabel="固定内容"
              height="16rem"
              onChange={(next) => {
                contentDraft.current = next
              }}
            />
          </Form.Item>
        ) : (
          <Form.Item
            name="url"
            label="订阅 URL"
            rules={[{ required: true, message: '请输入订阅 URL' }]}
            tooltip="与固定内容二选一；公网实例默认拒绝私网 URL"
          >
            <Input placeholder="https://example.com/sub" />
          </Form.Item>
        )}
      </Form>
    </Modal>
  )
}

/** 源列表：Table、工具栏筛选与启用开关；创建走居中 Modal，详情与完整编辑在独立路由。 */
export function SourcesPage() {
  const navigate = useNavigate()
  const { message, modal } = AntdApp.useApp()
  const queryClient = useQueryClient()
  const sources = useSources()
  const fetchSource = useFetchSource()
  const deleteSource = useDeleteSource()
  const updateSource = useMutation({
    mutationFn: (variables: { id: string; input: SourceInput }) =>
      updateSourceRequest(variables.id, variables.input),
    onSuccess: () => {
      void queryClient.invalidateQueries({ queryKey: queryKeys.sources })
    },
  })

  const [search, setSearch] = useState('')
  const [statusFilter, setStatusFilter] = useState('all')
  const [createOpen, setCreateOpen] = useState(false)

  const handleFetch = async (source: SourceSummary) => {
    if (!source.id) {
      return
    }
    try {
      const result = await fetchSource.mutateAsync(source.id)
      if (result.ok) {
        message.success(`拉取成功，共 ${result.nodes?.total ?? 0} 个节点`)
      } else {
        modal.error({
          title: '拉取或解析失败',
          width: 720,
          content: <DiagnosticsTable diagnostics={result.diagnostics} />,
        })
      }
    } catch (error) {
      message.error(`拉取失败：${errorMessage(error)}`)
    }
  }

  const handleToggleEnabled = async (source: SourceSummary, enabled: boolean) => {
    if (!source.id) {
      return
    }
    const input: SourceInput = { name: source.name ?? source.id, enabled }
    try {
      await updateSource.mutateAsync({ id: source.id, input })
      message.success(enabled ? '源已启用' : '源已停用')
    } catch (error) {
      message.error(`更新启用状态失败：${errorMessage(error)}`)
    }
  }

  const handleDelete = async (source: SourceSummary) => {
    if (!source.id) {
      return
    }
    try {
      await deleteSource.mutateAsync(source.id)
      message.success('源已删除')
    } catch (error) {
      message.error(`删除失败：${errorMessage(error)}`)
    }
  }

  const filtered = (sources.data ?? []).filter((source) => {
    const keyword = search.trim().toLowerCase()
    const matchesKeyword =
      !keyword ||
      (source.name ?? '').toLowerCase().includes(keyword) ||
      (source.id ?? '').toLowerCase().includes(keyword) ||
      (source.url ?? '').toLowerCase().includes(keyword)
    const kind = sourceKindMeta(source.kind, source.url).kind
    const matchesStatus =
      statusFilter === 'all' ||
      (kind === 'content'
        ? statusFilter === 'never'
        : (source.last_status ?? 'never') === statusFilter)
    return matchesKeyword && matchesStatus
  })

  const columns: TableProps<SourceSummary>['columns'] = [
    {
      title: '名称',
      dataIndex: 'name',
      render: (_value, record) => (
        <Button
          type="link"
          onClick={() => navigate(`/sources/${record.id ?? ''}`)}
          disabled={!record.id}
        >
          {record.name ?? record.id ?? '未命名源'}
        </Button>
      ),
    },
    {
      title: '类型',
      dataIndex: 'kind',
      render: (_value, record) => {
        const meta = sourceKindMeta(record.kind, record.url)
        return <Tag color={meta.color}>{meta.text}</Tag>
      },
    },
    {
      title: '位置',
      dataIndex: 'url',
      render: (_value, record) => {
        const meta = sourceKindMeta(record.kind, record.url)
        if (meta.kind === 'content') {
          return (
            <Typography.Text type="secondary">
              固定内容
              {record.content_bytes ? ` · ${formatBytes(record.content_bytes)}` : ''}
            </Typography.Text>
          )
        }
        return hostOfUrl(record.url)
      },
    },
    {
      title: '格式',
      dataIndex: 'format',
      render: (value: string | undefined) => <Tag>{sourceFormatLabel(value)}</Tag>,
    },
    {
      title: '前缀',
      dataIndex: 'prefix',
      render: (value: string | undefined) => (value ? <Typography.Text code>{value}</Typography.Text> : '—'),
    },
    {
      title: '启用',
      dataIndex: 'enabled',
      width: 90,
      render: (_value, record) => (
        <Switch
          size="small"
          checked={Boolean(record.enabled)}
          loading={updateSource.isPending}
          onChange={(checked) => {
            void handleToggleEnabled(record, checked)
          }}
        />
      ),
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
      title: '最近拉取',
      dataIndex: 'last_fetched_at',
      render: (value: string | undefined, record) =>
        sourceKindMeta(record.kind, record.url).kind === 'content'
          ? '—'
          : formatDateTime(value),
    },
    {
      title: '操作',
      key: 'actions',
      render: (_value, record) => {
        const kind = sourceKindMeta(record.kind, record.url).kind
        return (
          <Space size="small">
            {kind === 'url' ? (
              <Button
                size="small"
                icon={<ReloadOutlined />}
                disabled={!record.id}
                loading={fetchSource.isPending}
                onClick={() => {
                  void handleFetch(record)
                }}
              >
                拉取
              </Button>
            ) : (
              <Typography.Text type="secondary">固定内容无需刷新</Typography.Text>
            )}
            <Popconfirm
              title="删除源"
              description="被 Profile 引用时服务端会拒绝删除（409）。"
              okText="删除"
              cancelText="取消"
              onConfirm={() => {
                void handleDelete(record)
              }}
            >
              <Button size="small" danger disabled={!record.id}>
                删除
              </Button>
            </Popconfirm>
          </Space>
        )
      },
    },
  ]

  return (
    <Flex vertical gap="middle">
      <Typography.Title level={4}>源管理</Typography.Title>
      <Card
        title="源列表"
        extra={
          <Button
            type="primary"
            icon={<PlusOutlined />}
            onClick={() => {
              setCreateOpen(true)
            }}
          >
            新建源
          </Button>
        }
      >
        <Flex vertical gap="middle">
          <Flex wrap gap="middle">
            <Input.Search
              allowClear
              placeholder="搜索名称、ID 或 URL"
              aria-label="搜索源"
              onChange={(event) => {
                setSearch(event.target.value)
              }}
              onSearch={(value) => {
                setSearch(value)
              }}
            />
            <Select
              value={statusFilter}
              options={statusFilterOptions}
              onChange={(value: string) => {
                setStatusFilter(value)
              }}
            />
          </Flex>
          {sources.isError ? (
            <ErrorAlert
              error={sources.error}
              title="源列表加载失败"
              onRetry={() => {
                void sources.refetch()
              }}
            />
          ) : sources.isPending ? (
            <LoadingBlock />
          ) : (
            <Table<SourceSummary>
              rowKey={(record) => record.id ?? record.name ?? ''}
              loading={sources.isFetching}
              columns={columns}
              dataSource={filtered}
              scroll={{ x: 'max-content' }}
              pagination={{ pageSize: 10, showSizeChanger: false }}
              locale={{
                emptyText: (
                  <Empty
                    description={
                      (sources.data?.length ?? 0) === 0 ? '尚无源，先新建一个源' : '没有匹配的源'
                    }
                  />
                ),
              }}
            />
          )}
        </Flex>
      </Card>
      <CreateSourceModal
        open={createOpen}
        onClose={() => {
          setCreateOpen(false)
        }}
      />
    </Flex>
  )
}
