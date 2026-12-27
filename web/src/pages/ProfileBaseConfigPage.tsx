import { useState } from 'react'
import { useNavigate } from 'react-router'
import {
  Alert,
  App as AntdApp,
  Button,
  Card,
  Empty,
  Flex,
  Space,
  Tag,
  Typography,
} from 'antd'
import { EyeOutlined, ProfileOutlined, SaveOutlined } from '@ant-design/icons'
import { useProfile, useProfiles, useUpdateProfile } from '../api/profiles'
import { LoadingBlock } from '../components/DiagnosticsTable'
import { ErrorAlert } from '../components/ErrorAlert'
import { ProfileBaseEditor } from '../components/ProfileBaseEditor'
import { useIsMobile } from '../hooks/useIsMobile'
import { useProfileSwitchGuard } from '../hooks/useProfileSwitchGuard'
import { useUnsavedGuard } from '../hooks/useUnsavedGuard'
import { useAppStore } from '../store/app'
import { profileBasePageMeta, type ProfileBasePageKind } from '../utils/profileBasePages'
import { profileDraftToInput, profileToDraft } from '../utils/profileDraft'

interface BaseConfigContentProps {
  profileId: string
  profileName: string
  kind: ProfileBasePageKind
}

function OwnershipAlert({ profileName }: { profileName: string }) {
  return (
    <Alert
      type="info"
      showIcon
      title="这些配置归属于当前 Profile"
      description={`归属 Profile：${profileName}。DNS 与 GeoIP/GeoSite 配置保存在当前 Profile 的 Base 中；顶部切换 Profile 会加载对应 Profile 的配置。源、Routing 与输出设置仍在 Profile 编辑器中维护。`}
    />
  )
}

/** 窄屏保留 Profile 归属与跳转，不渲染复杂编辑器，也不请求 Base。 */
function MobileBaseConfig({ profileId, profileName, kind }: BaseConfigContentProps) {
  const navigate = useNavigate()
  const meta = profileBasePageMeta[kind]
  return (
    <Flex vertical gap="middle">
      <Typography.Title level={4}>{meta.title}</Typography.Title>
      <Card title={`当前 Profile：${profileName}`}>
        <Flex vertical gap="middle">
          <OwnershipAlert profileName={profileName} />
          <Alert
            type="info"
            showIcon
            title="窄屏隐藏 DNS/GeoIP 编辑器"
            description="DNS、GeoIP/GeoSite 与 Raw 属于复杂配置编辑器，请在桌面端编辑；窄屏保留当前 Profile 归属与跳转入口。"
          />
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
      </Card>
    </Flex>
  )
}

function ProfileBaseConfigContent({ profileId, profileName, kind }: BaseConfigContentProps) {
  const navigate = useNavigate()
  const { message } = AntdApp.useApp()
  const meta = profileBasePageMeta[kind]
  const profile = useProfile(profileId)
  const updateProfile = useUpdateProfile(profileId)
  const [rawBase, setRawBase] = useState<string | null>(null)
  const [baseFormDirty, setBaseFormDirty] = useState(false)
  const [baseDirty, setBaseDirty] = useState(false)

  const savedBase = profile.data?.base ?? ''
  const currentRawBase = rawBase ?? savedBase
  const rawDirty = rawBase !== null && rawBase !== savedBase
  const dirty = baseDirty || rawDirty

  useUnsavedGuard(dirty)
  useProfileSwitchGuard(dirty)

  const handleSaveRaw = async () => {
    if (!profile.data || !rawDirty) {
      return
    }
    if (baseFormDirty) {
      message.error('DNS / GeoIP 有未保存修改，请先在对应子页保存或恢复默认')
      return
    }
    try {
      const saved = await updateProfile.mutateAsync(
        profileDraftToInput({ ...profileToDraft(profile.data), base: currentRawBase }),
      )
      setRawBase(saved.base ?? '')
      message.success('Raw 已保存')
    } catch {
      // 422 BASE_MANAGED_DNS 等真实错误由 ErrorAlert 展示，Raw 文本保持不变。
    }
  }

  return (
    <Flex vertical gap="middle">
      <Flex align="center" justify="space-between" wrap gap="small">
        <Space align="center" wrap>
          <Typography.Title level={4}>{meta.title}</Typography.Title>
          {dirty ? <Tag color="gold">有未保存修改</Tag> : null}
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

      <Card
        title={`当前 Profile：${profileName}`}
        extra={
          <Button
            type="primary"
            icon={<SaveOutlined />}
            loading={updateProfile.isPending}
            disabled={!rawDirty || baseFormDirty || profile.isPending}
            onClick={() => {
              void handleSaveRaw()
            }}
          >
            保存 Raw
          </Button>
        }
      >
        <Flex vertical gap="middle">
          <OwnershipAlert profileName={profileName} />
          {profile.isError ? (
            <ErrorAlert
              error={profile.error}
              title="Profile 详情加载失败"
              onRetry={() => {
                void profile.refetch()
              }}
            />
          ) : profile.isPending || !profile.data ? (
            <LoadingBlock tip="正在加载 Profile 与 Base 配置" />
          ) : (
            <>
              {updateProfile.isError ? (
                <ErrorAlert error={updateProfile.error} title="保存 Raw 失败" />
              ) : null}
              <ProfileBaseEditor
                profileId={profileId}
                rawBase={currentRawBase}
                onRawBaseChange={setRawBase}
                onBaseSaved={setRawBase}
                onBaseFormDirtyChange={setBaseFormDirty}
                onDirtyChange={setBaseDirty}
                initialTab={meta.initialTab}
              />
            </>
          )}
        </Flex>
      </Card>
    </Flex>
  )
}

/** 顶层 Base 配置页：按顶部当前 Profile 加载并复用 Profile Base 编辑器。 */
function ProfileBaseConfigPage({ kind }: { kind: ProfileBasePageKind }) {
  const navigate = useNavigate()
  const isMobile = useIsMobile()
  const currentProfileId = useAppStore((state) => state.currentProfileId)
  const profiles = useProfiles()
  const meta = profileBasePageMeta[kind]

  if (profiles.isPending) {
    return (
      <Flex vertical gap="middle">
        <Typography.Title level={4}>{meta.title}</Typography.Title>
        <Card title="当前 Profile">
          <LoadingBlock tip="正在加载 Profile 列表" />
        </Card>
      </Flex>
    )
  }

  if (profiles.isError) {
    return (
      <Flex vertical gap="middle">
        <Typography.Title level={4}>{meta.title}</Typography.Title>
        <Card title="当前 Profile">
          <ErrorAlert
            error={profiles.error}
            title="Profile 列表加载失败"
            onRetry={() => {
              void profiles.refetch()
            }}
          />
        </Card>
      </Flex>
    )
  }

  const summaries = profiles.data ?? []
  const currentSummary = currentProfileId
    ? summaries.find((profile) => profile.id === currentProfileId)
    : undefined
  if (!currentProfileId || !currentSummary) {
    const description = !currentProfileId
      ? summaries.length > 0
        ? '尚未选择 Profile；请在顶部 Profile Select 选择，或到 Profiles 创建。'
        : '尚未创建 Profile；DNS 与 GeoIP 配置归属于 Profile，请先创建 Profile。'
      : `当前选中的 Profile（${currentProfileId}）不存在或已被删除，请在顶部重新选择，或到 Profiles 创建。`
    return (
      <Flex vertical gap="middle">
        <Typography.Title level={4}>{meta.title}</Typography.Title>
        <Card title="当前 Profile">
          <Empty description={description}>
            <Button
              type="primary"
              icon={<ProfileOutlined />}
              onClick={() => {
                navigate('/profiles')
              }}
            >
              去 Profiles
            </Button>
          </Empty>
        </Card>
      </Flex>
    )
  }

  const profileName = currentSummary.name || currentProfileId
  if (isMobile) {
    return (
      <MobileBaseConfig profileId={currentProfileId} profileName={profileName} kind={kind} />
    )
  }

  return (
    <ProfileBaseConfigContent
      key={currentProfileId}
      profileId={currentProfileId}
      profileName={profileName}
      kind={kind}
    />
  )
}

/** 顶层 DNS 配置页：当前 Profile 的 Base 编辑器默认打开 DNS 子 Tab。 */
export function DnsConfigPage() {
  return <ProfileBaseConfigPage kind="dns" />
}

/** 顶层 GeoIP 配置页：当前 Profile 的 Base 编辑器默认打开 GeoIP 子 Tab。 */
export function GeoIPConfigPage() {
  return <ProfileBaseConfigPage kind="geoip" />
}
