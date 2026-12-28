import { useState } from 'react'
import { useNavigate } from 'react-router'
import { Alert, App as AntdApp, Button, Card, Flex, Space, Tag, Typography } from 'antd'
import { EyeOutlined, SaveOutlined } from '@ant-design/icons'
import { useProfile, useUpdateProfile } from '../api/profiles'
import { CurrentProfileGate, MobileProfileConfigNotice } from '../components/CurrentProfileGate'
import { LoadingBlock } from '../components/DiagnosticsTable'
import { ErrorAlert } from '../components/ErrorAlert'
import { ProfileBaseEditor } from '../components/ProfileBaseEditor'
import { useIsMobile } from '../hooks/useIsMobile'
import { useProfileSwitchGuard } from '../hooks/useProfileSwitchGuard'
import { useUnsavedGuard } from '../hooks/useUnsavedGuard'
import { profileBasePageMeta } from '../utils/profileBasePages'
import { profileDraftToInput, profileToDraft } from '../utils/profileDraft'

const GEOIP_TITLE = profileBasePageMeta.geoip.title

function GeoIPOwnershipAlert({ profileName }: { profileName: string }) {
  return (
    <Alert
      type="info"
      showIcon
      title="这些配置归属于当前 Profile"
      description={`归属 Profile：${profileName}。GeoIP/GeoSite 配置保存在当前 Profile 的 Base 中；DNS 配置由 DNS 配置页通过 DNS 模型管理。顶部切换 Profile 会加载对应 Profile 的 Base。`}
    />
  )
}

interface GeoIPContentProps {
  profileId: string
  profileName: string
}

function GeoIPConfigContent({ profileId, profileName }: GeoIPContentProps) {
  const navigate = useNavigate()
  const { message } = AntdApp.useApp()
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
      message.error('GeoIP 有未保存修改，请先在 GeoIP 子页保存')
      return
    }
    try {
      const saved = await updateProfile.mutateAsync(
        profileDraftToInput({ ...profileToDraft(profile.data), base: currentRawBase }),
      )
      setRawBase(saved.base ?? '')
      message.success('Raw 已保存')
    } catch {
      // 422 BASE_MANAGED_DNS / BASE_DNS_MODEL_MANAGED 等真实错误由 ErrorAlert 展示，Raw 文本保持不变。
    }
  }

  return (
    <Flex vertical gap="middle">
      <Flex align="center" justify="space-between" wrap gap="small">
        <Space align="center" wrap>
          <Typography.Title level={4}>{GEOIP_TITLE}</Typography.Title>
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
          <GeoIPOwnershipAlert profileName={profileName} />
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
                initialTab="geoip"
              />
            </>
          )}
        </Flex>
      </Card>
    </Flex>
  )
}

/** 顶层 GeoIP 配置页：编辑当前 Profile 的 Base 中 GeoIP/GeoSite 字段；Raw 仍可编辑。 */
export function GeoIPConfigPage() {
  const isMobile = useIsMobile()
  return (
    <CurrentProfileGate title={GEOIP_TITLE} configLabel="GeoIP">
      {({ profileId, profileName }) =>
        isMobile ? (
          <MobileProfileConfigNotice
            title={GEOIP_TITLE}
            profileId={profileId}
            profileName={profileName}
            ownershipTitle="这些配置归属于当前 Profile"
            ownershipDescription={`归属 Profile：${profileName}。GeoIP/GeoSite 配置保存在当前 Profile 的 Base 中；DNS 配置由 DNS 配置页通过 DNS 模型管理。`}
            hiddenTitle="窄屏隐藏 GeoIP 编辑器"
            hiddenDescription="GeoIP 与 Raw 属于复杂配置编辑器，请在桌面端编辑；窄屏保留当前 Profile 归属与跳转入口。"
          />
        ) : (
          <GeoIPConfigContent key={profileId} profileId={profileId} profileName={profileName} />
        )
      }
    </CurrentProfileGate>
  )
}
