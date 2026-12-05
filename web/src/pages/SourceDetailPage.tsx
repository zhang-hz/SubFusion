import { useEffect, useRef, useState } from 'react'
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
  Segmented,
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
import { SourceContentEditor } from '../components/SourceContentEditor'
import { useIsMobile } from '../hooks/useIsMobile'
import { useUnsavedGuard } from '../hooks/useUnsavedGuard'
import { isApiError } from '../utils/errors'
import { formatBytes, formatDateTime } from '../utils/format'
import {
  sourceFetchStateMeta,
  sourceFormatLabel,
  sourceKindMeta,
  type SourceLocationKind,
} from '../utils/status'

interface HeaderRow {
  key?: string
  value?: string
}

interface SourceFormValues {
  name: string
  location: SourceLocationKind
  format: 'auto' | 'yaml' | 'links'
  url?: string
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

const locationOptions = [
  { value: 'url', label: '订阅链接' },
  { value: 'content', label: '固定内容' },
]

function toFormValues(source: Source): SourceFormValues {
  return {
    name: source.name ?? '',
    location: sourceKindMeta(source.kind, source.url).kind,
    format: (source.format as SourceFormValues['format'] | undefined) ?? 'auto',
    url: source.url,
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

/**
 * 构造保存/测试请求：位置类型决定提交哪一侧，并显式清空另一侧以保持
 * url/content 互斥（切换订阅链接与固定内容时服务端不会残留旧值）。
 */
function toSourceInput(
  values: SourceFormValues,
  locationKind: SourceLocationKind,
  content: string,
): SourceInput {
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
    pseudo_filter: values.pseudo_filter ?? [],
    disable_pseudo_filter: values.disable_pseudo_filter,
    hosts: values.hosts,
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
  if (locationKind === 'content') {
    input.url = ''
    input.content = content
    return input
  }
  input.content = ''
  input.url = (values.url ?? '').trim()
  input.headers = headers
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
  const isContent = test.kind === 'content'
  return (
    <Flex vertical gap="middle">
      <Alert
        type={test.ok ? 'success' : 'error'}
        showIcon
        title={
          test.ok
            ? isContent
              ? '固定内容解析成功（无网络请求，无需刷新）'
              : '拉取与解析成功'
            : '拉取或解析失败'
        }
      />
      <Descriptions
        bordered
        size="small"
        column={2}
        items={[
          {
            key: 'kind',
            label: '源类型',
            children: isContent ? '固定内容' : '订阅链接',
          },
          {
            key: 'refreshed',
            label: '本次拉取',
            children: test.refreshed ? '已访问上游' : '无需刷新',
          },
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
  const contentDraft = useRef('')

  useUnsavedGuard(dirty)

  useEffect(() => {
    if (source.data && !dirty) {
      contentDraft.current = source.data.content ?? ''
      form.setFieldsValue(toFormValues(source.data))
    }
  }, [source.data, dirty, form])

  const persistedKind = source.data
    ? sourceKindMeta(source.data.kind, source.data.url).kind
    : 'url'
  const watchedLocation = Form.useWatch('location', form) as SourceLocationKind | undefined
  const locationKind = watchedLocation ?? persistedKind

  const currentTest = testSource.data ?? fetchSource.data

  const savedKind = source.data
    ? sourceKindMeta(source.data.kind, source.data.url).kind
    : 'url'
  const savedKindMeta = sourceKindMeta(source.data?.kind, source.data?.url)

  /** 校验表单并返回构造好的请求；内容为空等草稿校验失败时返回 null。 */
  const buildInput = async (): Promise<SourceInput | null> => {
    let values: SourceFormValues
    try {
      values = await form.validateFields()
    } catch {
      return null
    }
    const kind = values.location ?? locationKind
    const content = contentDraft.current
    if (kind === 'content' && !content.trim()) {
      message.error('请输入固定内容')
      return null
    }
    if (kind === 'url' && !(values.url ?? '').trim()) {
      message.error('请输入订阅 URL')
      return null
    }
    return toSourceInput(values, kind, content)
  }

  const handleSave = async () => {
    const input = await buildInput()
    if (!input) {
      return
    }
    try {
      await updateSource.mutateAsync(input)
      setDirty(false)
      message.success('源已保存')
      testSource.reset()
      fetchSource.reset()
    } catch {
      // 服务端错误由表单上方的 ErrorAlert 展示。
    }
  }

  const handleTest = async () => {
    const input = await buildInput()
    if (!input) {
      return
    }
    try {
      await testSource.mutateAsync(input)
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

  const statusMeta = sourceFetchStateMeta(savedKind, source.data.last_status)

  return (
    <Flex vertical gap="middle">
      <Flex align="center" justify="space-between" wrap gap="small">
        <Space align="center">
          <Typography.Title level={4}>{source.data.name ?? source.data.id ?? '源详情'}</Typography.Title>
          <Tag color={savedKindMeta.color}>{savedKindMeta.text}</Tag>
          <Badge status={statusMeta.status} text={statusMeta.text} />
          <Tag>{sourceFormatLabel(source.data.format)}</Tag>
        </Space>
        <Space>
          <Button onClick={() => navigate('/sources')}>返回列表</Button>
          {savedKind === 'url' ? (
            <Button
              icon={<ReloadOutlined />}
              loading={fetchSource.isPending}
              onClick={() => {
                void handleFetch()
              }}
            >
              刷新缓存
            </Button>
          ) : null}
        </Space>
      </Flex>

      <Descriptions
        size="small"
        column={{ xs: 1, sm: 2, md: 3 }}
        items={[
          { key: 'status', label: '拉取状态', children: statusMeta.text },
          {
            key: 'fetched',
            label: '最近拉取',
            children: savedKind === 'content' ? '—' : formatDateTime(source.data.last_fetched_at),
          },
          {
            key: 'bytes',
            label: '正文大小',
            children:
              savedKind === 'content' ? formatBytes(source.data.content_bytes) : '—',
          },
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
                  onValuesChange={(changed: Partial<SourceFormValues>) => {
                    // 切换位置类型时丢弃未保存的内联正文，避免编辑器与草稿不一致。
                    if (changed.location !== undefined) {
                      contentDraft.current = source.data?.content ?? ''
                    }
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
                    <Form.Item name="location" label="位置类型" rules={[{ required: true }]}>
                      <Segmented options={locationOptions} />
                    </Form.Item>
                    {locationKind === 'url' ? (
                      <Form.Item name="timeout_ms" label="拉取超时">
                        <InputNumber min={1000} step={500} suffix="ms" />
                      </Form.Item>
                    ) : null}
                    <Form.Item name="enabled" label="启用" valuePropName="checked">
                      <Switch />
                    </Form.Item>
                  </Flex>
                  {locationKind === 'content' ? (
                    <Form.Item
                      label="固定内容"
                      required
                      tooltip="保存后直接解析内联正文；不访问网络、无需刷新，与订阅 URL 二选一"
                    >
                      {isMobile ? (
                        <Alert
                          type="info"
                          showIcon
                          title="窄屏不展示内容编辑器"
                          description="固定内容正文在桌面端编辑；移动端保存不会修改已保存正文。"
                        />
                      ) : (
                        <SourceContentEditor
                          key={`${source.data.id}:${locationKind}`}
                          initialValue={source.data.content ?? ''}
                          ariaLabel="固定内容"
                          onChange={(next) => {
                            contentDraft.current = next
                          }}
                          onDirty={() => {
                            setDirty(true)
                          }}
                        />
                      )}
                    </Form.Item>
                  ) : (
                    <>
                      <Form.Item
                        name="url"
                        label="订阅 URL"
                        rules={[{ required: true, message: '请输入订阅 URL' }]}
                        tooltip="与固定内容二选一；公网实例默认拒绝私网 URL"
                      >
                        <Input placeholder="https://example.com/sub" />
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
                    </>
                  )}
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
                    title="点击“测试当前草稿”后用未保存配置解析，或点击“刷新缓存”拉取已保存订阅源。"
                  />
                </Empty>
              ),
            },
            {
              key: 'raw',
              label: '原始内容',
              children:
                savedKind === 'content' ? (
                  isMobile ? (
                    <Alert
                      type="info"
                      showIcon
                      title="窄屏不展示源码编辑器"
                      description="请在桌面端查看固定内容正文。"
                    />
                  ) : (
                    <CodeEditor
                      value={source.data.content ?? ''}
                      language="yaml"
                      readOnly
                      ariaLabel="源原始内容"
                      height="22rem"
                    />
                  )
                ) : (
                  <Empty description="订阅链接源没有内联正文；固定内容源才保存正文" />
                ),
            },
          ]}
        />
      </Card>
    </Flex>
  )
}
