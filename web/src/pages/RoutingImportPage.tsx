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
  Typography,
  Upload,
  type UploadFile,
} from 'antd'
import { InboxOutlined } from '@ant-design/icons'
import { useCreateRouting, useImportPreview, useRoutings } from '../api/routings'
import type { ImportPreview, ImportPreviewRequest } from '../api/types'
import { DiagnosticsTable } from '../components/DiagnosticsTable'
import { ErrorAlert } from '../components/ErrorAlert'
import { ImportModelPreview, ImportSummary } from '../components/ImportPreview'
import { useIsMobile } from '../hooks/useIsMobile'
import { errorMessage } from '../utils/errors'
import { summarizeDiff } from '../utils/importDiff'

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

/** INI 导入向导：Input → Resolve → Preview → Commit；可选择现有 routing 重新导入并整体替换。 */
export function RoutingImportPage() {
  const navigate = useNavigate()
  const isMobile = useIsMobile()
  const { message, notification } = AntdApp.useApp()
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
      notification.success({
        title: replacing ? '导入已提交，已整体替换 routing' : '导入已提交，已创建原生 routing',
        description:
          '最终配置由 Profile 生成：到 Profiles 新建/打开 Profile 并绑定该 routing，刷新预览即可查看规则集展开后的内联 rules；系统不生成 rule-providers。',
        actions: (
          <Button
            type="primary"
            size="small"
            onClick={() => {
              navigate('/profiles')
            }}
          >
            去 Profiles 预览最终配置
          </Button>
        ),
        duration: 0,
      })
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
            <ImportModelPreview preview={preview} target={targetRouting} />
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
                description={`目标：${targetLabel}（${targetRoutingId}）。当前模型（含所有手工修改）会被导入结果完全替换，且不保留历史版本。URL 导入会保存可刷新的来源，之后可在编辑器“同步 INI”；含上传文件、zip、粘贴层或本地路径的导入是快照，不能同步。`}
              />
            ) : (
              <Alert
                type="warning"
                showIcon
                title="提交会创建原生 routing"
                description="确认后保存原生 routing 与 import_meta。URL 导入会保存可刷新的来源，之后可在路由编辑器“同步 INI”；含上传文件、zip、粘贴层或本地路径的导入是快照，不能同步，之后需要手工在原始 YAML 中维护。"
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
