import type { ReactNode } from 'react'
import { useNavigate } from 'react-router'
import { Alert, Button, Card, Empty, Flex, Space, Typography } from 'antd'
import { EyeOutlined, ProfileOutlined } from '@ant-design/icons'
import { useProfiles } from '../api/profiles'
import { useAppStore } from '../store/app'
import { LoadingBlock } from './DiagnosticsTable'
import { ErrorAlert } from './ErrorAlert'

interface CurrentProfileGateProps {
  title: string
  /** 配置归属名词（DNS / GeoIP），用于无 Profile 空态文案。 */
  configLabel: string
  children: (scope: { profileId: string; profileName: string }) => ReactNode
}

/**
 * 顶层配置页的当前 Profile 门禁：解析顶部 Profile Select 的当前 Profile，
 * 加载中/加载失败/未选择/已删除分别展示真实状态；无 Profile 时不挂载子内容，
 * 因此不会请求该 Profile 的配置。就绪后把 profileId 与名称交给页面内容。
 */
export function CurrentProfileGate({ title, configLabel, children }: CurrentProfileGateProps) {
  const navigate = useNavigate()
  const profiles = useProfiles()
  const currentProfileId = useAppStore((state) => state.currentProfileId)

  if (profiles.isPending) {
    return (
      <Flex vertical gap="middle">
        <Typography.Title level={4}>{title}</Typography.Title>
        <Card title="当前 Profile">
          <LoadingBlock tip="正在加载 Profile 列表" />
        </Card>
      </Flex>
    )
  }

  if (profiles.isError) {
    return (
      <Flex vertical gap="middle">
        <Typography.Title level={4}>{title}</Typography.Title>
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
        : `尚未创建 Profile；${configLabel} 配置归属于 Profile，请先创建 Profile。`
      : `当前选中的 Profile（${currentProfileId}）不存在或已被删除，请在顶部重新选择，或到 Profiles 创建。`
    return (
      <Flex vertical gap="middle">
        <Typography.Title level={4}>{title}</Typography.Title>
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

  return <>{children({ profileId: currentProfileId, profileName: currentSummary.name || currentProfileId })}</>
}

interface MobileProfileConfigNoticeProps {
  title: string
  profileId: string
  profileName: string
  ownershipTitle: string
  ownershipDescription: string
  hiddenTitle: string
  hiddenDescription: string
}

/** 窄屏顶层配置页提示：隐藏复杂编辑器，只保留 Profile 归属与跳转入口。 */
export function MobileProfileConfigNotice({
  title,
  profileId,
  profileName,
  ownershipTitle,
  ownershipDescription,
  hiddenTitle,
  hiddenDescription,
}: MobileProfileConfigNoticeProps) {
  const navigate = useNavigate()
  return (
    <Flex vertical gap="middle">
      <Typography.Title level={4}>{title}</Typography.Title>
      <Card title={`当前 Profile：${profileName}`}>
        <Flex vertical gap="middle">
          <Alert type="info" showIcon title={ownershipTitle} description={ownershipDescription} />
          <Alert type="info" showIcon title={hiddenTitle} description={hiddenDescription} />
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
