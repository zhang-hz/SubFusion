import { useEffect, useState } from 'react'
import {
  Alert,
  App as AntdApp,
  Button,
  Flex,
  Form,
  Input,
  InputNumber,
  Select,
  Space,
  Tag,
  Typography,
} from 'antd'
import { ReloadOutlined, SaveOutlined } from '@ant-design/icons'
import { useUpdateProfileBase } from '../api/profiles'
import type { ProfileBaseView } from '../api/types'
import { ErrorAlert } from './ErrorAlert'
import {
  buildGeoIPPatch,
  geoIPOverridesToForm,
  type GeoIPFormValues,
} from '../utils/profileBase'

interface ProfileGeoIPFormProps {
  profileId: string
  view: ProfileBaseView
  disabled: boolean
  dirty: boolean
  onDirtyChange: (dirty: boolean) => void
  onSaved: (view: ProfileBaseView) => void
  onDiscardRaw: () => void
}

const EMPTY_VALUES: GeoIPFormValues = {}

/**
 * GeoIP/GeoSite 子页：表单只展示 Base 覆盖值，留空即使用 mihomo 内核默认；
 * placeholder 展示默认值，保存时留空字段从 Base 删除覆盖。
 */
export function ProfileGeoIPForm({
  profileId,
  view,
  disabled,
  dirty,
  onDirtyChange,
  onSaved,
  onDiscardRaw,
}: ProfileGeoIPFormProps) {
  const { message } = AntdApp.useApp()
  const [form] = Form.useForm<GeoIPFormValues>()
  const updateBase = useUpdateProfileBase(profileId)
  const [resetRequested, setResetRequested] = useState(false)
  const defaults = view.geoip.defaults

  useEffect(() => {
    if (!dirty) {
      form.setFieldsValue(geoIPOverridesToForm(view.geoip.overrides))
    }
  }, [view.base, view.geoip.overrides, dirty, form])

  const handleSave = async () => {
    if (disabled) {
      return
    }
    let values: GeoIPFormValues
    try {
      values = await form.validateFields()
    } catch {
      return
    }
    const patch = buildGeoIPPatch(values, view, resetRequested)
    if (Object.keys(patch).length === 0) {
      setResetRequested(false)
      onDirtyChange(false)
      message.info('没有需要保存的 GeoIP 修改')
      return
    }
    try {
      const updated = await updateBase.mutateAsync({ geoip: patch })
      setResetRequested(false)
      onDirtyChange(false)
      onSaved(updated)
      message.success('GeoIP 已保存，Raw YAML 已同步')
    } catch {
      // 真实错误由 ErrorAlert 展示，表单内容保持不清空。
    }
  }

  const handleRestoreDefaults = () => {
    form.setFieldsValue(EMPTY_VALUES)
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
          description="请先保存或放弃 Raw 修改，再编辑/保存 GeoIP，避免两边状态互相覆盖。"
          action={
            <Button size="small" onClick={onDiscardRaw}>
              放弃 Raw 修改
            </Button>
          }
        />
      ) : null}
      <Alert
        type="info"
        showIcon
        title="留空使用内核默认"
        description="表单显示 Base 中的覆盖值；placeholder 为 mihomo v1.19.34 默认值。留空保存会删除 Base 覆盖并回退到内核默认。"
      />
      <Form
        form={form}
        layout="vertical"
        disabled={disabled}
        initialValues={geoIPOverridesToForm(view.geoip.overrides)}
        onValuesChange={() => {
          setResetRequested(false)
          if (!dirty) {
            onDirtyChange(true)
          }
        }}
      >
        <Flex wrap gap="middle">
          <Form.Item
            name="geodataMode"
            label="geodata-mode"
            tooltip="是否使用 geodata 模式；默认由内核构建决定（标准构建为关闭）"
          >
            <Select
              allowClear
              placeholder={`内核默认（${defaults['geodata-mode'] ? '开启 / true' : '关闭 / false'}）`}
              options={[
                { value: 'true', label: '开启（true）' },
                { value: 'false', label: '关闭（false）' },
              ]}
            />
          </Form.Item>
          <Form.Item name="geodataLoader" label="geodata-loader">
            <Select
              allowClear
              placeholder={`内核默认（${defaults['geodata-loader']}）`}
              options={[
                { value: 'memconservative', label: 'memconservative' },
                { value: 'memc', label: 'memc（memconservative 别名）' },
                { value: 'standard', label: 'standard' },
              ]}
            />
          </Form.Item>
          <Form.Item name="geoAutoUpdate" label="geo-auto-update">
            <Select
              allowClear
              placeholder={`内核默认（${defaults['geo-auto-update'] ? '开启 / true' : '关闭 / false'}）`}
              options={[
                { value: 'true', label: '开启（true）' },
                { value: 'false', label: '关闭（false）' },
              ]}
            />
          </Form.Item>
          <Form.Item
            name="geoUpdateInterval"
            label="geo-update-interval"
            tooltip="自动更新间隔，单位小时；必须为正整数"
          >
            <InputNumber
              min={1}
              precision={0}
              placeholder={`内核默认（${defaults['geo-update-interval']} 小时）`}
              suffix="小时"
            />
          </Form.Item>
        </Flex>

        <Typography.Title level={5}>geox-url</Typography.Title>
        <Typography.Text type="secondary">
          留空使用 mihomo 内核默认 URL；保存时留空字段会从 Base 移除覆盖。
        </Typography.Text>
        <Flex vertical gap="small">
          <Form.Item name="geoxGeoip" label="geox-url.geoip">
            <Input allowClear placeholder={defaults['geox-url'].geoip} />
          </Form.Item>
          <Form.Item name="geoxGeosite" label="geox-url.geosite">
            <Input allowClear placeholder={defaults['geox-url'].geosite} />
          </Form.Item>
          <Form.Item name="geoxMmdb" label="geox-url.mmdb">
            <Input allowClear placeholder={defaults['geox-url'].mmdb} />
          </Form.Item>
          <Form.Item name="geoxAsn" label="geox-url.asn">
            <Input allowClear placeholder={defaults['geox-url'].asn} />
          </Form.Item>
        </Flex>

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
            保存 GeoIP
          </Button>
          <Button
            icon={<ReloadOutlined />}
            disabled={disabled}
            onClick={handleRestoreDefaults}
          >
            恢复内核默认（清空覆盖）
          </Button>
          {dirty ? <Tag color="gold">GeoIP 有未保存修改</Tag> : null}
        </Space>
      </Form>
      {updateBase.isError ? (
        <ErrorAlert error={updateBase.error} title="保存 GeoIP 失败" />
      ) : null}
    </Flex>
  )
}
