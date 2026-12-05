import { useNavigate } from 'react-router'
import {
  Alert,
  App as AntdApp,
  Badge,
  Button,
  Card,
  Empty,
  Flex,
  List,
  QRCode,
  Space,
  Typography,
} from 'antd'
import { useMutation, useQueryClient } from '@tanstack/react-query'
import { EyeOutlined, ReloadOutlined } from '@ant-design/icons'
import { queryKeys } from '../api/keys'
import { refreshProfileRequest, useProfile, useProfiles } from '../api/profiles'
import { usePendingRulesets } from '../api/rulesets'
import type { ProfileSummary } from '../api/types'
import { LoadingBlock } from '../components/DiagnosticsTable'
import { ErrorAlert } from '../components/ErrorAlert'
import { errorMessage } from '../utils/errors'
import { profileStatusMeta } from '../utils/status'

interface SubscriptionCardProps {
  profile: ProfileSummary
  refreshing: boolean
  onRefresh: (profile: ProfileSummary) => void
}

function SubscriptionCard({ profile, refreshing, onRefresh }: SubscriptionCardProps) {
  const navigate = useNavigate()
  const detail = useProfile(profile.id)
  const meta = profileStatusMeta(profile.current?.status, profile.current?.stale ?? false)
  const subscriptionUrl = detail.data?.subscription_url

  return (
    <Card
      title={
        <Space wrap>
          <Typography.Text strong>{profile.name ?? profile.id ?? '未命名 Profile'}</Typography.Text>
          <Badge status={meta.status} text={meta.text} />
          {profile.current?.stale ? <Badge status="warning" text="stale" /> : null}
        </Space>
      }
      extra={
        <Space>
          <Button
            size="small"
            icon={<EyeOutlined />}
            onClick={() => navigate(`/profiles/${profile.id ?? ''}/preview`)}
            disabled={!profile.id}
          >
            预览
          </Button>
          <Button
            size="small"
            icon={<ReloadOutlined />}
            loading={refreshing}
            onClick={() => onRefresh(profile)}
            disabled={!profile.id}
          >
            刷新
          </Button>
        </Space>
      }
    >
      <Flex vertical gap="middle">
        {detail.isError ? (
          <ErrorAlert error={detail.error} title="Profile 详情加载失败" />
        ) : subscriptionUrl ? (
          <>
            <Typography.Text copyable={{ text: subscriptionUrl }}>
              {subscriptionUrl}
            </Typography.Text>
            <QRCode value={subscriptionUrl} size={140} />
            <Typography.Text type="secondary">
              客户端通过该 URL 拉取当前配置；规则集变化需在 UI 中确认后才会进入配置。
            </Typography.Text>
          </>
        ) : detail.isPending ? (
          <LoadingBlock tip="正在读取订阅 URL" />
        ) : (
          <Alert
            type="info"
            showIcon
            title="没有订阅 URL"
            description="需要先配置 public_base_url，服务端才会返回订阅 URL。"
          />
        )}
      </Flex>
    </Card>
  )
}

/** 订阅页：每个 Profile 的订阅 URL、二维码、stale/pending 提示与刷新/预览入口。 */
export function SubscriptionsPage() {
  const navigate = useNavigate()
  const { message } = AntdApp.useApp()
  const queryClient = useQueryClient()
  const profiles = useProfiles()
  const pending = usePendingRulesets()
  const refresh = useMutation({
    mutationFn: refreshProfileRequest,
    onSuccess: () => {
      void queryClient.invalidateQueries({ queryKey: queryKeys.profiles })
    },
  })

  const pendingCount = pending.data?.items?.length ?? 0

  const handleRefresh = async (profile: ProfileSummary) => {
    if (!profile.id) {
      return
    }
    try {
      const result = await refresh.mutateAsync(profile.id)
      if (result.status === 'published') {
        message.success('刷新成功，当前配置已发布')
      } else {
        message.warning(
          result.status === 'stale' ? '刷新失败，继续使用当前配置' : '生成或校验失败',
        )
      }
    } catch (error) {
      message.error(`刷新失败：${errorMessage(error)}`)
    }
  }

  return (
    <Flex vertical gap="middle">
      <Typography.Title level={4}>订阅</Typography.Title>

      {pending.isError ? (
        <ErrorAlert error={pending.error} title="待确认规则集加载失败" />
      ) : pendingCount > 0 ? (
        <Alert
          type="warning"
          showIcon
          title={`有 ${pendingCount} 个规则集待确认`}
          description="生成只使用已批准规则集；请到路由编辑器的规则集页查看差异并批准。"
        />
      ) : null}

      {profiles.isError ? (
        <ErrorAlert
          error={profiles.error}
          title="Profile 列表加载失败"
          onRetry={() => {
            void profiles.refetch()
          }}
        />
      ) : profiles.isPending ? (
        <LoadingBlock />
      ) : !profiles.data?.length ? (
        <Card>
          <Empty description="尚无 Profile，创建后才能生成订阅 URL">
            <Button type="primary" onClick={() => navigate('/profiles')}>
              创建 Profile
            </Button>
          </Empty>
        </Card>
      ) : (
        <List
          grid={{ gutter: 16, xs: 1, sm: 1, md: 2, lg: 2, xl: 3 }}
          dataSource={profiles.data}
          renderItem={(profile) => (
            <List.Item>
              <SubscriptionCard
                profile={profile}
                refreshing={refresh.isPending && refresh.variables === profile.id}
                onRefresh={handleRefresh}
              />
            </List.Item>
          )}
        />
      )}

      <Alert
        type="info"
        showIcon
        title="全局订阅 token 轮换在设置页执行"
        description="轮换后所有订阅与 provider URL 立即失效，不保留宽限期。"
      />
    </Flex>
  )
}
