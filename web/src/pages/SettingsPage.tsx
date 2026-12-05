import { useEffect, useState } from 'react'
import {
  Alert,
  App as AntdApp,
  Button,
  Card,
  Flex,
  Form,
  Input,
  InputNumber,
  Popconfirm,
  Select,
  Space,
  Switch,
  Tag,
  Typography,
} from 'antd'
import { LockOutlined, ReloadOutlined, SaveOutlined } from '@ant-design/icons'
import {
  useRotateSubscriptionToken,
  useSettings,
  useUpdateSettings,
} from '../api/settings'
import type { SettingsPatch, TokenRotation } from '../api/types'
import { ErrorAlert } from '../components/ErrorAlert'
import { LoadingBlock } from '../components/DiagnosticsTable'
import { PasswordModal } from '../layout/PasswordModal'
import { errorMessage } from '../utils/errors'

interface HeaderRow {
  key?: string
  value?: string
}

interface SettingsFormValues {
  public_base_url?: string
  default_user_agent?: string
  default_headers: HeaderRow[]
  fetch_timeout_ms?: number
  fetch_max_body_bytes?: number
  fetch_concurrency?: number
  allow_private_sources?: boolean
  github_mirror_prefix?: string
  github_mirror_targets?: string[]
  mihomo_binary?: string
  mihomo_timeout_ms?: number
  geodata_dir?: string
  session_ttl_seconds?: number
}

function toFormValues(settings: SettingsPatch): SettingsFormValues {
  return {
    public_base_url: settings.public_base_url,
    default_user_agent: settings.default_user_agent,
    default_headers: Object.entries(settings.default_headers ?? {}).map(([key, value]) => ({
      key,
      value,
    })),
    fetch_timeout_ms: settings.fetch_timeout_ms,
    fetch_max_body_bytes: settings.fetch_max_body_bytes,
    fetch_concurrency: settings.fetch_concurrency,
    allow_private_sources: settings.allow_private_sources,
    github_mirror_prefix: settings.github_mirror_prefix,
    github_mirror_targets: settings.github_mirror_targets ?? [...GITHUB_MIRROR_DEFAULT_TARGETS],
    mihomo_binary: settings.mihomo_binary,
    mihomo_timeout_ms: settings.mihomo_timeout_ms,
    geodata_dir: settings.geodata_dir,
    session_ttl_seconds: settings.session_ttl_seconds,
  }
}

function toSettingsPatch(values: SettingsFormValues): SettingsPatch {
  const headers: Record<string, string> = {}
  for (const row of values.default_headers ?? []) {
    if (row.key) {
      headers[row.key] = row.value ?? ''
    }
  }
  const patch: SettingsPatch = { default_headers: headers }
  if (values.public_base_url !== undefined) {
    patch.public_base_url = values.public_base_url
  }
  if (values.default_user_agent !== undefined) {
    patch.default_user_agent = values.default_user_agent
  }
  if (values.fetch_timeout_ms !== undefined) {
    patch.fetch_timeout_ms = values.fetch_timeout_ms
  }
  if (values.fetch_max_body_bytes !== undefined) {
    patch.fetch_max_body_bytes = values.fetch_max_body_bytes
  }
  if (values.fetch_concurrency !== undefined) {
    patch.fetch_concurrency = values.fetch_concurrency
  }
  if (values.allow_private_sources !== undefined) {
    patch.allow_private_sources = values.allow_private_sources
  }
  if (values.github_mirror_prefix !== undefined) {
    patch.github_mirror_prefix = values.github_mirror_prefix
  }
  if (values.github_mirror_targets !== undefined) {
    patch.github_mirror_targets = values.github_mirror_targets
  }
  if (values.mihomo_binary !== undefined) {
    patch.mihomo_binary = values.mihomo_binary
  }
  if (values.mihomo_timeout_ms !== undefined) {
    patch.mihomo_timeout_ms = values.mihomo_timeout_ms
  }
  if (values.geodata_dir !== undefined) {
    patch.geodata_dir = values.geodata_dir
  }
  if (values.session_ttl_seconds !== undefined) {
    patch.session_ttl_seconds = values.session_ttl_seconds
  }
  return patch
}

/** GitHub 镜像前缀：绝对 http(s) URL，不允许 query/fragment；结尾 "/" 由服务端补全。 */
function validateGitHubMirrorPrefix(_rule: unknown, value: string | undefined) {
  if (!value) {
    return Promise.resolve()
  }
  let parsed: URL
  try {
    parsed = new URL(value)
  } catch {
    return Promise.reject(new Error('请输入合法的 http/https URL'))
  }
  if (parsed.protocol !== 'http:' && parsed.protocol !== 'https:') {
    return Promise.reject(new Error('镜像前缀只允许 http/https'))
  }
  if (parsed.search || parsed.hash) {
    return Promise.reject(new Error('镜像前缀不能包含 query 或 fragment'))
  }
  return Promise.resolve()
}

/**
 * 内置 GitHub 文件镜像 host，与后端 githubmirror.DefaultTargets 保持一致：
 * 预填设置页的替换范围，并作为“恢复内置默认”的值。
 */
const GITHUB_MIRROR_DEFAULT_TARGETS = [
  'raw.githubusercontent.com',
  'gist.githubusercontent.com',
  'objects.githubusercontent.com',
  'codeload.github.com',
  'media.githubusercontent.com',
  'github.com',
]

/**
 * 镜像替换范围的单个 host：只允许小写字母、数字、点和连字符组成的 host，
 * 拒绝 scheme、路径、端口、query/fragment、空格与通配符。
 */
const GITHUB_MIRROR_HOST_PATTERN =
  /^(?=.{1,253}$)(?:[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?\.)*[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?$/i

/** 校验每个镜像 host；空列表合法（表示全部不替换）。 */
function validateGitHubMirrorTargets(_rule: unknown, value: string[] | undefined) {
  for (const target of value ?? []) {
    if (!GITHUB_MIRROR_HOST_PATTERN.test(target)) {
      return Promise.reject(
        new Error(`镜像 host 不合法：${target}；只填 host，不带 scheme/路径/端口/空格/通配符`),
      )
    }
  }
  return Promise.resolve()
}

/** 设置：公开基础 URL、默认请求头、抓取/校验参数、全局 token 轮换与管理员密码。 */
export function SettingsPage() {
  const { message } = AntdApp.useApp()
  const settings = useSettings()
  const updateSettings = useUpdateSettings()
  const rotateToken = useRotateSubscriptionToken()
  const [form] = Form.useForm<SettingsFormValues>()
  const [passwordOpen, setPasswordOpen] = useState(false)
  const [rotatedToken, setRotatedToken] = useState<TokenRotation | null>(null)

  const settingsData = settings.data

  useEffect(() => {
    if (settingsData) {
      form.setFieldsValue(toFormValues(settingsData))
    }
  }, [settingsData, form])

  const handleSave = async () => {
    let values: SettingsFormValues
    try {
      values = await form.validateFields()
    } catch {
      return
    }
    try {
      await updateSettings.mutateAsync(toSettingsPatch(values))
      message.success('设置已保存')
    } catch {
      // 错误由 ErrorAlert 展示。
    }
  }

  const handleRotate = async () => {
    try {
      const result = await rotateToken.mutateAsync()
      setRotatedToken(result)
      message.success('订阅 token 已轮换，旧 URL 立即失效')
    } catch (error) {
      message.error(`轮换订阅 token 失败：${errorMessage(error)}`)
    }
  }

  if (settings.isError) {
    return (
      <ErrorAlert
        error={settings.error}
        title="设置加载失败"
        onRetry={() => {
          void settings.refetch()
        }}
      />
    )
  }

  if (settings.isPending || !settingsData) {
    return (
      <Card>
        <LoadingBlock tip="正在加载设置" />
      </Card>
    )
  }

  return (
    <Flex vertical gap="middle">
      <Typography.Title level={4}>设置</Typography.Title>

      {updateSettings.isError ? <ErrorAlert error={updateSettings.error} title="保存设置失败" /> : null}

      <Card
        title="基础设置"
        extra={
          <Button
            type="primary"
            icon={<SaveOutlined />}
            loading={updateSettings.isPending}
            onClick={() => {
              void handleSave()
            }}
          >
            保存设置
          </Button>
        }
      >
        <Form form={form} layout="vertical">
          <Form.Item
            name="public_base_url"
            label="public_base_url"
            tooltip="订阅与 provider URL 的公开前缀，必须为 http/https 或空"
            rules={[
              {
                validator: (_rule, value: string | undefined) => {
                  if (!value) {
                    return Promise.resolve()
                  }
                  try {
                    const parsed = new URL(value)
                    if (parsed.protocol === 'http:' || parsed.protocol === 'https:') {
                      return Promise.resolve()
                    }
                  } catch {
                    return Promise.reject(new Error('请输入合法的 http/https URL'))
                  }
                  return Promise.reject(new Error('public_base_url 只允许 http/https'))
                },
              },
            ]}
          >
            <Input placeholder="https://sub.example.com" />
          </Form.Item>
          <Form.Item name="default_user_agent" label="默认 User-Agent">
            <Input placeholder="clash-verge/v2.6.0" />
          </Form.Item>
          <Form.Item label="默认请求头">
            <Form.List name="default_headers">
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
                        onClick={() => {
                          remove(field.name)
                        }}
                      >
                        移除
                      </Button>
                    </Space>
                  ))}
                  <Button
                    type="dashed"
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
            <Form.Item name="fetch_timeout_ms" label="抓取超时">
              <InputNumber min={1000} step={1000} suffix="ms" />
            </Form.Item>
            <Form.Item name="fetch_max_body_bytes" label="响应体上限">
              <InputNumber min={1024} step={1024} suffix="bytes" />
            </Form.Item>
            <Form.Item name="fetch_concurrency" label="抓取并发">
              <InputNumber min={1} max={32} />
            </Form.Item>
            <Form.Item name="session_ttl_seconds" label="会话有效期">
              <InputNumber min={300} step={3600} suffix="秒" />
            </Form.Item>
          </Flex>
          <Form.Item
            name="github_mirror_prefix"
            label="GitHub 镜像前缀"
            tooltip="留空关闭整个镜像功能（与替换范围无关）；前缀只作用于替换范围内的 GitHub 文件地址，其他 URL 完全不变。"
            extra="实际请求为「前缀 + 原始地址」，例如 https://ghproxy.example/https://raw.githubusercontent.com/...；保存时自动补全结尾 /，不允许 query 或 fragment。"
            rules={[{ validator: validateGitHubMirrorPrefix }]}
          >
            <Input placeholder="https://ghproxy.example/" allowClear />
          </Form.Item>
          <Form.Item
            name="github_mirror_targets"
            label="镜像替换范围"
            tooltip="列表内 host 的 GitHub 文件地址才走镜像；host 精确匹配，不匹配子域名。"
            extra={
              <Flex vertical gap="small">
                <Typography.Text type="secondary">
                  预填内置默认值，可删除或输入 host 后回车新增。github.com 只匹配
                  /owner/repo/(raw|blob)/... 文件路径，其他 host（含自定义 host）匹配该
                  host 的全部路径；列表为空表示全部不做替换。
                </Typography.Text>
                <Button
                  size="small"
                  onClick={() => {
                    form.setFieldValue('github_mirror_targets', [...GITHUB_MIRROR_DEFAULT_TARGETS])
                  }}
                >
                  恢复内置默认
                </Button>
              </Flex>
            }
            rules={[{ validator: validateGitHubMirrorTargets }]}
          >
            <Select
              mode="tags"
              allowClear
              placeholder="输入 host 后回车，例如 raw.githubusercontent.com"
              options={GITHUB_MIRROR_DEFAULT_TARGETS.map((host) => ({ value: host, label: host }))}
            />
          </Form.Item>
          <Flex wrap gap="middle">
            <Form.Item
              name="allow_private_sources"
              label="允许私网源/导入 URL"
              valuePropName="checked"
              tooltip="关闭时源与导入 URL 受 SSRF 防护约束"
            >
              <Switch />
            </Form.Item>
            <Form.Item name="mihomo_binary" label="mihomo 二进制路径">
              <Input placeholder="/usr/local/bin/mihomo" />
            </Form.Item>
            <Form.Item name="mihomo_timeout_ms" label="mihomo 校验超时">
              <InputNumber min={1000} step={1000} suffix="ms" />
            </Form.Item>
            <Form.Item name="geodata_dir" label="geodata 目录">
              <Input placeholder="/app/geodata" />
            </Form.Item>
          </Flex>
        </Form>
      </Card>

      <Card
        title="全局订阅 token"
        extra={
          <Popconfirm
            title="轮换订阅 token"
            description="旧 token 立即失效；所有订阅与 provider URL 都需要更新。"
            okText="确认轮换"
            cancelText="取消"
            onConfirm={() => {
              void handleRotate()
            }}
          >
            <Button icon={<ReloadOutlined />} loading={rotateToken.isPending} danger>
              轮换 token
            </Button>
          </Popconfirm>
        }
      >
        <Flex vertical gap="middle">
          <Alert
            type="warning"
            showIcon
            title="实例级单 token"
            description="轮换后所有旧订阅/provider URL 立即失效，不保留宽限期。"
          />
          {rotatedToken ? (
            <Alert
              type="success"
              showIcon
              title="新的订阅 token"
              description={
                <Typography.Text code copyable>
                  {rotatedToken.subscription_token}
                </Typography.Text>
              }
            />
          ) : null}
          <Typography.Text copyable={{ text: settingsData.subscription_token }}>
            当前 token：{settingsData.subscription_token ?? '（服务端未返回）'}
          </Typography.Text>
        </Flex>
      </Card>

      <Card
        title="管理员"
        extra={
          <Button
            icon={<LockOutlined />}
            onClick={() => {
              setPasswordOpen(true)
            }}
          >
            修改密码
          </Button>
        }
      >
        <Alert
          type="info"
          showIcon
          title="单管理员"
          description="修改密码后所有会话失效，需要重新登录。"
        />
      </Card>

      <Card title="运行数据">
        <Flex vertical gap="small">
          <Tag color="blue">数据目录与保留策略由服务端启动配置决定，管理 API 未暴露</Tag>
          <Typography.Text type="secondary">
            SQLite 保存元数据、当前配置、provider、规则集快照与抓取缓存；服务端不保存配置历史，不提供回滚。
          </Typography.Text>
        </Flex>
      </Card>

      <PasswordModal
        open={passwordOpen}
        onClose={() => {
          setPasswordOpen(false)
        }}
      />
    </Flex>
  )
}
