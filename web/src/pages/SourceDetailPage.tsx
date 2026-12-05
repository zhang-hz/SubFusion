import { useEffect, useState } from 'react'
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
  Input,
  InputNumber,
  Result,
  Select,
  Space,
  Switch,
  Tabs,
  Tag,
  Typography,
} from 'antd'
import { DeleteOutlined, PlusOutlined, ReloadOutlined, SaveOutlined, ThunderboltOutlined } from '@ant-design/icons'
import { useFetchSource, useSource, useTestSource, useUpdateSource } from '../api/sources'
import type { Source, SourceInput, SourceTest } from '../api/types'
import { CodeEditor } from '../components/CodeEditor'
import { DiagnosticsTable } from '../components/DiagnosticsTable'
import { ErrorAlert } from '../components/ErrorAlert'
import { useIsMobile } from '../hooks/useIsMobile'
import { useUnsavedGuard } from '../hooks/useUnsavedGuard'
import { isApiError } from '../utils/errors'
import { formatDateTime } from '../utils/format'
import { sourceFormatLabel, sourceStatusMeta } from '../utils/status'

interface HeaderRow {
  key?: string
  value?: string
}

interface SourceFormValues {
  name: string
  format: 'auto' | 'yaml' | 'links'
  url?: string
  content?: string
  headers: HeaderRow[]
  prefix?: string
  include?: string
  exclude?: string
  pseudo_filter: string[]
  disable_pseudo_filter: boolean
  hosts: 'merge' | 'ignore'
  timeout_ms?: number
  enabled: boolean
}

function toFormValues(source: Source): SourceFormValues {
  return {
    name: source.name ?? '',
    format: (source.format as SourceFormValues['format'] | undefined) ?? 'auto',
    url: source.url,
    content: source.content,
    headers: Object.entries(source.headers ?? {}).map(([key, value]) => ({ key, value })),
    prefix: source.prefix,
    include: source.include,
    exclude: source.exclude,
    pseudo_filter: source.pseudo_filter ?? [],
    disable_pseudo_filter: source.disable_pseudo_filter ?? false,
    hosts: (source.hosts as SourceFormValues['hosts'] | undefined) ?? 'merge',
    timeout_ms: source.timeout_ms,
    enabled: source.enabled ?? true,
  }
}

function toSourceInput(values: SourceFormValues): SourceInput {
  const headers: Record<string, string> = {}
  for (const row of values.headers ?? []) {
    if (row.key) {
      headers[row.key] = row.value ?? ''
    }
  }
  const input: SourceInput = {
    name: values.name,
    format: values.format,
    enabled: values.enabled,
    headers,
    pseudo_filter: values.pseudo_filter ?? [],
    disable_pseudo_filter: values.disable_pseudo_filter,
    hosts: values.hosts,
  }
  if (values.url) {
    input.url = values.url
  }
  if (values.content) {
    input.content = values.content
  }
  if (values.prefix) {
    input.prefix = values.prefix
  }
  if (values.include) {
    input.include = values.include
  }
  if (values.exclude) {
    input.exclude = values.exclude
  }
  if (values.timeout_ms !== undefined && values.timeout_ms !== null) {
    input.timeout_ms = values.timeout_ms
  }
  return input
}

function resolverText(test: SourceTest): string {
  const resolver = test.resolver
  if (!resolver) {
    return '—'
  }
  const parts: string[] = []
  if (resolver.origin) {
    parts.push(`来源：${resolver.origin}`)
  }
  if (resolver.servers?.length) {
    parts.push(`服务器：${resolver.servers.join(', ')}`)
  }
  if (resolver.warnings?.length) {
    parts.push(`告警：${resolver.warnings.join('；')}`)
  }
  return parts.length > 0 ? parts.join('；') : '—'
}

function SourceTestPanel({ test }: { test: SourceTest }) {
  const nodeTypes = Object.entries(test.nodes?.types ?? {})
  return (
    <Flex vertical gap="middle">
      <Alert
        type={test.ok ? 'success' : 'error'}
        showIcon
        title={test.ok ? '拉取与解析成功' : '拉取或解析失败'}
      />
      <Descriptions
        bordered
        size="small"
        column={2}
        items={[
          {
            key: 'nodes',
            label: '节点总数',
            children: String(test.nodes?.total ?? 0),
          },
          {
            key: 'types',
            label: '类型分布',
            children:
              nodeTypes.length > 0 ? (
                <Space wrap>
                  {nodeTypes.map(([type, count]) => (
                    <Tag key={type}>
                      {type}: {count}
                    </Tag>
                  ))}
                </Space>
              ) : (
                '—'
              ),
          },
          {
            key: 'domains',
            label: '节点域名',
            children:
              test.domains?.length ? (
                <Space wrap>
                  {test.domains.map((domain) => (
                    <Typography.Text code key={domain}>
                      {domain}
                    </Typography.Text>
                  ))}
                </Space>
              ) : (
                '—'
              ),
          },
          {
            key: 'resolver',
            label: '解析器推导',
            children: resolverText(test),
          },
          {
            key: 'hosts',
            label: 'hosts',
            children: test.hosts?.length ? JSON.stringify(test.hosts) : '—',
          },
          {
            key: 'ignored',
            label: '忽略段',
            children: test.ignored?.length ? test.ignored.join(', ') : '—',
          },
        ]}
      />
      <Typography.Title level={5}>诊断</Typography.Title>
      <DiagnosticsTable diagnostics={test.diagnostics} />
    </Flex>
  )
}

/** 源详情与编辑：Basic/Preview/Raw 三个 Tab；测试可用未保存草稿执行。 */
export function SourceDetailPage() {
  const { id } = useParams<{ id: string }>()
  const navigate = useNavigate()
  const { message } = AntdApp.useApp()
  const source = useSource(id)
  const updateSource = useUpdateSource(id)
  const testSource = useTestSource()
  const fetchSource = useFetchSource()
  const isMobile = useIsMobile()
  const [form] = Form.useForm<SourceFormValues>()
  const [activeTab, setActiveTab] = useState('basic')
  const [dirty, setDirty] = useState(false)

  useUnsavedGuard(dirty)

  useEffect(() => {
    if (source.data && !dirty) {
      form.setFieldsValue(toFormValues(source.data))
    }
  }, [source.data, dirty, form])

  const handleSave = async () => {
    let values: SourceFormValues
    try {
      values = await form.validateFields()
    } catch {
      return
    }
    try {
      await updateSource.mutateAsync(toSourceInput(values))
      setDirty(false)
      message.success('源已保存')
      testSource.reset()
      fetchSource.reset()
    } catch {
      // 服务端错误由表单上方的 ErrorAlert 展示。
    }
  }

  const currentTest = testSource.data ?? fetchSource.data

  const handleTest = async () => {
    let values: SourceFormValues
    try {
      values = await form.validateFields()
    } catch {
      return
    }
    try {
      await testSource.mutateAsync(toSourceInput(values))
      setActiveTab('preview')
    } catch {
      setActiveTab('preview')
    }
  }

  const handleFetch = async () => {
    if (!id) {
      return
    }
    try {
      await fetchSource.mutateAsync(id)
      setActiveTab('preview')
    } catch {
      setActiveTab('preview')
    }
  }

  if (!id) {
    return (
      <Result
        status="404"
        title="缺少源 ID"
        extra={
          <Button type="primary" onClick={() => navigate('/sources')}>
            返回源列表
          </Button>
        }
      />
    )
  }

  if (source.isError) {
    if (isApiError(source.error) && source.error.status === 404) {
      return (
        <Result
          status="404"
          title="源不存在"
          subTitle="可能已被删除；请返回列表确认。"
          extra={
            <Button type="primary" onClick={() => navigate('/sources')}>
              返回源列表
            </Button>
          }
        />
      )
    }
    return (
      <ErrorAlert
        error={source.error}
        title="源详情加载失败"
        onRetry={() => {
          void source.refetch()
        }}
      />
    )
  }

  if (source.isPending || !source.data) {
    return <Card loading />
  }

  const statusMeta = sourceStatusMeta(source.data.last_status)

  return (
    <Flex vertical gap="middle">
      <Flex align="center" justify="space-between" wrap gap="small">
        <Space align="center">
          <Typography.Title level={4}>{source.data.name ?? source.data.id ?? '源详情'}</Typography.Title>
          <Badge status={statusMeta.status} text={statusMeta.text} />
          <Tag>{sourceFormatLabel(source.data.format)}</Tag>
        </Space>
        <Space>
          <Button onClick={() => navigate('/sources')}>返回列表</Button>
          <Button
            icon={<ReloadOutlined />}
            loading={fetchSource.isPending}
            onClick={() => {
              void handleFetch()
            }}
          >
            刷新缓存
          </Button>
        </Space>
      </Flex>

      <Descriptions
        size="small"
        column={{ xs: 1, sm: 2, md: 3 }}
        items={[
          { key: 'status', label: '拉取状态', children: statusMeta.text },
          { key: 'fetched', label: '最近拉取', children: formatDateTime(source.data.last_fetched_at) },
          { key: 'error', label: '最近错误', children: source.data.last_error || '—' },
        ]}
      />

      {updateSource.isError ? <ErrorAlert error={updateSource.error} title="保存源失败" /> : null}
      {testSource.isError ? <ErrorAlert error={testSource.error} title="源测试失败" /> : null}
      {fetchSource.isError ? <ErrorAlert error={fetchSource.error} title="刷新缓存失败" /> : null}

      <Card>
        <Tabs
          activeKey={activeTab}
          onChange={(key) => {
            setActiveTab(key)
          }}
          items={[
            {
              key: 'basic',
              label: '基本信息',
              children: (
                <Form
                  form={form}
                  layout="vertical"
                  onValuesChange={() => {
                    setDirty(true)
                  }}
                >
                  <Flex wrap gap="middle">
                    <Form.Item
                      name="name"
                      label="名称"
                      rules={[{ required: true, message: '请输入源名称' }]}
                    >
                      <Input placeholder="例如 VPN1" />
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
                    <Form.Item name="timeout_ms" label="拉取超时">
                      <InputNumber min={1000} step={500} suffix="ms" />
                    </Form.Item>
                    <Form.Item name="enabled" label="启用" valuePropName="checked">
                      <Switch />
                    </Form.Item>
                  </Flex>
                  <Form.Item name="url" label="订阅 URL" tooltip="与粘贴内容二选一；公网实例默认拒绝私网 URL">
                    <Input placeholder="https://example.com/sub" />
                  </Form.Item>
                  <Form.Item name="content" label="粘贴内容" tooltip="本地 YAML/链接内容，与 URL 二选一">
                    <Input.TextArea rows={6} placeholder="粘贴 mihomo YAML 或分享链接" />
                  </Form.Item>
                  <Form.Item label="请求头">
                    <Form.List name="headers">
                      {(fields, { add, remove }) => (
                        <Flex vertical gap="small">
                          {fields.map((field) => (
                            <Space key={field.key} align="baseline" wrap>
                              <Form.Item
                                name={[field.name, 'key']}
                                rules={[{ required: true, message: '请输入 Header 名' }]}
                              >
                                <Input placeholder="Header 名" />
                              </Form.Item>
                              <Form.Item name={[field.name, 'value']}>
                                <Input placeholder="Header 值" />
                              </Form.Item>
                              <Button
                                type="text"
                                danger
                                icon={<DeleteOutlined />}
                                aria-label="删除请求头"
                                onClick={() => {
                                  remove(field.name)
                                }}
                              />
                            </Space>
                          ))}
                          <Button
                            type="dashed"
                            icon={<PlusOutlined />}
                            onClick={() => {
                              add({ key: '', value: '' })
                            }}
                          >
                            添加请求头
                          </Button>
                        </Flex>
                      )}
                    </Form.List>
                  </Form.Item>
                  <Flex wrap gap="middle">
                    <Form.Item name="prefix" label="节点前缀">
                      <Input placeholder="[VPN1] " />
                    </Form.Item>
                    <Form.Item name="hosts" label="hosts 策略">
                      <Select
                        options={[
                          { value: 'merge', label: '合并' },
                          { value: 'ignore', label: '忽略' },
                        ]}
                      />
                    </Form.Item>
                    <Form.Item
                      name="disable_pseudo_filter"
                      label="关闭伪节点过滤"
                      valuePropName="checked"
                    >
                      <Switch />
                    </Form.Item>
                  </Flex>
                  <Form.Item name="pseudo_filter" label="伪节点规则">
                    <Select mode="tags" placeholder="输入后回车添加关键字" />
                  </Form.Item>
                  <Form.Item name="include" label="include 过滤">
                    <Input placeholder="节点名包含的正则" />
                  </Form.Item>
                  <Form.Item name="exclude" label="exclude 过滤">
                    <Input placeholder="节点名排除的正则" />
                  </Form.Item>
                  <Space wrap>
                    <Button
                      type="primary"
                      icon={<SaveOutlined />}
                      loading={updateSource.isPending}
                      onClick={() => {
                        void handleSave()
                      }}
                    >
                      保存
                    </Button>
                    <Button
                      icon={<ThunderboltOutlined />}
                      loading={testSource.isPending}
                      onClick={() => {
                        void handleTest()
                      }}
                    >
                      测试当前草稿
                    </Button>
                    {dirty ? <Tag color="gold">有未保存修改</Tag> : null}
                  </Space>
                </Form>
              ),
            },
            {
              key: 'preview',
              label: '测试与解析预览',
              children: currentTest ? (
                <SourceTestPanel test={currentTest} />
              ) : (
                <Empty description="尚无测试结果">
                  <Alert
                    type="info"
                    showIcon
                    title="点击“测试当前草稿”后用未保存配置拉取并解析，或点击“刷新缓存”拉取已保存源。"
                  />
                </Empty>
              ),
            },
            {
              key: 'raw',
              label: '原始内容',
              children: isMobile ? (
                <Alert
                  type="info"
                  showIcon
                  title="窄屏不展示源码编辑器"
                  description="请在桌面端查看或编辑源内容。"
                />
              ) : source.data.content ? (
                <CodeEditor value={source.data.content} language="yaml" readOnly ariaLabel="源原始内容" />
              ) : (
                <Empty description="该源未保存原始内容（URL 源需服务端缓存后才有内容）" />
              ),
            },
          ]}
        />
      </Card>
    </Flex>
  )
}
