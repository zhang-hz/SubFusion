import { useEffect, useState, type ReactNode } from 'react'
import {
  Alert,
  Button,
  Flex,
  Popconfirm,
  Tabs,
  Typography,
} from 'antd'
import { ClearOutlined } from '@ant-design/icons'
import { useProfileBase } from '../api/profiles'
import type { ProfileBaseView } from '../api/types'
import { CodeEditor } from './CodeEditor'
import { ErrorAlert } from './ErrorAlert'
import { LoadingBlock } from './DiagnosticsTable'
import { ProfileDNSForm } from './ProfileDNSForm'
import { ProfileGeoIPForm } from './ProfileGeoIPForm'

interface ProfileBaseEditorProps {
  profileId: string
  rawBase: string
  onRawBaseChange: (value: string) => void
  /** 结构化保存成功后同步父级草稿的 base，供 Raw 页立即显示新 YAML。 */
  onBaseSaved: (rawBase: string) => void
  /** DNS/GeoIP 表单有未保存修改时通知父级，用于阻断顶部保存与离开保护。 */
  onBaseFormDirtyChange: (dirty: boolean) => void
  /** 打开时默认展示的子页；顶层 DNS / GeoIP 配置页用它直达对应子 Tab。 */
  initialTab?: BaseSubTab
  /** DNS/GeoIP 表单或 Raw 有未保存修改时通知父级，用于离开与切换 Profile 保护。 */
  onDirtyChange?: (dirty: boolean) => void
}

export type BaseSubTab = 'dns' | 'geoip' | 'raw'

/**
 * Profile Base 编辑器：DNS / GeoIP / Raw 三个子页。
 * 结构化页面与服务端 Base 状态一致；Raw 有未保存修改时禁用结构化保存，结构化
 * 表单有未保存修改时 Raw 只读，避免互相覆盖丢失。
 */
export function ProfileBaseEditor({
  profileId,
  rawBase,
  onRawBaseChange,
  onBaseSaved,
  onBaseFormDirtyChange,
  initialTab = 'dns',
  onDirtyChange,
}: ProfileBaseEditorProps) {
  const baseQuery = useProfileBase(profileId)
  const [activeTab, setActiveTab] = useState<BaseSubTab>(initialTab)
  const [dnsDirty, setDnsDirty] = useState(false)
  const [geoipDirty, setGeoipDirty] = useState(false)
  const baseFormDirty = dnsDirty || geoipDirty
  const rawDirty = baseQuery.data !== undefined && rawBase !== baseQuery.data.base
  const dirty = baseFormDirty || rawDirty

  useEffect(() => {
    onBaseFormDirtyChange(baseFormDirty)
  }, [baseFormDirty, onBaseFormDirtyChange])

  useEffect(() => {
    onDirtyChange?.(dirty)
  }, [dirty, onDirtyChange])

  useEffect(
    () => () => {
      onBaseFormDirtyChange(false)
      onDirtyChange?.(false)
    },
    [onBaseFormDirtyChange, onDirtyChange],
  )

  const handleSaved = (view: ProfileBaseView) => {
    onBaseSaved(view.base)
  }

  const discardRaw = () => {
    if (baseQuery.data) {
      onRawBaseChange(baseQuery.data.base)
    }
  }

  const renderStructured = (
    render: (view: ProfileBaseView) => ReactNode,
  ) => {
    if (baseQuery.isPending) {
      return <LoadingBlock tip="正在加载 Base 配置" />
    }
    if (baseQuery.isError) {
      return (
        <ErrorAlert
          error={baseQuery.error}
          title="Base 配置加载失败"
          onRetry={() => {
            void baseQuery.refetch()
          }}
        />
      )
    }
    if (!baseQuery.data) {
      return null
    }
    return render(baseQuery.data)
  }

  const ignoredManaged = baseQuery.data?.managed_dns.ignored ?? []

  return (
    <Flex vertical gap="middle">
      <Alert
        type="info"
        showIcon
        title="proxy-server-nameserver 与 proxy-server-nameserver-policy 由系统按源自动生成"
        description="DNS 页不提供这两个字段的编辑（只读提示）；Raw 也不能覆盖它们，保存包含它们的 Base 会返回 422 BASE_MANAGED_DNS。节点域名解析策略始终以系统生成结果为准。"
      />
      {ignoredManaged.length > 0 ? (
        <Alert
          type="warning"
          showIcon
          title="旧 Base 包含系统自动生成的 DNS 字段"
          description={`检测到 ${ignoredManaged.join('、')}。生成时会忽略这些字段；结构化保存会被 422 BASE_MANAGED_DNS 拒绝，请先在 Raw 中删除。`}
        />
      ) : null}
      <Tabs
        activeKey={activeTab}
        onChange={(key) => {
          setActiveTab(key as BaseSubTab)
        }}
        items={[
          {
            key: 'dns',
            label: 'DNS',
            children: renderStructured((view) => (
              <ProfileDNSForm
                profileId={profileId}
                view={view}
                disabled={rawDirty}
                dirty={dnsDirty}
                onDirtyChange={setDnsDirty}
                onSaved={handleSaved}
                onDiscardRaw={discardRaw}
              />
            )),
          },
          {
            key: 'geoip',
            label: 'GeoIP',
            children: renderStructured((view) => (
              <ProfileGeoIPForm
                profileId={profileId}
                view={view}
                disabled={rawDirty}
                dirty={geoipDirty}
                onDirtyChange={setGeoipDirty}
                onSaved={handleSaved}
                onDiscardRaw={discardRaw}
              />
            )),
          },
          {
            key: 'raw',
            label: 'Raw',
            children: (
              <Flex vertical gap="middle">
                {baseFormDirty ? (
                  <Alert
                    type="warning"
                    showIcon
                    title="DNS / GeoIP 有未保存修改"
                    description="Raw 暂时只读；请先在 DNS 或 GeoIP 子页保存（或恢复默认），避免结构化修改与 Raw 互相覆盖。"
                  />
                ) : null}
                {rawDirty && !baseFormDirty ? (
                  <Alert
                    type="warning"
                    showIcon
                    title="Raw 有未保存修改"
                    description="Raw 修改通过“保存 Raw”（或 Profile 编辑器顶部“保存”）写入 Profile；保存前 DNS/GeoIP 子页保持只读，避免覆盖未保存的 YAML。"
                    action={
                      <Button size="small" onClick={discardRaw}>
                        放弃 Raw 修改
                      </Button>
                    }
                  />
                ) : null}
                <Typography.Text type="secondary">
                  完整 Base YAML（其他段、注释与未知字段均保留）。保存含 dns.proxy-server-nameserver 或
                  dns.proxy-server-nameserver-policy 的 Raw 时，后端会返回 422 BASE_MANAGED_DNS
                  并保留当前文本，不会静默丢弃。
                </Typography.Text>
                <CodeEditor
                  value={rawBase}
                  language="yaml"
                  readOnly={baseFormDirty}
                  onChange={onRawBaseChange}
                  ariaLabel="Profile base YAML"
                  height="26rem"
                />
                <Flex wrap gap="small" align="center">
                  <Popconfirm
                    title="清空 Base 覆盖？"
                    description="将删除当前 Base YAML 覆盖并恢复内置模板默认；仍需点击“保存 Raw”（或 Profile 编辑器顶部“保存”）写入。"
                    okText="清空"
                    cancelText="取消"
                    disabled={baseFormDirty || rawBase === ''}
                    onConfirm={() => {
                      onRawBaseChange('')
                    }}
                  >
                    <Button
                      icon={<ClearOutlined />}
                      disabled={baseFormDirty || rawBase === ''}
                    >
                      清空 Base（恢复内置模板）
                    </Button>
                  </Popconfirm>
                  <Typography.Text type="secondary">
                    修改后点击“保存 Raw”（或 Profile 编辑器顶部“保存”）写入 Raw 与 Profile 字段。
                  </Typography.Text>
                </Flex>
              </Flex>
            ),
          },
        ]}
      />
    </Flex>
  )
}
