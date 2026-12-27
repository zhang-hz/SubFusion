import { useEffect, useRef, useState } from 'react'
import { useNavigate, useParams, useSearchParams } from 'react-router'
import {
  Alert,
  App as AntdApp,
  Button,
  Card,
  Descriptions,
  Empty,
  Flex,
  Modal,
  Result,
  Select,
  Space,
  Statistic,
  Table,
  Tabs,
  Tag,
  Tooltip,
  Typography,
  type TableProps,
} from 'antd'
import { SaveOutlined, SyncOutlined } from '@ant-design/icons'
import { useProfiles } from '../api/profiles'
import {
  useApproveRuleset,
  usePendingRulesets,
  useRejectRuleset,
  useRulesetDiff,
} from '../api/rulesets'
import {
  useCreateRouting,
  useRefreshRouting,
  useRouting,
  useTestGroup,
  useUpdateRouting,
} from '../api/routings'
import type {
  GroupTestMember,
  GroupTestResult,
  Routing,
  RoutingCompileOptions,
  RoutingGroup,
  RoutingRuleset,
  RulesetPendingItem,
} from '../api/types'
import { CodeDiff } from '../components/CodeDiff'
import { CodeEditor } from '../components/CodeEditor'
import { LoadingBlock } from '../components/DiagnosticsTable'
import { ErrorAlert } from '../components/ErrorAlert'
import { GroupMemberTags, RulesetSourceText } from '../components/RoutingSummary'
import {
  RoutingSourceAlert,
  RoutingSyncModal,
} from '../components/RoutingSync'
import {
  groupTypeLabels,
  rulesetFormatLabels,
  rulesetKindColors,
  rulesetKindLabels,
} from '../utils/routingLabels'
import { useIsMobile } from '../hooks/useIsMobile'
import { useUnsavedGuard } from '../hooks/useUnsavedGuard'
import { errorMessage } from '../utils/errors'
import { formatBytes } from '../utils/format'
import { syncUnavailableReason } from '../utils/routingSync'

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
      <Typography.Title level={5}>待确认规则集</Typography.Title>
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

/** groupParamText 汇总组的连接参数；select 组没有参数时返回空数组。 */
function groupParamTags(group: RoutingGroup): string[] {
  const tags: string[] = []
  if (group.interval) {
    tags.push(`interval ${group.interval}s`)
  }
  if (group.timeout) {
    tags.push(`timeout ${group.timeout}ms`)
  }
  if (group.tolerance) {
    tags.push(`tolerance ${group.tolerance}`)
  }
  if (group.strategy) {
    tags.push(`strategy ${group.strategy}`)
  }
  if (group.hash_key) {
    tags.push(`hash-key ${group.hash_key}`)
  }
  return tags
}

/** GroupParams 渲染组的探测 URL 与连接参数；没有参数时展示占位符。 */
function GroupParams({ group }: { group: RoutingGroup }) {
  const tags = groupParamTags(group)
  if (!group.url && tags.length === 0) {
    return <>—</>
  }
  return (
    <Space wrap size="small">
      {group.url ? (
        <Typography.Text type="secondary" copyable>
          {group.url}
        </Typography.Text>
      ) : null}
      {tags.map((tag) => (
        <Tag key={tag}>{tag}</Tag>
      ))}
    </Space>
  )
}

const memberColumns: TableProps<GroupTestMember & { key: string }>['columns'] = [
  {
    title: '成员类型',
    dataIndex: 'kind',
    width: 120,
    render: (value: string | undefined) => <Tag>{value ?? '—'}</Tag>,
  },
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

/** GroupMatchDetails 是组匹配 Modal 的主体：总数、成员明细与完整节点列表。 */
function GroupMatchDetails({ result }: { result: GroupTestResult }) {
  const nodes = result.nodes ?? []
  const nodeRows = nodes.map((name, index) => ({ key: `${index}-${name}`, index, name }))
  const memberRows = (result.members ?? []).map((member, index) => ({
    key: `${index}-${member.kind ?? ''}-${member.value ?? ''}`,
    ...member,
  }))
  return (
    <Flex vertical gap="middle">
      <Space wrap size="large">
        <Statistic title="匹配节点数" value={result.total ?? 0} />
        <Statistic title="成员数" value={result.members?.length ?? 0} />
        <Statistic title="节点列表" value={nodes.length} />
      </Space>
      <Typography.Title level={5}>成员明细</Typography.Title>
      <Table<GroupTestMember & { key: string }>
        size="small"
        rowKey="key"
        columns={memberColumns}
        dataSource={memberRows}
        pagination={false}
        scroll={{ x: 'max-content' }}
        locale={{ emptyText: '没有成员匹配' }}
      />
      <Typography.Title level={5}>匹配节点（{nodes.length}）</Typography.Title>
      {nodes.length === 0 ? (
        <Empty description="该组没有匹配任何节点" />
      ) : (
        <Table<{ key: string; index: number; name: string }>
          size="small"
          rowKey="key"
          columns={[
            {
              title: '序号',
              dataIndex: 'index',
              width: 70,
              render: (value: number | undefined) => (value ?? 0) + 1,
            },
            { title: '节点名', dataIndex: 'name' },
          ]}
          dataSource={nodeRows}
          pagination={{ pageSize: 20, showSizeChanger: false, showTotal: (total) => `共 ${total} 个节点` }}
          scroll={{ y: 320, x: 'max-content' }}
          locale={{ emptyText: '没有匹配节点' }}
        />
      )}
    </Flex>
  )
}

interface GroupsSectionProps {
  routingId: string
  groups: RoutingGroup[]
}

/** GroupsSection 展示策略组声明，并按所选 Profile 的节点池试算每组的匹配节点。 */
function GroupsSection({ routingId, groups }: GroupsSectionProps) {
  const navigate = useNavigate()
  const isMobile = useIsMobile()
  const profiles = useProfiles()
  const testGroup = useTestGroup(routingId)
  const [profileId, setProfileId] = useState<string | undefined>(undefined)
  const [matchGroup, setMatchGroup] = useState<string | null>(null)

  const profileOptions = (profiles.data ?? [])
    .filter((profile) => Boolean(profile.id))
    .map((profile) => ({ value: profile.id as string, label: profile.name ?? profile.id ?? '' }))
  const hasProfiles = profileOptions.length > 0

  const openMatch = (group: RoutingGroup) => {
    if (!profileId || !group.name) {
      return
    }
    setMatchGroup(group.name)
    testGroup.mutate({ profile_id: profileId, group: group.name })
  }

  const closeMatch = () => {
    setMatchGroup(null)
    testGroup.reset()
  }

  const columns: TableProps<RoutingGroup>['columns'] = [
    { title: '序号', key: 'order', width: 70, render: (_value, _record, index) => index + 1 },
    {
      title: '组名',
      dataIndex: 'name',
      render: (value: string | undefined) => <Typography.Text strong>{value ?? '—'}</Typography.Text>,
    },
    {
      title: '类型',
      dataIndex: 'type',
      width: 120,
      render: (value: string | undefined) => <Tag>{groupTypeLabels[value ?? ''] ?? value ?? '—'}</Tag>,
    },
    {
      title: '成员选择器',
      dataIndex: 'members',
      render: (members: RoutingGroup['members'] | undefined) => <GroupMemberTags members={members} />,
    },
    {
      title: '参数',
      key: 'params',
      render: (_value, record) => <GroupParams group={record} />,
    },
    {
      title: '操作',
      key: 'actions',
      width: 160,
      fixed: 'right',
      render: (_value, record) => (
        <Button
          size="small"
          disabled={!profileId}
          aria-label={`查看 ${record.name ?? ''} 的匹配节点`}
          onClick={() => {
            openMatch(record)
          }}
        >
          查看匹配节点
        </Button>
      ),
    },
  ]

  return (
    <Flex vertical gap="middle">
      {profiles.isError ? (
        <ErrorAlert
          error={profiles.error}
          title="Profile 列表加载失败"
          onRetry={() => {
            void profiles.refetch()
          }}
        />
      ) : null}
      {!profiles.isPending && !hasProfiles ? (
        <Alert
          type="warning"
          showIcon
          title="还没有 Profile，无法预演组匹配"
          description="组匹配预览需要 Profile 的节点池（源顺序与节点处理）。请先创建 Profile 并绑定源，再回到这里查看每组实际匹配的节点。"
          action={
            <Button
              size="small"
              onClick={() => {
                navigate('/profiles')
              }}
            >
              去创建 Profile
            </Button>
          }
        />
      ) : (
        <Flex align="center" wrap gap="small">
          <Typography.Text>节点池 Profile</Typography.Text>
          <Select
            placeholder="选择用于节点匹配试算的 Profile"
            loading={profiles.isPending}
            value={profileId}
            allowClear
            showSearch
            optionFilterProp="label"
            options={profileOptions}
            onChange={(value: string | undefined) => {
              setProfileId(value)
              testGroup.reset()
            }}
          />
          <Typography.Text type="secondary">试算按该 Profile 的源顺序与节点池展开，不生成完整配置。</Typography.Text>
        </Flex>
      )}
      {hasProfiles && !profileId ? (
        <Alert
          type="info"
          showIcon
          title="选择 Profile 后可查看每组的实际匹配节点"
          description="每行“查看匹配节点”会按该 Profile 的节点池真实展开组，结果只用于确认，不写入任何配置。"
        />
      ) : null}
      <Table<RoutingGroup>
        size="small"
        rowKey={(record) => record.name ?? ''}
        columns={columns}
        dataSource={groups}
        pagination={{ pageSize: 15, showSizeChanger: false }}
        scroll={{ x: 'max-content' }}
        locale={{ emptyText: '没有策略组' }}
      />
      <Modal
        title={`组匹配：${matchGroup ?? ''}`}
        open={Boolean(matchGroup)}
        centered
        destroyOnHidden
        width={isMobile ? '100%' : 900}
        onCancel={closeMatch}
        footer={<Button onClick={closeMatch}>关闭</Button>}
      >
        {testGroup.isPending ? (
          <LoadingBlock tip="正在按 Profile 节点池展开组" />
        ) : testGroup.isError ? (
          <ErrorAlert error={testGroup.error} title="组匹配失败" />
        ) : testGroup.data ? (
          <GroupMatchDetails result={testGroup.data} />
        ) : null}
      </Modal>
    </Flex>
  )
}

interface RulesetsSectionProps {
  rulesets: RoutingRuleset[]
}

/** RulesetsSection 展示规则集声明；展开后的最终 rules 只在 Profile 生成时产生。 */
function RulesetsSection({ rulesets }: RulesetsSectionProps) {
  const rulesetRows = rulesets.map((ruleset, index) => ({
    key: `${index}-${ruleset.kind ?? ''}-${ruleset.group ?? ''}`,
    ...ruleset,
  }))
  const columns: TableProps<RoutingRuleset & { key: string }>['columns'] = [
    { title: '序号', key: 'order', width: 70, render: (_value, _record, index) => index + 1 },
    {
      title: '目标组',
      dataIndex: 'group',
      render: (value: string | undefined) => <Tag color="geekblue">{value ?? '—'}</Tag>,
    },
    {
      title: '类型',
      dataIndex: 'kind',
      width: 130,
      render: (value: string | undefined) => (
        <Tag color={rulesetKindColors[value ?? ''] ?? 'default'}>
          {rulesetKindLabels[value ?? ''] ?? value ?? '—'}
        </Tag>
      ),
    },
    {
      title: '标识',
      key: 'source',
      render: (_value, record) => <RulesetSourceText ruleset={record} />,
    },
    {
      title: '格式',
      dataIndex: 'format',
      width: 120,
      render: (value: string | undefined) => (value ? (rulesetFormatLabels[value] ?? value) : '—'),
    },
    {
      title: 'interval',
      dataIndex: 'interval',
      width: 100,
      render: (value: number | undefined) => (value ? `${value}s` : '—'),
    },
  ]

  const hasInline = rulesets.some((ruleset) => (ruleset.inline?.length ?? 0) > 0)

  return (
    <Flex vertical gap="middle">
      <Alert
        type="info"
        showIcon
        title="规则集在生成最终配置时展开为内联 rules"
        description="路由中间模型保留规则集来源（URL/GEOSITE/GEOIP/内联）以便确认目标组；生成 Profile 或订阅时按已批准内容展开为内联 rules，不生成 rule-providers。最终 rules 以 Profile 预览为准，本页不展示展开结果。"
      />
      <Table<RoutingRuleset & { key: string }>
        size="small"
        rowKey="key"
        columns={columns}
        dataSource={rulesetRows}
        pagination={{ pageSize: 15, showSizeChanger: false }}
        scroll={{ x: 'max-content' }}
        locale={{ emptyText: '没有规则集' }}
        expandable={
          hasInline
            ? {
                rowExpandable: (record) => Boolean(record.inline?.length),
                expandedRowRender: (record) => (
                  <Flex vertical gap="small">
                    {(record.inline ?? []).map((rule, index) => (
                      <Typography.Text key={`${rule}-${index}`} code>
                        {rule}
                      </Typography.Text>
                    ))}
                  </Flex>
                ),
              }
            : undefined
        }
      />
      <PendingRulesetsSection />
    </Flex>
  )
}

// RuleRow 是显式规则表格的行：序号、原始规则、类型与目标组。
interface RuleRow {
  key: string
  index: number
  rule: string
  type: string
  target: string
}

/** ruleParts 从 mihomo 规则字符串中拆出类型与目标组；目标组是最后一段。 */
function ruleParts(rule: string): { type: string; target: string } {
  const fields = rule.split(',')
  const type = (fields[0] ?? '').trim().toUpperCase()
  const target = fields.length > 1 ? (fields[fields.length - 1] ?? '').trim() : ''
  return { type, target: target || '—' }
}

interface RulesSectionProps {
  rules: string[]
  compileOptions: RoutingCompileOptions | undefined
}

/** RulesSection 展示显式规则的顺序、类型与目标组，并说明 MATCH 的位置约束。 */
function RulesSection({ rules, compileOptions }: RulesSectionProps) {
  const rows: RuleRow[] = rules.map((rule, index) => ({
    key: `${index}-${rule}`,
    index,
    rule,
    ...ruleParts(rule),
  }))

  const columns: TableProps<RuleRow>['columns'] = [
    {
      title: '序号',
      dataIndex: 'index',
      width: 70,
      render: (value: number | undefined) => (value ?? 0) + 1,
    },
    {
      title: '类型',
      dataIndex: 'type',
      width: 130,
      render: (value: string | undefined) =>
        value === 'MATCH' ? <Tag color="gold">MATCH</Tag> : <Tag>{value || '—'}</Tag>,
    },
    {
      title: '规则',
      dataIndex: 'rule',
      render: (value: string | undefined) => (
        <Typography.Text code ellipsis={{ tooltip: value }}>
          {value ?? '—'}
        </Typography.Text>
      ),
    },
    {
      title: '目标',
      dataIndex: 'target',
      width: 180,
      render: (value: string | undefined) => <Tag color="geekblue">{value ?? '—'}</Tag>,
    },
  ]

  return (
    <Flex vertical gap="middle">
      <Alert
        type="info"
        showIcon
        title="显式规则按顺序输出，MATCH 唯一且最后"
        description="规则集在 Profile 生成时按已批准内容内联到显式规则附近；最终 mihomo 配置的 rules 以 Profile 预览为准，本页只展示路由模型的显式规则。"
      />
      {compileOptions ? (
        <Descriptions
          size="small"
          column={{ xs: 1, md: 2 }}
          items={[
            {
              key: 'enable_rules',
              label: 'enable_rules',
              children: compileOptions.enable_rules ? (
                <Tag color="green">启用</Tag>
              ) : (
                <Tag color="gold">关闭（最终配置不输出规则集与显式规则）</Tag>
              ),
            },
            {
              key: 'overwrite_base_rules',
              label: 'overwrite_base_rules',
              children: compileOptions.overwrite_base_rules ? (
                <Tag>覆盖 base 规则</Tag>
              ) : (
                <Tag>保留 base 规则（插入到 MATCH 之前）</Tag>
              ),
            },
          ]}
        />
      ) : null}
      <Table<RuleRow>
        size="small"
        rowKey="key"
        columns={columns}
        dataSource={rows}
        pagination={{ pageSize: 20, showSizeChanger: false }}
        scroll={{ x: 'max-content' }}
        locale={{ emptyText: '没有显式规则' }}
      />
    </Flex>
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
  const [searchParams, setSearchParams] = useSearchParams()
  const updateRouting = useUpdateRouting(routingId)
  const refreshSync = useRefreshRouting(routingId)
  const createRouting = useCreateRouting()
  const [model, setModel] = useState(() => routing.model ?? '')
  const [savedModel, setSavedModel] = useState(() => routing.model ?? '')
  const [activeTab, setActiveTab] = useState('groups')
  const autoSyncRequested = searchParams.get('sync') === '1'
  const [syncOpen, setSyncOpen] = useState(
    () => autoSyncRequested && routing.import_source?.refreshable === true,
  )
  const [syncCommitError, setSyncCommitError] = useState<unknown>(null)
  const autoSyncRef = useRef(false)

  const dirty = model !== savedModel
  const syncAvailable = routing.import_source?.refreshable === true

  useUnsavedGuard(dirty)

  const clearSyncParam = () => {
    if (searchParams.get('sync')) {
      setSearchParams({}, { replace: true })
    }
  }

  const openSync = () => {
    setSyncCommitError(null)
    createRouting.reset()
    refreshSync.reset()
    setSyncOpen(true)
    refreshSync.mutate()
  }

  const closeSync = () => {
    setSyncOpen(false)
    setSyncCommitError(null)
    createRouting.reset()
    refreshSync.reset()
    clearSyncParam()
  }

  // 路由列表的“同步 INI”入口通过 ?sync=1 打开编辑器并自动触发一次同步预览；
  // 弹窗初始打开状态由 query 直接初始化，effect 只发起请求，避免级联渲染。
  useEffect(() => {
    if (autoSyncRef.current || !autoSyncRequested) {
      return
    }
    autoSyncRef.current = true
    if (routing.import_source?.refreshable) {
      refreshSync.mutate()
    }
  }, [autoSyncRequested, routing.import_source?.refreshable, refreshSync])

  const handleSyncRetry = () => {
    setSyncCommitError(null)
    createRouting.reset()
    refreshSync.reset()
    refreshSync.mutate()
  }

  const handleSyncConfirm = async () => {
    const importID = refreshSync.data?.import_id
    if (!importID) {
      return
    }
    setSyncCommitError(null)
    try {
      const updated = await createRouting.mutateAsync({
        import_id: importID,
        routing_id: routingId,
      })
      setModel(updated.model ?? '')
      setSavedModel(updated.model ?? '')
      setSyncOpen(false)
      clearSyncParam()
      message.success('已从 INI 来源同步并整体替换 routing')
    } catch (error) {
      // 保留弹窗并展示真实错误；失败时当前 routing 未被修改。
      setSyncCommitError(error)
    }
  }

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
          <Tooltip title={syncUnavailableReason(routing)}>
            <span>
              <Button
                icon={<SyncOutlined />}
                disabled={!syncAvailable}
                onClick={openSync}
              >
                同步 INI
              </Button>
            </span>
          </Tooltip>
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

      <RoutingSourceAlert routing={routing} />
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
              label: '策略组',
              children: <GroupsSection routingId={routingId} groups={routing.groups ?? []} />,
            },
            {
              key: 'rulesets',
              label: '规则集',
              children: <RulesetsSection rulesets={routing.rulesets ?? []} />,
            },
            {
              key: 'rules',
              label: '规则',
              children: <RulesSection rules={routing.rules ?? []} compileOptions={routing.compile_options} />,
            },
            {
              key: 'raw',
              label: '原始 YAML',
              children: isMobile ? (
                <Alert
                  type="info"
                  showIcon
                  title="窄屏不展示完整路由编辑器"
                  description="请在桌面端编辑原始 YAML；窄屏仅保留组匹配试算与规则集确认。"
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
      <RoutingSyncModal
        open={syncOpen}
        routing={routing}
        isMobile={isMobile}
        preview={refreshSync.data}
        loading={refreshSync.isPending}
        error={refreshSync.isError ? refreshSync.error : null}
        commitError={syncCommitError}
        confirming={createRouting.isPending}
        onRetry={handleSyncRetry}
        onClose={closeSync}
        onConfirm={() => {
          void handleSyncConfirm()
        }}
      />
    </Flex>
  )
}

/** 路由编辑器：结构化策略组/规则集/规则 + 按 Profile 节点池的组匹配预览 + Raw YAML。 */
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
