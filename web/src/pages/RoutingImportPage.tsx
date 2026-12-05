import { useState } from 'react'
import { useNavigate } from 'react-router'
import {
  Alert,
  App as AntdApp,
  Button,
  Card,
  Flex,
  Form,
  Input,
  List,
  Select,
  Space,
  Steps,
  Tabs,
  Tag,
  Typography,
  Upload,
  type UploadFile,
} from 'antd'
import { InboxOutlined } from '@ant-design/icons'
import { useCreateRouting, useImportPreview } from '../api/routings'
import type { ImportPreviewRequest, ImportPreview } from '../api/types'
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
}

const stepItems = [
  { title: '导入输入' },
  { title: '解析结果' },
  { title: '配置预览' },
  { title: '确认提交' },
]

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

/** INI 导入向导：Input → Resolve → Preview → Commit；提交使用 import_id 保存原生 routing。 */
export function RoutingImportPage() {
  const navigate = useNavigate()
  const isMobile = useIsMobile()
  const { message } = AntdApp.useApp()
  const importPreview = useImportPreview()
  const createRouting = useCreateRouting()
  const [form] = Form.useForm<ImportFormValues>()
  const [commitForm] = Form.useForm<{ name: string }>()
  const [fileList, setFileList] = useState<UploadFile[]>([])
  const [step, setStep] = useState(0)
  const [preview, setPreview] = useState<ImportPreview | null>(null)

  const resetPreview = () => {
    setPreview(null)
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
    const request: ImportPreviewRequest = {
      entry: values.entry,
      import_root: values.import_root,
      urls: (values.urls ?? []).filter(Boolean),
      layers: layers.map((layer, index) => ({
        name: layer.name || `layer-${index + 1}`,
        content: layer.content ?? '',
      })),
      files,
    }
    return request
  }

  const buildFormRequest = (values: ImportFormValues): FormData => {
    const formData = new FormData()
    if (values.entry) {
      formData.append('entry', values.entry)
    }
    for (const url of values.urls ?? []) {
      if (url) {
        formData.append('url', url)
      }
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
      setPreview(result)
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
    let values: { name: string }
    try {
      values = await commitForm.validateFields()
    } catch {
      return
    }
    try {
      const created = await createRouting.mutateAsync({
        name: values.name,
        import_id: preview.import_id,
      })
      if (!created.id) {
        message.error('服务未返回新路由 id，无法进入编辑器')
        return
      }
      message.success('导入已提交，已创建原生 routing')
      navigate(`/routing/${created.id}`)
    } catch (error) {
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
              onValuesChange={resetPreview}
              initialValues={{ import_root: '' }}
            >
              <Flex wrap gap="middle">
                <Form.Item name="entry" label="entrypoint" tooltip="默认使用第一个导入文件">
                  <Input placeholder="例如 main.ini" />
                </Form.Item>
                <Form.Item name="import_root" label="import_root" tooltip="限制本地引用的根目录">
                  <Input placeholder="例如 main" />
                </Form.Item>
              </Flex>
              <Form.Item name="urls" label="导入 URL">
                <Select mode="tags" placeholder="输入 URL 后回车；受 SSRF 规则约束" />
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
            <Alert
              type="warning"
              showIcon
              title="提交会整体替换 routing"
              description="导入是快照；确认后保存原生 routing 与 import_meta，之后需要手工在原始 YAML 中维护。"
            />
            <Alert type="info" showIcon title="该导入已解析，可提交为新 routing" />
            <Form form={commitForm} layout="vertical">
              <Form.Item
                name="name"
                label="路由名称"
                rules={[{ required: true, message: '请输入路由名称' }]}
              >
                <Input placeholder="例如 ACL4SSR DIY" />
              </Form.Item>
            </Form>
            <List
              size="small"
              bordered
              dataSource={[
                `import_id：${preview.import_id ?? '—'}`,
                `entry：${form.getFieldValue('entry') ?? '（默认）'}`,
              ]}
              renderItem={(item) => <List.Item>{item}</List.Item>}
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
                  void handleCommit()
                }}
              >
                确认提交并创建
              </Button>
            </Space>
          </Flex>
        ) : null}
      </Card>
    </Flex>
  )
}
