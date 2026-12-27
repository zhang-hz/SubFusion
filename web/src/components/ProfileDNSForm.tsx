import { useEffect, useState } from 'react'
import {
  Alert,
  App as AntdApp,
  Button,
  Collapse,
  Flex,
  Form,
  Input,
  Select,
  Space,
  Switch,
  Tag,
  Typography,
} from 'antd'
import {
  DeleteOutlined,
  PlusOutlined,
  ReloadOutlined,
  SaveOutlined,
} from '@ant-design/icons'
import { useUpdateProfileBase } from '../api/profiles'
import type { ProfileBaseView } from '../api/types'
import { ErrorAlert } from './ErrorAlert'
import { buildDNSPatch, dnsConfigToForm, type DNSFormValues } from '../utils/profileBase'

interface ProfileDNSFormProps {
  profileId: string
  view: ProfileBaseView
  /** Raw 有未保存修改时为 true：禁止保存 DNS，避免覆盖未保存的 YAML。 */
  disabled: boolean
  dirty: boolean
  onDirtyChange: (dirty: boolean) => void
  onSaved: (view: ProfileBaseView) => void
  onDiscardRaw: () => void
}

/**
 * DNS 子页：编辑常规 DNS 字段；系统生成的 proxy-server DNS 只读提示、不提供
 * 编辑入口。保存只提交与当前有效值不同的字段，null 用于回退模板默认。
 */
export function ProfileDNSForm({
  profileId,
  view,
  disabled,
  dirty,
  onDirtyChange,
  onSaved,
  onDiscardRaw,
}: ProfileDNSFormProps) {
  const { message } = AntdApp.useApp()
  const [form] = Form.useForm<DNSFormValues>()
  const updateBase = useUpdateProfileBase(profileId)
  const [resetRequested, setResetRequested] = useState(false)

  useEffect(() => {
    if (!dirty) {
      form.setFieldsValue(dnsConfigToForm(view.dns.effective))
    }
  }, [view.base, view.dns.effective, dirty, form])

  const handleSave = async () => {
    if (disabled) {
      return
    }
    let values: DNSFormValues
    try {
      const validated = await form.validateFields()
      // Collapse 内的字段在面板未展开时可能尚未进入 validateFields 结果；
      // 用 getFieldsValue(true) 兜底初始/已注册值，避免把未触碰字段当成空值提交。
      values = { ...(form.getFieldsValue(true) as DNSFormValues), ...validated }
    } catch {
      return
    }
    const normalized: DNSFormValues = {
      ...values,
      fakeIpFilter: values.fakeIpFilter ?? [],
      defaultNameserver: values.defaultNameserver ?? [],
      nameserver: values.nameserver ?? [],
      fallback: values.fallback ?? [],
      fallbackFilter: {
        geoip: values.fallbackFilter?.geoip ?? false,
        geoipCode: values.fallbackFilter?.geoipCode ?? '',
        ipcidr: values.fallbackFilter?.ipcidr ?? [],
        domain: values.fallbackFilter?.domain ?? [],
      },
      nameserverPolicy: values.nameserverPolicy ?? [],
    }
    const { patch, error } = buildDNSPatch(normalized, view, resetRequested)
    if (error) {
      message.error(error)
      return
    }
    if (Object.keys(patch).length === 0) {
      setResetRequested(false)
      onDirtyChange(false)
      message.info('没有需要保存的 DNS 修改')
      return
    }
    try {
      const updated = await updateBase.mutateAsync({ dns: patch })
      setResetRequested(false)
      onDirtyChange(false)
      onSaved(updated)
      message.success('DNS 已保存，Raw YAML 已同步')
    } catch {
      // 真实错误（含 BASE_MANAGED_DNS/BASE_INVALID 诊断）由下方 ErrorAlert 展示。
    }
  }

  const handleRestoreDefaults = () => {
    form.setFieldsValue(dnsConfigToForm(view.dns.defaults))
    setResetRequested(true)
    onDirtyChange(true)
  }

  return (
    <Flex vertical gap="middle">
      {disabled ? (
        <Alert
          type="warning"
          showIcon
          title="Raw 有未保存修改"
          description="请先保存或放弃 Raw 修改，再编辑/保存 DNS，避免两边状态互相覆盖。"
          action={
            <Button size="small" onClick={onDiscardRaw}>
              放弃 Raw 修改
            </Button>
          }
        />
      ) : null}
      <Form
        form={form}
        layout="vertical"
        disabled={disabled}
        initialValues={dnsConfigToForm(view.dns.effective)}
        onValuesChange={() => {
          setResetRequested(false)
          if (!dirty) {
            onDirtyChange(true)
          }
        }}
      >
        <Flex wrap gap="middle">
          <Form.Item name="enable" label="enable" valuePropName="checked">
            <Switch />
          </Form.Item>
          <Form.Item name="ipv6" label="ipv6" valuePropName="checked">
            <Switch />
          </Form.Item>
          <Form.Item name="useHosts" label="use-hosts" valuePropName="checked">
            <Switch />
          </Form.Item>
          <Form.Item name="respectRules" label="respect-rules" valuePropName="checked">
            <Switch />
          </Form.Item>
        </Flex>
        <Flex wrap gap="middle">
          <Form.Item
            name="listen"
            label="listen"
            tooltip="DNS 服务监听地址；留空不监听。例如 0.0.0.0:7874"
          >
            <Input placeholder="留空不监听，例如 0.0.0.0:7874" />
          </Form.Item>
          <Form.Item name="enhancedMode" label="enhanced-mode" tooltip="fake-ip 或 redir-host">
            <Select
              options={[
                { value: 'fake-ip', label: 'fake-ip' },
                { value: 'redir-host', label: 'redir-host' },
              ]}
            />
          </Form.Item>
          <Form.Item name="fakeIpRange" label="fake-ip-range">
            <Input placeholder="198.18.0.1/16" />
          </Form.Item>
        </Flex>
        <Form.Item
          name="nameserver"
          label="nameserver"
          tooltip="常规 DNS 服务器列表；支持 IP、udp://、tcp://、tls://、https://、quic:// 与 #标签"
        >
          <Select mode="tags" placeholder="输入 DNS 服务器后回车" />
        </Form.Item>
        <Form.Item name="defaultNameserver" label="default-nameserver">
          <Select mode="tags" placeholder="纯 IP 或 system；输入后回车" />
        </Form.Item>
        <Form.Item name="fallback" label="fallback">
          <Select mode="tags" placeholder="fallback DNS 服务器；输入后回车" />
        </Form.Item>
        <Form.Item name="fakeIpFilter" label="fake-ip-filter">
          <Select mode="tags" placeholder="fake-ip 过滤规则；输入后回车" />
        </Form.Item>

        <Collapse
          items={[
            {
              key: 'fallback-filter',
              label: 'fallback-filter（展开编辑）',
              forceRender: true,
              children: (
                <Flex wrap gap="middle">
                  <Form.Item name={['fallbackFilter', 'geoip']} label="geoip" valuePropName="checked">
                    <Switch />
                  </Form.Item>
                  <Form.Item name={['fallbackFilter', 'geoipCode']} label="geoip-code">
                    <Input placeholder="CN" />
                  </Form.Item>
                  <Form.Item name={['fallbackFilter', 'ipcidr']} label="ipcidr">
                    <Select mode="tags" placeholder="例如 240.0.0.0/4；输入后回车" />
                  </Form.Item>
                  <Form.Item name={['fallbackFilter', 'domain']} label="domain">
                    <Select mode="tags" placeholder="例如 +.example.com；输入后回车" />
                  </Form.Item>
                </Flex>
              ),
            },
          ]}
        />

        <Typography.Title level={5}>nameserver-policy</Typography.Title>
        <Typography.Text type="secondary">
          域名到 DNS 服务器列表的映射；用于常规域名解析，不影响系统生成的节点域名策略。
        </Typography.Text>
        <Form.List name="nameserverPolicy">
          {(fields, { add, remove }) => (
            <Flex vertical gap="small">
              {fields.map((field) => (
                <Flex key={field.key} wrap gap="small" align="baseline">
                  <Form.Item
                    name={[field.name, 'domain']}
                    rules={[{ required: true, message: '请输入域名 / +.suffix / geosite:code' }]}
                  >
                    <Input placeholder="域名，例如 +.example.com" aria-label="nameserver-policy 域名" />
                  </Form.Item>
                  <Form.Item
                    name={[field.name, 'servers']}
                    rules={[{ required: true, message: '请至少填写一个 DNS 服务器' }]}
                  >
                    <Select
                      mode="tags"
                      placeholder="DNS 服务器；输入后回车"
                      aria-label="nameserver-policy 服务器"
                    />
                  </Form.Item>
                  <Button
                    type="text"
                    danger
                    icon={<DeleteOutlined />}
                    aria-label="删除域名策略"
                    disabled={disabled}
                    onClick={() => {
                      remove(field.name)
                    }}
                  />
                </Flex>
              ))}
              <Button
                type="dashed"
                icon={<PlusOutlined />}
                disabled={disabled}
                onClick={() => {
                  add({ domain: '', servers: [] })
                }}
              >
                添加域名策略
              </Button>
            </Flex>
          )}
        </Form.List>

        <Space wrap>
          <Button
            type="primary"
            icon={<SaveOutlined />}
            loading={updateBase.isPending}
            disabled={disabled}
            onClick={() => {
              void handleSave()
            }}
          >
            保存 DNS
          </Button>
          <Button
            icon={<ReloadOutlined />}
            disabled={disabled}
            onClick={handleRestoreDefaults}
          >
            恢复模板默认
          </Button>
          {dirty ? <Tag color="gold">DNS 有未保存修改</Tag> : null}
        </Space>
      </Form>
      {updateBase.isError ? <ErrorAlert error={updateBase.error} title="保存 DNS 失败" /> : null}
    </Flex>
  )
}
