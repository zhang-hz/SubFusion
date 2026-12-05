import { useState } from 'react'
import { useNavigate } from 'react-router'
import {
  Alert,
  App as AntdApp,
  Button,
  Card,
  Descriptions,
  Flex,
  Form,
  Input,
  Modal,
  Select,
  Space,
  Steps,
  Table,
  Tabs,
  Tag,
  Typography,
  Upload,
  type TableProps,
  type UploadFile,
} from 'antd'
import { InboxOutlined } from '@ant-design/icons'
import { useCreateRouting, useImportPreview, useRoutings } from '../api/routings'
import type {
  ImportDiff,
  ImportDiffCounts,
  ImportDiffEntry,
  ImportPreview,
  ImportPreviewRequest,
  RoutingSummary,
} from '../api/types'
import { CodeEditor } from '../components/CodeEditor'
import { DiagnosticsTable } from '../components/DiagnosticsTable'
import { ErrorAlert } from '../components/ErrorAlert'
import { useIsMobile } from '../hooks/useIsMobile'
import { errorMessage } from '../utils/errors'

interface ImportFormValues {
  entry?: string
  import_root?: string
  urls?: string[]
  layers?: { name?: string; content?: string }[]
  target_routing_id?: string
}

const stepItems = [
  { title: '导入输入' },
  { title: '解析结果' },
  { title: '配置预览' },
  { title: '确认提交' },
]

/**
 * resolveImportEntry 决定本次导入的入口：显式 entry 优先，其余 URL 都是层；
 * entry 留空时与后端一致：有粘贴 layer 时由第一个 layer 作入口，没有 layer 时把
 * 第一个 URL 作为入口，剩余 URL 作为入口之前的层，同一 URL 不会既当入口又当层
 * 被拉取两次。
 */
function resolveImportEntry(values: ImportFormValues): { entry: string; urls: string[] } {
  const entry = values.entry?.trim() ?? ''
  const urls = (values.urls ?? []).map((url) => url.trim()).filter(Boolean)
  if (entry) {
    return { entry, urls }
  }
  const hasLayer = (values.layers ?? []).some((layer) => layer?.content)
  if (hasLayer) {
    return { entry: '', urls }
  }
  return { entry: urls[0] ?? '', urls: urls.slice(1) }
}

const diffKinds = [
  { key: 'groups', label: '组' },
  { key: 'rulesets', label: '规则集' },
  { key: 'rules', label: '规则' },
  { key: 'compile_options', label: '编译选项' },
  { key: 'node_ops', label: '节点操作' },
] as const

const diffKindLabels: Record<string, string> = Object.fromEntries(
  diffKinds.map((item) => [item.key, item.label]),
)

const diffOpLabels: Record<string, { label: string; color: string }> = {
  add: { label: '新增', color: 'green' },
  remove: { label: '删除', color: 'red' },
  modify: { label: '修改', color: 'gold' },
}

/** summarizeDiff 把差异汇总成一行中文，供提交确认展示。 */
function summarizeDiff(diff: ImportDiff): string {
  const total = diff.summary.total
  if (!total) {
    return diff.changed ? '有差异' : '无差异'
  }
  const parts: string[] = []
  if (total.added) {
    parts.push(`新增 ${total.added}`)
  }
  if (total.removed) {
    parts.push(`删除 ${total.removed}`)
  }
  if (total.modified) {
    parts.push(`修改 ${total.modified}`)
  }
  if (total.reordered) {
    parts.push('顺序变化')
  }
  return parts.length ? parts.join('，') : '无差异'
}

interface ImportSummaryProps {
  preview: ImportPreview
}

function ImportSummary({ preview }: ImportSummaryProps) {
  const counts = preview.routing?.counts
  return (
    <Flex vertical gap="middle">
      <Alert
        type={preview.import_id ? 'success' : 'error'}
        showIcon
        title={preview.import_id ? 'INI 解析成功' : 'INI 导入失败'}
        description={
          preview.import_id
            ? `import_id：${preview.import_id}`
            : '服务端返回了诊断信息，修正输入后重试。'
        }
      />
      {counts ? (
        <Space wrap>
          {Object.entries(counts).map(([key, value]) => (
            <Tag key={key}>
              {key}: {value}
            </Tag>
          ))}
        </Space>
      ) : null}
      <Typography.Title level={5}>导入树 / 报告</Typography.Title>
      <CodeEditor
        value={JSON.stringify(
          { tree: preview.tree ?? null, report: preview.report ?? null },
          null,
          2,
        )}
        language="json"
        readOnly
        ariaLabel="导入树与报告"
      />
      <Typography.Title level={5}>诊断</Typography.Title>
      <DiagnosticsTable diagnostics={preview.diagnostics ?? []} />
    </Flex>
  )
}

interface ImportDiffSectionProps {
  diff: ImportDiff
  target?: RoutingSummary
}

// ImportDiffRow 为行补一个稳定 key，避免 Table 把无 key 的行当作重复 key。
interface ImportDiffRow extends ImportDiffEntry {
  rowKey: string
}

/** ImportDiffSection 展示重新导入的模型级差异摘要与行级变更。 */
function ImportDiffSection({ diff, target }: ImportDiffSectionProps) {
  const targetLabel = target?.name ?? target?.id ?? diff.target_routing_id ?? '现有 routing'
  const columns: TableProps<ImportDiffRow>['columns'] = [
    {
      title: '类型',
      dataIndex: 'kind',
      width: 110,
      render: (value: string | undefined) => (
        <Tag>{diffKindLabels[value ?? ''] ?? value ?? '—'}</Tag>
      ),
    },
    {
      title: '操作',
      dataIndex: 'op',
      width: 90,
      render: (value: string | undefined) => {
        const op = diffOpLabels[value ?? '']
        return op ? <Tag color={op.color}>{op.label}</Tag> : (value ?? '—')
      },
    },
    {
      title: '标识',
      dataIndex: 'name',
      render: (value: string | undefined) =>
        value ? (
          <Typography.Text ellipsis={{ tooltip: value }}>{value}</Typography.Text>
        ) : (
          '—'
        ),
    },
    {
      title: '变更前',
      dataIndex: 'before',
      width: 220,
      render: (value: string | undefined) =>
        value ? (
          <Typography.Text ellipsis={{ tooltip: value }} code>
            {value}
          </Typography.Text>
        ) : (
          '—'
        ),
    },
    {
      title: '变更后',
      dataIndex: 'after',
      width: 220,
      render: (value: string | undefined) =>
        value ? (
          <Typography.Text ellipsis={{ tooltip: value }} code>
            {value}
          </Typography.Text>
        ) : (
          '—'
        ),
    },
  ]

  return (
    <Flex vertical gap="middle">
      <Alert
        type={diff.changed ? 'warning' : 'success'}
        showIcon
        title={diff.changed ? '重新导入会整体替换现有 routing' : '导入结果与现有 routing 完全一致'}
        description={
          diff.changed
            ? `目标：${targetLabel}。提交后当前模型与所有手工修改都会被导入结果替换，且不保留历史版本。`
            : `目标：${targetLabel}。内容没有差异，提交仍会整体替换。`
        }
      />
      <Space wrap>
        {diffKinds.map(({ key, label }) => {
          const counts: ImportDiffCounts | undefined = diff.summary[key]
          if (!counts) {
            return null
          }
          const parts: string[] = []
          if (counts.added) {
            parts.push(`新增 ${counts.added}`)
          }
          if (counts.removed) {
            parts.push(`删除 ${counts.removed}`)
          }
          if (counts.modified) {
            parts.push(`修改 ${counts.modified}`)
          }
          if (counts.reordered) {
            parts.push('顺序变化')
          }
          if (parts.length === 0) {
            return null
          }
          return (
            <Tag key={key}>
              {label}：{parts.join(' / ')}
            </Tag>
          )
        })}
      </Space>
      <Table<ImportDiffRow>
        size="small"
        rowKey="rowKey"
        columns={columns}
        dataSource={(diff.changes ?? []).map((change, index) => ({
          ...change,
          rowKey: `${index}-${change.kind}-${change.op}-${change.name}`,
        }))}
        pagination={{ pageSize: 20, showSizeChanger: false }}
        scroll={{ x: 'max-content' }}
        locale={{ emptyText: '没有增删改；请检查“顺序变化”标记' }}
      />
    </Flex>
  )
}

/** INI 导入向导：Input → Resolve → Preview → Commit；可选择现有 routing 重新导入并整体替换。 */
export function RoutingImportPage() {
  const navigate = useNavigate()
  const isMobile = useIsMobile()
  const { message } = AntdApp.useApp()
  const routings = useRoutings()
  const importPreview = useImportPreview()
  const createRouting = useCreateRouting()
  const [form] = Form.useForm<ImportFormValues>()
  const [commitForm] = Form.useForm<{ name: string }>()
  const [fileList, setFileList] = useState<UploadFile[]>([])
  const [step, setStep] = useState(0)
  const [preview, setPreview] = useState<ImportPreview | null>(null)
  const [previewEntry, setPreviewEntry] = useState('')
  const [targetRoutingId, setTargetRoutingId] = useState('')
  const [confirmOpen, setConfirmOpen] = useState(false)

  const targetRouting = (routings.data ?? []).find((item) => item.id === targetRoutingId)
  const targetLabel = targetRouting?.name ?? targetRoutingId
  const replacing = Boolean(targetRoutingId)

  const resetPreview = () => {
    setPreview(null)
    setPreviewEntry('')
    setConfirmOpen(false)
    setStep(0)
  }

  const buildJsonRequest = async (values: ImportFormValues): Promise<ImportPreviewRequest> => {
    const layers = (values.layers ?? []).filter((layer) => layer?.content)
    const files: Record<string, string> = {}
    for (const file of fileList) {
      const raw = file.originFileObj
      if (raw) {
        files[file.name] = await raw.text()
      }
    }
    const { entry, urls } = resolveImportEntry(values)
    const request: ImportPreviewRequest = {
      entry: entry || undefined,
      import_root: values.import_root,
      urls,
      layers: layers.map((layer, index) => ({
        name: layer.name || `layer-${index + 1}`,
        content: layer.content ?? '',
      })),
      files,
    }
    if (values.target_routing_id) {
      request.target_routing_id = values.target_routing_id
    }
    return request
  }

  const buildFormRequest = (values: ImportFormValues): FormData => {
    const formData = new FormData()
    const { entry, urls } = resolveImportEntry(values)
    if (entry) {
      formData.append('entry', entry)
    }
    for (const url of urls) {
      formData.append('url', url)
    }
    if (values.target_routing_id) {
      formData.append('target_routing_id', values.target_routing_id)
    }
    for (const file of fileList) {
      const raw = file.originFileObj
      if (!raw) {
        continue
      }
      if (file.name.toLowerCase().endsWith('.zip')) {
        formData.append('zip', raw)
      } else {
        formData.append('file', raw)
      }
    }
    return formData
  }

  const handlePreview = async () => {
    let values: ImportFormValues
    try {
      values = await form.validateFields()
    } catch {
      return
    }
    const hasZip = fileList.some((file) => file.name.toLowerCase().endsWith('.zip'))
    try {
      let result: ImportPreview
      if (hasZip) {
        if ((values.layers ?? []).some((layer) => layer?.content)) {
          message.warning('zip 上传与粘贴 layer 不能混合提交，请分次导入')
          return
        }
        result = await importPreview.mutateAsync({ formData: buildFormRequest(values) })
      } else {
        const json = await buildJsonRequest(values)
        result = await importPreview.mutateAsync({ json })
      }
      setTargetRoutingId(values.target_routing_id ?? '')
      setPreview(result)
      setPreviewEntry(resolveImportEntry(values).entry)
      if (result.import_id) {
        setStep(1)
      }
    } catch {
      // 请求级错误通过 ErrorAlert 展示。
    }
  }

  const handleCommit = async () => {
    if (!preview?.import_id) {
      return
    }
    let name: string | undefined
    if (!replacing) {
      try {
        const values = await commitForm.validateFields()
        name = values.name
      } catch {
        setConfirmOpen(false)
        return
      }
    }
    try {
      const routing = await createRouting.mutateAsync({
        import_id: preview.import_id,
        ...(replacing ? { routing_id: targetRoutingId } : { name }),
      })
      setConfirmOpen(false)
      if (!routing.id) {
        message.error('服务未返回新路由 id，无法进入编辑器')
        return
      }
      message.success(
        replacing ? '导入已提交，已整体替换 routing' : '导入已提交，已创建原生 routing',
      )
      navigate(`/routing/${routing.id}`)
    } catch (error) {
      setConfirmOpen(false)
      message.error(`提交导入失败：${errorMessage(error)}`)
    }
  }

  if (isMobile) {
    return (
      <Flex vertical gap="middle">
        <Typography.Title level={4}>INI 导入</Typography.Title>
        <Alert
          type="info"
          showIcon
          title="窄屏不展示 INI 导入向导"
          description="导入涉及上传、解析树与预览确认，请在桌面端完成。"
        />
      </Flex>
    )
  }

  return (
    <Flex vertical gap="middle">
      <Flex align="center" justify="space-between" wrap gap="small">
        <Typography.Title level={4}>INI 导入</Typography.Title>
        <Button onClick={() => navigate('/routing')}>返回路由列表</Button>
      </Flex>

      <Steps current={step} items={stepItems} />

      <Card>
        {step === 0 ? (
          <Flex vertical gap="middle">
            {importPreview.isError ? (
              <ErrorAlert error={importPreview.error} title="导入预览请求失败" />
            ) : null}
            {routings.isError ? (
              <ErrorAlert
                error={routings.error}
                title="路由列表加载失败"
                onRetry={() => {
                  void routings.refetch()
                }}
              />
            ) : null}
            {preview && !preview.import_id ? (
              <Alert
                type="error"
                showIcon
                title="导入失败"
                description={<DiagnosticsTable diagnostics={preview.diagnostics ?? []} />}
              />
            ) : null}
            <Form
              form={form}
              layout="vertical"
              onValuesChange={(changed: Partial<ImportFormValues>) => {
                if ('target_routing_id' in changed) {
                  setTargetRoutingId(changed.target_routing_id ?? '')
                }
                resetPreview()
              }}
              initialValues={{ import_root: '', target_routing_id: '' }}
            >
              <Form.Item
                name="target_routing_id"
                label="目标 routing"
                tooltip="选择现有 routing 时为重新导入：预览展示 diff，提交整体替换该路由"
              >
                <Select
                  loading={routings.isPending}
                  showSearch
                  optionFilterProp="label"
                  options={[
                    { value: '', label: '新建 routing' },
                    ...(routings.data ?? [])
                      .filter((routing) => Boolean(routing.id))
                      .map((routing) => ({
                        value: routing.id as string,
                        label: `${routing.name ?? routing.id}（${routing.id}）`,
                      })),
                  ]}
                />
              </Form.Item>
              <Flex wrap gap="middle">
                <Form.Item
                  name="entry"
                  label="entrypoint"
                  tooltip="留空时取第一个导入 URL；没有 URL 时取第一个 layer"
                >
                  <Input placeholder="例如 main.ini" />
                </Form.Item>
                <Form.Item name="import_root" label="import_root" tooltip="限制本地引用的根目录">
                  <Input placeholder="例如 main" />
                </Form.Item>
              </Flex>
              <Form.Item
                name="urls"
                label="导入 URL"
                tooltip="只填 URL 也能解析：第一个 URL 作为入口，其余 URL 作为入口之前的层；受 SSRF 规则约束"
              >
                <Select
                  mode="tags"
                  placeholder="输入 URL 后回车；第一个 URL 即入口，其余为层"
                />
              </Form.Item>
              <Form.Item label="上传 INI / 片段 / zip">
                <Upload.Dragger
                  multiple
                  accept=".ini,.txt,.zip"
                  beforeUpload={() => false}
                  fileList={fileList}
                  onChange={({ fileList: next }) => {
                    setFileList(next)
                    resetPreview()
                  }}
                >
                  <Typography.Paragraph>
                    <InboxOutlined />
                  </Typography.Paragraph>
                  <Typography.Paragraph>点击或拖拽 .ini/.txt 文件；zip 走 multipart 上传</Typography.Paragraph>
                </Upload.Dragger>
              </Form.Item>
              <Form.Item label="粘贴 layer">
                <Form.List name="layers">
                  {(fields, { add, remove }) => (
                    <Flex vertical gap="small">
                      {fields.map((field) => (
                        <Flex key={field.key} vertical gap="small">
                          <Space>
                            <Form.Item name={[field.name, 'name']} noStyle>
                              <Input placeholder="layer 名称" />
                            </Form.Item>
                            <Button
                              danger
                              type="text"
                              onClick={() => {
                                remove(field.name)
                              }}
                            >
                              移除
                            </Button>
                          </Space>
                          <Form.Item name={[field.name, 'content']} noStyle>
                            <Input.TextArea rows={4} placeholder="粘贴 INI 片段内容" />
                          </Form.Item>
                        </Flex>
                      ))}
                      <Button
                        type="dashed"
                        onClick={() => {
                          add({ name: '', content: '' })
                        }}
                      >
                        添加 layer
                      </Button>
                    </Flex>
                  )}
                </Form.List>
              </Form.Item>
              <Button
                type="primary"
                loading={importPreview.isPending}
                onClick={() => {
                  void handlePreview()
                }}
              >
                解析并预览
              </Button>
            </Form>
          </Flex>
        ) : null}

        {step === 1 && preview ? (
          <Flex vertical gap="middle">
            <ImportSummary preview={preview} />
            <Space>
              <Button
                onClick={() => {
                  setStep(0)
                }}
              >
                上一步
              </Button>
              <Button
                type="primary"
                disabled={!preview.import_id}
                onClick={() => {
                  setStep(2)
                }}
              >
                下一步
              </Button>
            </Space>
          </Flex>
        ) : null}

        {step === 2 && preview ? (
          <Flex vertical gap="middle">
            {preview.diagnostics?.length ? (
              <Alert
                type="warning"
                showIcon
                title="导入诊断包含告警，请确认后再提交"
              />
            ) : null}
            <Tabs
              items={[
                ...(preview.diff
                  ? [
                      {
                        key: 'diff',
                        label: '与现有 routing 的差异',
                        children: <ImportDiffSection diff={preview.diff} target={targetRouting} />,
                      },
                    ]
                  : []),
                {
                  key: 'model',
                  label: 'routing YAML 预览',
                  children: (
                    <CodeEditor
                      value={preview.routing?.model ?? ''}
                      language="yaml"
                      readOnly
                      ariaLabel="导入预览 routing YAML"
                    />
                  ),
                },
                {
                  key: 'diagnostics',
                  label: '诊断',
                  children: <DiagnosticsTable diagnostics={preview.diagnostics ?? []} />,
                },
                {
                  key: 'report',
                  label: '导入报告',
                  children: (
                    <CodeEditor
                      value={JSON.stringify(preview.report ?? {}, null, 2)}
                      language="json"
                      readOnly
                      ariaLabel="导入报告"
                    />
                  ),
                },
              ]}
            />
            <Space>
              <Button
                onClick={() => {
                  setStep(1)
                }}
              >
                上一步
              </Button>
              <Button
                type="primary"
                disabled={!preview.import_id}
                onClick={() => {
                  setStep(3)
                }}
              >
                下一步
              </Button>
            </Space>
          </Flex>
        ) : null}

        {step === 3 && preview ? (
          <Flex vertical gap="middle">
            {replacing ? (
              <Alert
                type="warning"
                showIcon
                title="提交会整体替换现有 routing"
                description={`目标：${targetLabel}（${targetRoutingId}）。当前模型（含所有手工修改）会被导入结果完全替换，且不保留历史版本。`}
              />
            ) : (
              <Alert
                type="warning"
                showIcon
                title="提交会创建原生 routing"
                description="导入是快照；确认后保存原生 routing 与 import_meta，之后需要手工在原始 YAML 中维护。"
              />
            )}
            {replacing ? null : (
              <Form form={commitForm} layout="vertical">
                <Form.Item
                  name="name"
                  label="路由名称"
                  rules={[{ required: true, message: '请输入路由名称' }]}
                >
                  <Input placeholder="例如 ACL4SSR DIY" />
                </Form.Item>
              </Form>
            )}
            <Descriptions
              size="small"
              column={1}
              items={[
                {
                  key: 'mode',
                  label: '提交方式',
                  children: replacing ? '整体替换现有 routing' : '新建 routing',
                },
                ...(replacing
                  ? [{ key: 'target', label: '目标 routing', children: `${targetLabel}（${targetRoutingId}）` }]
                  : []),
                { key: 'import_id', label: 'import_id', children: preview.import_id ?? '—' },
                {
                  key: 'entry',
                  label: 'entry',
                  children: previewEntry || '（默认）',
                },
              ]}
            />
            <Space>
              <Button
                onClick={() => {
                  setStep(2)
                }}
              >
                上一步
              </Button>
              <Button
                type="primary"
                loading={createRouting.isPending}
                onClick={() => {
                  if (replacing) {
                    setConfirmOpen(true)
                    return
                  }
                  void handleCommit()
                }}
              >
                {replacing ? '确认整体替换' : '确认提交并创建'}
              </Button>
            </Space>
          </Flex>
        ) : null}
      </Card>

      <Modal
        open={confirmOpen}
        title="整体替换路由确认"
        okText="确认整体替换"
        cancelText="取消"
        okButtonProps={{ danger: true, loading: createRouting.isPending }}
        onOk={() => {
          void handleCommit()
        }}
        onCancel={() => {
          setConfirmOpen(false)
        }}
      >
        <Flex vertical gap="middle">
          <Alert
            type="warning"
            showIcon
            title="整体替换会丢失手工修改"
            description="导入是快照：确认后会整体替换现有 routing 的模型与 import_meta；之前对该路由的所有手工修改都会丢失，且不保留历史版本。"
          />
          <Descriptions
            size="small"
            column={1}
            items={[
              { key: 'target', label: '目标 routing', children: `${targetLabel}（${targetRoutingId}）` },
              {
                key: 'diff',
                label: '差异摘要',
                children: preview?.diff ? summarizeDiff(preview.diff) : '—',
              },
            ]}
          />
        </Flex>
      </Modal>
    </Flex>
  )
}
