import { useState } from 'react'
import { useNavigate, useParams } from 'react-router'
import {
  Alert,
  App as AntdApp,
  Button,
  Card,
  Descriptions,
  Empty,
  Flex,
  Form,
  Input,
  Modal,
  Result,
  Select,
  Space,
  Statistic,
  Table,
  Tabs,
  Tag,
  Typography,
  type TableProps,
} from 'antd'
import { SaveOutlined } from '@ant-design/icons'
import { useProfiles } from '../api/profiles'
import {
  useApproveRuleset,
  usePendingRulesets,
  useRejectRuleset,
  useRulesetDiff,
} from '../api/rulesets'
import { useRouting, useTestGroup, useUpdateRouting } from '../api/routings'
import type { GroupTestMember, Routing, RulesetPendingItem } from '../api/types'
import { CodeDiff } from '../components/CodeDiff'
import { CodeEditor } from '../components/CodeEditor'
import { LoadingBlock } from '../components/DiagnosticsTable'
import { ErrorAlert } from '../components/ErrorAlert'
import { useIsMobile } from '../hooks/useIsMobile'
import { useUnsavedGuard } from '../hooks/useUnsavedGuard'
import { errorMessage } from '../utils/errors'
import { formatBytes } from '../utils/format'

function PendingRulesetsSection() {
  const { message } = AntdApp.useApp()
  const isMobile = useIsMobile()
  const pending = usePendingRulesets()
  const approve = useApproveRuleset()
  const reject = useRejectRuleset()
  const [selectedId, setSelectedId] = useState<string | null>(null)
  const diff = useRulesetDiff(selectedId ?? undefined)

  const items = pending.data?.items ?? []

  const handleApprove = async () => {
    if (!selectedId) {
      return
    }
    try {
      await approve.mutateAsync(selectedId)
      message.success('规则集已批准')
      setSelectedId(null)
    } catch (error) {
      message.error(`批准失败：${errorMessage(error)}`)
    }
  }

  const handleReject = async () => {
    if (!selectedId) {
      return
    }
    try {
      await reject.mutateAsync(selectedId)
      message.success('规则集已拒绝，继续使用已批准内容')
      setSelectedId(null)
    } catch (error) {
      message.error(`拒绝失败：${errorMessage(error)}`)
    }
  }

  const columns: TableProps<RulesetPendingItem>['columns'] = [
    {
      title: '规则集',
      dataIndex: 'ruleset_id',
      render: (value: string | undefined) => (
        <Typography.Text code ellipsis>
          {value ?? '—'}
        </Typography.Text>
      ),
    },
    {
      title: 'URL',
      dataIndex: 'url',
      render: (value: string | undefined) => value ?? '—',
    },
    {
      title: '大小变化',
      key: 'bytes',
      render: (_value, record) => (
        <Space size="small">
          <Tag>{formatBytes(record.approved_bytes)}</Tag>
          <Typography.Text>→</Typography.Text>
          <Tag color="gold">{formatBytes(record.pending_bytes)}</Tag>
        </Space>
      ),
    },
    {
      title: '拉取时间',
      dataIndex: 'fetched_at',
      render: (value: string | undefined) => value ?? '—',
    },
    {
      title: '操作',
      key: 'actions',
      render: (_value, record) => (
        <Button
          size="small"
          onClick={() => {
            setSelectedId(record.ruleset_id ?? null)
          }}
          disabled={!record.ruleset_id}
        >
          查看差异
        </Button>
      ),
    },
  ]

  return (
    <Flex vertical gap="middle">
      {pending.isError ? (
        <ErrorAlert
          error={pending.error}
          title="待确认规则集加载失败"
          onRetry={() => {
            void pending.refetch()
          }}
        />
      ) : pending.isPending ? (
        <LoadingBlock />
      ) : items.length === 0 ? (
        <Alert
          type="success"
          showIcon
          title="没有待确认的规则集"
          description="生成只使用已批准内容；规则集内容变化拉取后会出现在这里。"
        />
      ) : (
        <>
          <Alert
            type="warning"
            showIcon
            title={`有 ${items.length} 个规则集等待确认`}
            description="批准前生成继续使用已批准内容；批准后下一次生成使用新内容。"
          />
          <Table<RulesetPendingItem>
            size="small"
            rowKey={(record) => record.ruleset_id ?? record.url ?? ''}
            columns={columns}
            dataSource={items}
            pagination={false}
            scroll={{ x: 'max-content' }}
            onRow={(record) => ({
              onClick: () => {
                setSelectedId(record.ruleset_id ?? null)
              },
            })}
          />
        </>
      )}

      <Modal
        title="规则集 approved / pending 差异"
        open={Boolean(selectedId)}
        centered
        destroyOnHidden
        width={isMobile ? '100%' : 1100}
        onCancel={() => {
          setSelectedId(null)
        }}
        footer={
          <Space>
            <Button onClick={() => setSelectedId(null)}>关闭</Button>
            <Button danger loading={reject.isPending} onClick={() => void handleReject()}>
              拒绝
            </Button>
            <Button type="primary" loading={approve.isPending} onClick={() => void handleApprove()}>
              批准
            </Button>
          </Space>
        }
      >
        {diff.isError ? (
          <ErrorAlert error={diff.error} title="差异加载失败" />
        ) : diff.isPending ? (
          <LoadingBlock tip="正在加载差异" />
        ) : diff.data ? (
          <Flex vertical gap="middle">
            <Descriptions
              size="small"
              column={1}
              items={[{ key: 'url', label: '规则集 URL', children: diff.data.url ?? '—' }]}
            />
            <CodeDiff diff={diff.data.unified_diff ?? ''} />
          </Flex>
        ) : (
          <Empty description="没有差异内容" />
        )}
      </Modal>
    </Flex>
  )
}

interface GroupTrialValues {
  profile_id: string
  group: string
}

function GroupTrialSection({ routingId }: { routingId: string }) {
  const profiles = useProfiles()
  const testGroup = useTestGroup(routingId)
  const [form] = Form.useForm<GroupTrialValues>()

  const handleTrial = async (values: GroupTrialValues) => {
    try {
      await testGroup.mutateAsync(values)
    } catch {
      // 错误通过下方 ErrorAlert 展示。
    }
  }

  const memberColumns: TableProps<GroupTestMember>['columns'] = [
    { title: '成员类型', dataIndex: 'kind', render: (value: string | undefined) => value ?? '—' },
    { title: '匹配值', dataIndex: 'value', render: (value: string | undefined) => value ?? '—' },
    { title: '匹配数', dataIndex: 'count', width: 100, render: (value: number | undefined) => value ?? 0 },
    {
      title: '样例节点',
      dataIndex: 'sample',
      render: (value: string[] | undefined) =>
        value?.length ? (
          <Space wrap size="small">
            {value.map((node) => (
              <Tag key={node}>{node}</Tag>
            ))}
          </Space>
        ) : (
          '—'
        ),
    },
  ]

  return (
    <Flex vertical gap="middle">
      <Alert
        type="info"
        showIcon
        title="组结构化编辑器依赖结构化 routing 契约"
        description="管理 API 当前只暴露 routing.model 文本，组的增删改在“原始 YAML”中完成；此处提供基于 profile 节点池的组匹配试算。"
      />
      <Form form={form} layout="inline" onFinish={(values) => void handleTrial(values)}>
        <Form.Item
          name="profile_id"
          label="Profile"
          rules={[{ required: true, message: '请选择 Profile' }]}
        >
          <Select
            loading={profiles.isPending}
            placeholder="用于确定源顺序与节点池"
            options={(profiles.data ?? [])
              .filter((profile) => Boolean(profile.id))
              .map((profile) => ({ value: profile.id as string, label: profile.name ?? profile.id ?? '' }))}
          />
        </Form.Item>
        <Form.Item name="group" label="组名" rules={[{ required: true, message: '请输入组名' }]}>
          <Input placeholder="例如 🇭🇰 香港节点" />
        </Form.Item>
        <Form.Item>
          <Button type="primary" htmlType="submit" loading={testGroup.isPending}>
            试算
          </Button>
        </Form.Item>
      </Form>
      {profiles.isError ? <ErrorAlert error={profiles.error} title="Profile 列表加载失败" /> : null}
      {testGroup.isError ? <ErrorAlert error={testGroup.error} title="组试算失败" /> : null}
      {testGroup.data ? (
        <Flex vertical gap="middle">
          <Space>
            <Statistic title="匹配节点数" value={testGroup.data.total ?? 0} />
            <Typography.Text type="secondary">组：{testGroup.data.group ?? '—'}</Typography.Text>
          </Space>
          <Table<GroupTestMember>
            size="small"
            rowKey={(record) => `${record.kind ?? ''}-${record.value ?? ''}`}
            columns={memberColumns}
            dataSource={testGroup.data.members ?? []}
            pagination={false}
            locale={{ emptyText: '没有成员匹配' }}
          />
        </Flex>
      ) : (
        <Empty description="输入组名并选择 Profile 后试算匹配节点数" />
      )}
    </Flex>
  )
}

function ContractGapAlert({ tab }: { tab: string }) {
  return (
    <Alert
      type="info"
      showIcon
      title={`${tab} 的结构化编辑依赖结构化 routing 契约`}
      description="管理 API 目前只暴露 routing.model 文本（OpenAPI Routing.model: string）。导入与编辑的完整内容请在“原始 YAML”中维护；此页在契约补齐前不提供结构化表单，避免与后端模型漂移。"
    />
  )
}

interface RoutingEditorContentProps {
  routingId: string
  routing: Routing
}

function RoutingEditorContent({ routingId, routing }: RoutingEditorContentProps) {
  const navigate = useNavigate()
  const { message } = AntdApp.useApp()
  const isMobile = useIsMobile()
  const updateRouting = useUpdateRouting(routingId)
  const [model, setModel] = useState(() => routing.model ?? '')
  const [savedModel, setSavedModel] = useState(() => routing.model ?? '')
  const [activeTab, setActiveTab] = useState('groups')

  const dirty = model !== savedModel

  useUnsavedGuard(dirty)

  const handleSave = async () => {
    try {
      const updated = await updateRouting.mutateAsync({ model })
      setSavedModel(updated.model ?? model)
      message.success('路由已保存')
    } catch {
      // 服务端错误通过 Header 下方 ErrorAlert 展示。
    }
  }

  return (
    <Flex vertical gap="middle">
      <Flex align="center" justify="space-between" wrap gap="small">
        <Space align="center" wrap>
          <Typography.Title level={4}>{routing.name ?? routing.id ?? '路由编辑器'}</Typography.Title>
          <Tag>组 {routing.counts?.groups ?? 0}</Tag>
          <Tag>规则集 {routing.counts?.rulesets ?? 0}</Tag>
          <Tag>规则 {routing.counts?.rules ?? 0}</Tag>
          {dirty ? <Tag color="gold">有未保存修改</Tag> : null}
        </Space>
        <Space>
          <Button onClick={() => navigate('/routing')}>返回列表</Button>
          <Button
            type="primary"
            icon={<SaveOutlined />}
            disabled={!dirty}
            loading={updateRouting.isPending}
            onClick={() => {
              void handleSave()
            }}
          >
            保存 YAML
          </Button>
        </Space>
      </Flex>

      {updateRouting.isError ? <ErrorAlert error={updateRouting.error} title="保存路由失败" /> : null}

      <Card>
        <Tabs
          activeKey={activeTab}
          onChange={(key) => {
            setActiveTab(key)
          }}
          items={[
            {
              key: 'groups',
              label: '组',
              children: <GroupTrialSection routingId={routingId} />,
            },
            {
              key: 'rulesets',
              label: '规则集',
              children: <PendingRulesetsSection />,
            },
            {
              key: 'rules',
              label: '规则',
              children: <ContractGapAlert tab="规则" />,
            },
            {
              key: 'imports',
              label: '导入',
              children: <ContractGapAlert tab="导入层" />,
            },
            {
              key: 'raw',
              label: '原始 YAML',
              children: isMobile ? (
                <Alert
                  type="info"
                  showIcon
                  title="窄屏不展示完整路由编辑器"
                  description="请在桌面端编辑原始 YAML；窄屏仅保留组试算与规则集确认。"
                />
              ) : (
                <Flex vertical gap="middle">
                  <Typography.Text type="secondary">
                    保存前由服务端校验；校验失败的诊断会显示在保存按钮下方。
                  </Typography.Text>
                  <CodeEditor
                    value={model}
                    language="yaml"
                    onChange={setModel}
                    ariaLabel="路由原始 YAML"
                  />
                </Flex>
              ),
            },
          ]}
        />
      </Card>
    </Flex>
  )
}

/** 路由编辑器：Raw YAML 编辑 + 组试算 + 规则集 pending diff；结构化 Tabs 待契约补齐。 */
export function RoutingEditorPage() {
  const { id } = useParams<{ id: string }>()
  const navigate = useNavigate()
  const routing = useRouting(id)

  if (!id) {
    return (
      <Result
        status="404"
        title="缺少路由 ID"
        extra={
          <Button type="primary" onClick={() => navigate('/routing')}>
            返回路由列表
          </Button>
        }
      />
    )
  }

  if (routing.isError) {
    return (
      <ErrorAlert
        error={routing.error}
        title="路由详情加载失败"
        onRetry={() => {
          void routing.refetch()
        }}
      />
    )
  }

  if (routing.isPending || !routing.data) {
    return <Card loading />
  }

  return <RoutingEditorContent key={id} routingId={id} routing={routing.data} />
}
