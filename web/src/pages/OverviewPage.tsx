import { useState } from 'react'
import { useNavigate } from 'react-router'
import {
  Alert,
  App as AntdApp,
  Badge,
  Button,
  Card,
  Col,
  Descriptions,
  Empty,
  Flex,
  Row,
  Space,
  Statistic,
  Tag,
  Typography,
} from 'antd'
import {
  CopyOutlined,
  EyeOutlined,
  NodeIndexOutlined,
  ReloadOutlined,
} from '@ant-design/icons'
import { useProfiles, useProfile, useRefreshProfile } from '../api/profiles'
import { useSources } from '../api/sources'
import type { RefreshResult } from '../api/types'
import { DiagnosticsTable, LoadingBlock } from '../components/DiagnosticsTable'
import { ErrorAlert } from '../components/ErrorAlert'
import { useAppStore } from '../store/app'
import { copyToClipboard } from '../utils/clipboard'
import { errorMessage } from '../utils/errors'
import { formatDateTime } from '../utils/format'
import { profileStatusMeta, sourceStatusMeta } from '../utils/status'

/** 轻概览：四张 Card 概括当前 Profile、快捷入口、源新鲜度与生成状态，不做图表。 */
export function OverviewPage() {
  const navigate = useNavigate()
  const { message } = AntdApp.useApp()
  const profiles = useProfiles()
  const currentProfileId = useAppStore((state) => state.currentProfileId)
  const profile = useProfile(currentProfileId ?? undefined)
  const sources = useSources()
  const refresh = useRefreshProfile(currentProfileId ?? undefined)
  const [refreshResult, setRefreshResult] = useState<RefreshResult | null>(null)

  const profileData = profile.data
  const subscriptionUrl = profileData?.subscription_url
  const current = profileData?.current
  const currentMeta = profileStatusMeta(current?.status, current?.stale ?? false)

  const handleCopySubscription = async () => {
    if (!subscriptionUrl) {
      message.warning('当前 Profile 没有订阅 URL，请先在设置中配置 public_base_url')
      return
    }
    const copied = await copyToClipboard(subscriptionUrl)
    if (copied) {
      message.success('订阅 URL 已复制')
    } else {
      message.error('复制失败，请手动复制')
    }
  }

  const handleRefresh = async () => {
    setRefreshResult(null)
    try {
      const result = await refresh.mutateAsync()
      setRefreshResult(result)
      if (result.status === 'published') {
        message.success('刷新成功，当前配置已发布')
      } else if (result.status === 'stale') {
        message.warning('刷新失败，继续使用当前配置')
      } else {
        message.error('生成或校验失败，诊断信息见下方')
      }
    } catch (error) {
      message.error(errorMessage(error))
    }
  }

  const sourceList = sources.data ?? []
  const enabledCount = sourceList.filter((source) => source.enabled).length
  const unhealthySources = sourceList.filter(
    (source) => source.last_status === 'stale' || source.last_status === 'error',
  )

  return (
    <Flex vertical gap="middle">
      <Typography.Title level={4}>概览</Typography.Title>
      <Row gutter={[16, 16]}>
        <Col xs={24} xl={12}>
          <Card title="当前 Profile 与订阅">
            {profiles.isError ? (
              <ErrorAlert error={profiles.error} title="Profile 列表加载失败" />
            ) : profiles.isPending ? (
              <LoadingBlock />
            ) : !profiles.data?.length ? (
              <Empty description="尚未创建 Profile">
                <Button type="primary" onClick={() => navigate('/profiles')}>
                  创建 Profile
                </Button>
              </Empty>
            ) : !currentProfileId ? (
              <Alert type="info" showIcon title="请在顶部选择一个 Profile" />
            ) : profile.isError ? (
              <ErrorAlert error={profile.error} title="Profile 详情加载失败" />
            ) : profile.isPending || !profileData ? (
              <LoadingBlock />
            ) : (
              <Descriptions
                column={1}
                size="small"
                items={[
                  {
                    key: 'name',
                    label: 'Profile',
                    children: profileData.name ?? profileData.id ?? '—',
                  },
                  {
                    key: 'status',
                    label: '状态',
                    children: (
                      <Space size="small">
                        <Badge status={currentMeta.status} text={currentMeta.text} />
                        <Badge
                          status={profileData.enabled ? 'success' : 'default'}
                          text={profileData.enabled ? '已启用' : '已停用'}
                        />
                      </Space>
                    ),
                  },
                  {
                    key: 'generation',
                    label: '当前 generation',
                    children: current?.generation ? (
                      <Typography.Text code copyable>
                        {current.generation}
                      </Typography.Text>
                    ) : (
                      '尚未生成'
                    ),
                  },
                  {
                    key: 'updated_at',
                    label: '更新时间',
                    children: formatDateTime(current?.updated_at),
                  },
                  {
                    key: 'subscription',
                    label: '订阅 URL',
                    children: subscriptionUrl ? (
                      <Typography.Text copyable={{ text: subscriptionUrl }}>
                        {subscriptionUrl}
                      </Typography.Text>
                    ) : (
                      <Typography.Text type="secondary">
                        未返回订阅 URL（需配置 public_base_url）
                      </Typography.Text>
                    ),
                  },
                ]}
              />
            )}
          </Card>
        </Col>

        <Col xs={24} xl={12}>
          <Card title="快捷入口">
            <Flex vertical gap="middle">
              <Space wrap>
                <Button
                  icon={<ReloadOutlined />}
                  loading={refresh.isPending}
                  disabled={!currentProfileId}
                  onClick={() => {
                    void handleRefresh()
                  }}
                >
                  刷新生成
                </Button>
                <Button
                  icon={<EyeOutlined />}
                  disabled={!currentProfileId}
                  onClick={() => navigate(`/profiles/${currentProfileId ?? ''}/preview`)}
                >
                  打开预览
                </Button>
                <Button icon={<CopyOutlined />} disabled={!subscriptionUrl} onClick={() => void handleCopySubscription()}>
                  复制订阅
                </Button>
                <Button
                  icon={<NodeIndexOutlined />}
                  disabled={!profileData?.routing_id}
                  onClick={() => navigate(`/routing/${profileData?.routing_id ?? ''}`)}
                >
                  进入路由
                </Button>
              </Space>
              {refreshResult ? (
                refreshResult.status === 'published' ? (
                  <Alert
                    type="success"
                    showIcon
                    title="刷新成功，当前配置已发布"
                    description={
                      refreshResult.generation
                        ? `generation：${refreshResult.generation}`
                        : undefined
                    }
                  />
                ) : (
                  <Alert
                    type={refreshResult.status === 'stale' ? 'warning' : 'error'}
                    showIcon
                    title={
                      refreshResult.status === 'stale'
                        ? '刷新失败，继续使用当前配置'
                        : '生成或校验失败'
                    }
                    description={
                      <DiagnosticsTable diagnostics={refreshResult.diagnostics} />
                    }
                  />
                )
              ) : null}
            </Flex>
          </Card>
        </Col>

        <Col xs={24} xl={12}>
          <Card title="源新鲜度">
            {sources.isError ? (
              <ErrorAlert error={sources.error} title="源列表加载失败" />
            ) : sources.isPending ? (
              <LoadingBlock />
            ) : sourceList.length === 0 ? (
              <Empty description="尚无源">
                <Button type="primary" onClick={() => navigate('/sources')}>
                  添加源
                </Button>
              </Empty>
            ) : (
              <Flex vertical gap="middle">
                <Row gutter={16}>
                  <Col span={8}>
                    <Statistic title="源总数" value={sourceList.length} />
                  </Col>
                  <Col span={8}>
                    <Statistic title="已启用" value={enabledCount} />
                  </Col>
                  <Col span={8}>
                    <Statistic title="过期/失败" value={unhealthySources.length} />
                  </Col>
                </Row>
                {unhealthySources.length > 0 ? (
                  <Space wrap>
                    {unhealthySources.map((source) => {
                      const meta = sourceStatusMeta(source.last_status)
                      return (
                        <Badge
                          key={source.id ?? source.name}
                          status={meta.status}
                          text={`${source.name ?? source.id ?? '未命名源'}：${meta.text}`}
                        />
                      )
                    })}
                  </Space>
                ) : (
                  <Alert type="success" showIcon title="所有源最近拉取正常" />
                )}
              </Flex>
            )}
          </Card>
        </Col>

        <Col xs={24} xl={12}>
          <Card title="校验与生成状态">
            {!currentProfileId ? (
              <Alert type="info" showIcon title="请在顶部选择一个 Profile" />
            ) : profile.isError ? (
              <ErrorAlert error={profile.error} title="Profile 详情加载失败" />
            ) : profile.isPending || !profileData ? (
              <LoadingBlock />
            ) : !current ? (
              <Empty description="尚未生成当前配置">
                <Button type="primary" onClick={() => navigate(`/profiles/${currentProfileId}/preview`)}>
                  生成预览
                </Button>
              </Empty>
            ) : (
              <Flex vertical gap="middle">
                <Alert
                  type={current.stale || current.status === 'failed' ? 'warning' : 'success'}
                  showIcon
                  title={
                    current.stale
                      ? '当前配置已过期，订阅继续使用旧 generation'
                      : current.status === 'failed'
                        ? '最近一次生成失败，保留当前配置'
                        : '当前配置有效'
                  }
                  description={`最近校验时间：${formatDateTime(current.updated_at)}`}
                />
                <Space wrap>
                  <Button
                    onClick={() =>
                      navigate(`/profiles/${currentProfileId}/preview?tab=diagnostics`)
                    }
                  >
                    查看诊断（{current.diagnostics?.length ?? 0}）
                  </Button>
                  <Tag color={current.stale ? 'gold' : 'green'}>
                    {current.stale ? 'stale' : 'fresh'}
                  </Tag>
                </Space>
              </Flex>
            )}
          </Card>
        </Col>
      </Row>
    </Flex>
  )
}
