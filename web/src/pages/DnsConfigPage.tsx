import { useMemo, useState, type ReactNode } from 'react'
import { useNavigate } from 'react-router'
import {
  Alert,
  App as AntdApp,
  Button,
  Card,
  Flex,
  Space,
  Tabs,
  Tag,
  Typography,
} from 'antd'
import { EyeOutlined, SaveOutlined } from '@ant-design/icons'
import { useProfileDns, useUpdateProfileDns } from '../api/dns'
import type { DNSView } from '../api/types'
import { CurrentProfileGate, MobileProfileConfigNotice } from '../components/CurrentProfileGate'
import { LoadingBlock } from '../components/DiagnosticsTable'
import { ErrorAlert } from '../components/ErrorAlert'
import { DnsAdvancedPanel } from '../components/dns/DnsAdvancedPanel'
import { DnsGroupsPanel } from '../components/dns/DnsGroupsPanel'
import { DnsPolicyPanel } from '../components/dns/DnsPolicyPanel'
import { DnsSourcesPanel } from '../components/dns/DnsSourcesPanel'
import { useIsMobile } from '../hooks/useIsMobile'
import { useProfileSwitchGuard } from '../hooks/useProfileSwitchGuard'
import { useUnsavedGuard } from '../hooks/useUnsavedGuard'
import { profileBasePageMeta } from '../utils/profileBasePages'
import {
  DNS_SECTION_LABELS,
  buildDnsUpdate,
  draftFromView,
  serializeDnsDraft,
  validateDnsDraft,
  type DnsDraft,
  type DnsSection,
} from '../utils/dnsDraft'
import { errorDetails } from '../utils/errors'

const DNS_TITLE = profileBasePageMeta.dns.title

/** 422 诊断的 location.field 指向哪个子页：用于自动切到出错 Tab，方便直接修复。 */
function sectionForDiagnosticField(field: string | undefined): DnsSection | null {
  if (!field) {
    return null
  }
  if (field === 'advanced' || field.startsWith('advanced.')) {
    return field.startsWith('advanced.fallback-filter') ? 'policy' : 'advanced'
  }
  if (field === 'model' || field === 'model.sources' || field.startsWith('model.sources')) {
    return 'sources'
  }
  if (field === 'model.groups' || field.startsWith('model.groups')) {
    return 'groups'
  }
  if (field === 'model.policy' || field.startsWith('model.policy')) {
    return 'policy'
  }
  if (field === 'dns.fallback-filter' || field.startsWith('dns.fallback-filter')) {
    return 'policy'
  }
  return null
}

function firstErrorSection(error: unknown): DnsSection | null {
  for (const diagnostic of errorDetails(error)) {
    const field = diagnostic.location?.field
    const section = sectionForDiagnosticField(typeof field === 'string' ? field : undefined)
    if (section) {
      return section
    }
  }
  return null
}

function DnsOwnershipAlert({ profileName }: { profileName: string }) {
  return (
    <Alert
      type="info"
      showIcon
      title="这些配置归属于当前 Profile"
      description={`归属 Profile：${profileName}。DNS 源、分组、策略与高级字段保存在当前 Profile 的 DNS 模型中；顶部切换 Profile 会加载对应 Profile 的 DNS 配置，不会自动刷新已发布的当前配置。`}
    />
  )
}

interface DnsPageFrameProps {
  profileId: string
  profileName: string
  tags?: ReactNode
  saveButton?: ReactNode
  children: ReactNode
}

/** 顶层 DNS 页框架：标题、入口按钮、当前 Profile 卡片与归属说明。 */
function DnsPageFrame({ profileId, profileName, tags, saveButton, children }: DnsPageFrameProps) {
  const navigate = useNavigate()
  return (
    <Flex vertical gap="middle">
      <Flex align="center" justify="space-between" wrap gap="small">
        <Space align="center" wrap>
          <Typography.Title level={4}>{DNS_TITLE}</Typography.Title>
          {tags}
        </Space>
        <Space wrap>
          <Button onClick={() => navigate('/profiles')}>返回 Profiles</Button>
          <Button onClick={() => navigate(`/profiles/${profileId}`)}>返回 Profile 编辑</Button>
          <Button
            icon={<EyeOutlined />}
            onClick={() => navigate(`/profiles/${profileId}/preview`)}
          >
            打开预览
          </Button>
        </Space>
      </Flex>
      <Card title={`当前 Profile：${profileName}`} extra={saveButton}>
        <Flex vertical gap="middle">
          <DnsOwnershipAlert profileName={profileName} />
          {children}
        </Flex>
      </Card>
    </Flex>
  )
}

interface DnsEditorProps {
  view: DNSView
  profileId: string
  profileName: string
}

/**
 * 已加载 DNS 视图的编辑器。草稿只在此组件首次挂载时从视图初始化；保存成功后用
 * 响应重建草稿与基线，后续缓存刷新不覆盖未保存修改。
 */
function DnsEditor({ view, profileId, profileName }: DnsEditorProps) {
  const { message } = AntdApp.useApp()
  const updateDns = useUpdateProfileDns(profileId)
  const [state, setState] = useState<{ draft: DnsDraft; baseline: string }>(() => {
    const next = draftFromView(view)
    return { draft: next, baseline: serializeDnsDraft(next) }
  })
  const [activeTab, setActiveTab] = useState<DnsSection>('sources')
  const { draft, baseline } = state
  const dirty = serializeDnsDraft(draft) !== baseline
  const issues = useMemo(() => validateDnsDraft(draft), [draft])
  const saving = updateDns.isPending

  useUnsavedGuard(dirty)
  useProfileSwitchGuard(dirty, saving)

  const setDraft = (next: DnsDraft): void => {
    setState((previous) => ({ ...previous, draft: next }))
  }

  const handleSave = async (): Promise<void> => {
    if (saving) {
      return
    }
    const currentIssues = validateDnsDraft(draft)
    if (currentIssues.length > 0) {
      const first = currentIssues[0]
      if (first) {
        setActiveTab(first.section)
        message.error(
          `请先修复 ${currentIssues.length} 个校验问题（${DNS_SECTION_LABELS[first.section]}）`,
        )
      }
      return
    }
    try {
      const saved = await updateDns.mutateAsync(buildDnsUpdate(draft))
      const next = draftFromView(saved)
      setState({ draft: next, baseline: serializeDnsDraft(next) })
      message.success('DNS 已保存；Raw Base 与 Profile 已同步（当前配置未自动刷新）')
    } catch (error) {
      // 真实 422 错误/诊断由上方 ErrorAlert 展示；按诊断字段切到对应子页，草稿保持不变。
      const section = firstErrorSection(error)
      if (section) {
        setActiveTab(section)
      }
    }
  }

  const legacy = view.source === 'legacy' || view.derived
  const issuesFor = (section: DnsSection) => issues.filter((issue) => issue.section === section)

  return (
    <DnsPageFrame
      profileId={profileId}
      profileName={profileName}
      tags={
        <>
          {legacy ? (
            <Tag color="gold">来源：Base DNS 派生</Tag>
          ) : (
            <Tag color="blue">来源：DNS 模型</Tag>
          )}
          {dirty ? <Tag color="gold">有未保存修改</Tag> : null}
        </>
      }
      saveButton={
        <Button
          type="primary"
          icon={<SaveOutlined />}
          loading={saving}
          disabled={saving}
          onClick={() => {
            void handleSave()
          }}
        >
          保存 DNS
        </Button>
      }
    >
      {legacy ? (
        <Alert
          type="warning"
          showIcon
          title="当前由 Base DNS 派生；保存后切换到 DNS 模型"
          description="当前 Profile 没有 DNS 模型，下方模型由 Base 有效 DNS（模板默认叠加 Base 覆盖）派生。请先核对源、分组与策略；点击“保存 DNS”会以当前草稿落库为 DNS 模型，并移除 Base 中的 nameserver / fallback / default-nameserver / direct-nameserver / nameserver-policy，之后由 DNS 模型接管。"
        />
      ) : null}
      <Alert
        type="info"
        showIcon
        title="proxy-server-nameserver 与 proxy-server-nameserver-policy 由系统按源自动生成"
        description="这两个字段由 dnsfusion 按源自动生成，DNS 模型与高级字段都不提供编辑，Raw 写入会返回 422 BASE_MANAGED_DNS。保存 DNS 后模型接管常规 DNS 列表与策略（nameserver / fallback / default-nameserver / direct-nameserver / nameserver-policy，编译生成），Base 中这五个字段会被移除；Profile 已有 DNS 模型时，Raw Base 再写入这五个字段会返回 422 BASE_DNS_MODEL_MANAGED。"
      />
      <Alert
        type="info"
        showIcon
        title="保存不会自动刷新当前已发布配置"
        description="保存 DNS 只更新当前 Profile 的 DNS 模型与 Base，不会自动刷新 Profile 当前已发布配置；需在合并预览执行“刷新发布”或等待订阅请求重新生成后生效。"
      />
      {view.warnings.length > 0 ? (
        <Alert
          type="warning"
          showIcon
          title={`服务端提示（${view.warnings.length}）`}
          description={
            <Flex vertical gap={4}>
              {view.warnings.map((warning, index) => (
                <Typography.Text key={`${warning.code}-${index}`} type="secondary">
                  {warning.code}: {warning.message}
                  {warning.hint ? `（${warning.hint}）` : ''}
                </Typography.Text>
              ))}
            </Flex>
          }
        />
      ) : null}
      {updateDns.isError ? <ErrorAlert error={updateDns.error} title="保存 DNS 失败" /> : null}
      <Tabs
        activeKey={activeTab}
        onChange={(key) => {
          setActiveTab(key as DnsSection)
        }}
        items={[
          {
            key: 'sources',
            label: 'DNS 源',
            children: (
              <DnsSourcesPanel
                draft={draft}
                issues={issuesFor('sources')}
                disabled={saving}
                onChange={setDraft}
              />
            ),
          },
          {
            key: 'groups',
            label: 'DNS 分组',
            children: (
              <DnsGroupsPanel
                draft={draft}
                issues={issuesFor('groups')}
                disabled={saving}
                onChange={setDraft}
              />
            ),
          },
          {
            key: 'policy',
            label: 'DNS 策略',
            children: (
              <DnsPolicyPanel
                draft={draft}
                issues={issuesFor('policy')}
                disabled={saving}
                onChange={setDraft}
              />
            ),
          },
          {
            key: 'advanced',
            label: '高级',
            children: (
              <DnsAdvancedPanel
                draft={draft}
                issues={issuesFor('advanced')}
                disabled={saving}
                onChange={setDraft}
              />
            ),
          },
        ]}
      />
    </DnsPageFrame>
  )
}

function DnsConfigContent({
  profileId,
  profileName,
}: {
  profileId: string
  profileName: string
}) {
  const viewQuery = useProfileDns(profileId)
  if (viewQuery.isPending) {
    return (
      <DnsPageFrame profileId={profileId} profileName={profileName}>
        <LoadingBlock tip="正在加载 DNS 模型与高级 DNS 配置" />
      </DnsPageFrame>
    )
  }
  if (viewQuery.isError) {
    return (
      <DnsPageFrame profileId={profileId} profileName={profileName}>
        <ErrorAlert
          error={viewQuery.error}
          title="DNS 配置加载失败"
          onRetry={() => {
            void viewQuery.refetch()
          }}
        />
      </DnsPageFrame>
    )
  }
  return (
    <DnsEditor key={profileId} view={viewQuery.data} profileId={profileId} profileName={profileName} />
  )
}

/**
 * 顶层 DNS 配置页：当前 Profile 的 DNS 模型编辑器（源 / 分组 / 策略 / 高级）。
 * 模型接管常规 DNS 列表与 nameserver-policy；proxy-server DNS 仍由系统自动生成。
 */
export function DnsConfigPage() {
  const isMobile = useIsMobile()
  return (
    <CurrentProfileGate title={DNS_TITLE} configLabel="DNS">
      {({ profileId, profileName }) =>
        isMobile ? (
          <MobileProfileConfigNotice
            title={DNS_TITLE}
            profileId={profileId}
            profileName={profileName}
            ownershipTitle="这些配置归属于当前 Profile"
            ownershipDescription={`归属 Profile：${profileName}。DNS 源、分组、策略与高级字段保存在当前 Profile 的 DNS 模型中；顶部切换 Profile 会加载对应 Profile 的 DNS 配置，不会自动刷新已发布的当前配置。`}
            hiddenTitle="窄屏隐藏 DNS 编辑器"
            hiddenDescription="DNS 源、分组、策略与高级字段属于复杂配置编辑器，请在桌面端编辑；窄屏保留当前 Profile 归属与跳转入口。"
          />
        ) : (
          <DnsConfigContent profileId={profileId} profileName={profileName} />
        )
      }
    </CurrentProfileGate>
  )
}
