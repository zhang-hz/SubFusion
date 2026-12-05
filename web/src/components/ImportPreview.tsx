import type { ReactNode } from 'react'
import {
  Alert,
  Descriptions,
  Empty,
  Flex,
  Space,
  Table,
  Tabs,
  Tag,
  Tree,
  Typography,
  type TableProps,
  type TreeDataNode,
} from 'antd'
import type {
  ImportDiff,
  ImportDiffCounts,
  ImportDiffEntry,
  ImportPreview,
  ImportPreviewGroup,
  ImportPreviewRule,
  ImportPreviewRuleset,
  ImportReportDuplicate,
  ImportTree,
  RoutingSummary,
} from '../api/types'
import { CodeEditor } from './CodeEditor'
import { DiagnosticsTable } from './DiagnosticsTable'
import { diffKindLabels, diffKinds, diffOpLabels } from '../utils/importDiff'

const treeKindLabels: Record<string, string> = {
  entry: '入口',
  layer: '层',
  fragment: '片段',
  document: '文档',
}

const treeKindColors: Record<string, string> = {
  entry: 'blue',
  layer: 'geekblue',
  fragment: 'purple',
  document: 'default',
}

const groupTypeLabels: Record<string, string> = {
  select: '手动选择',
  'url-test': '自动测速',
  fallback: '故障转移',
  'load-balance': '负载均衡',
}

const memberKindLabels: Record<string, string> = {
  all: '全部节点',
  match: '匹配',
  ref: '引用',
  literal: '内置代理',
  group_id: '源序号',
  insert_group_id: '插入组',
  source_group: '源分组',
  node_type: '节点类型',
  port: '端口',
  server: '服务器',
}

const rulesetKindLabels: Record<string, string> = {
  url: 'URL 规则集',
  geosite: 'GEOSITE',
  geoip: 'GEOIP',
  inline: '内联规则',
}

const rulesetKindColors: Record<string, string> = {
  url: 'blue',
  geosite: 'purple',
  geoip: 'cyan',
  inline: 'green',
}

const rulesetFormatLabels: Record<string, string> = {
  auto: '自动识别',
  classical: 'classical',
  domain: 'domain',
  ipcidr: 'ipcidr',
}

/** importCounts 返回导入模型的三项计数，缺省按 0 处理。 */
function importCounts(preview: ImportPreview) {
  return preview.routing?.counts ?? { groups: 0, rulesets: 0, rules: 0 }
}

/** treeTitle 渲染一个导入层节点：类型、引用、条目数与告警标记。 */
function treeTitle(node: ImportTree): ReactNode {
  const kind = node.kind ?? 'document'
  return (
    <Space size="small" wrap>
      <Tag color={treeKindColors[kind] ?? 'default'}>{treeKindLabels[kind] ?? kind}</Tag>
      <Typography.Text copyable ellipsis>
        {node.ref || node.source || '未知来源'}
      </Typography.Text>
      {node.source ? <Tag>{node.source}</Tag> : null}
      {node.items ? <Tag>{node.items} 项</Tag> : null}
      {node.hash ? (
        <Typography.Text type="secondary" code>
          {node.hash.slice(0, 12)}
        </Typography.Text>
      ) : null}
      {node.warnings?.length ? <Tag color="gold">{node.warnings.length} 告警</Tag> : null}
    </Space>
  )
}

/** importTreeData 把 ImportTree 递归转换成 AntD Tree 数据，键用路径保证稳定。 */
function importTreeData(node: ImportTree, path: string): TreeDataNode {
  const children = node.children ?? []
  return {
    key: path,
    title: treeTitle(node),
    children: children.map((child, index) => importTreeData(child, `${path}-${index}`)),
  }
}

/** ImportTreeView 以 AntD Tree 展示导入层与引用层级，不展示原始 JSON。 */
function ImportTreeView({ tree }: { tree: ImportTree | undefined }) {
  if (!tree) {
    return <Empty description="没有导入层级信息" />
  }
  return <Tree defaultExpandAll selectable={false} treeData={[importTreeData(tree, '0')]} />
}

/** unsupportedAlert 提示被忽略的不支持语法；它们不会进入路由模型。 */
function UnsupportedAlert({ preview }: { preview: ImportPreview }) {
  const unsupported = preview.report?.unsupported ?? []
  if (unsupported.length === 0) {
    return null
  }
  return (
    <Alert
      type="warning"
      showIcon
      title={`${unsupported.length} 项 INI 语法未被支持，已忽略`}
      description="这些键或段落不会进入路由模型；明细见下方诊断表（INI013）。"
    />
  )
}

/** DuplicateTable 列出重复定义；最后一个定义生效，但每一处都会被报告。 */
function DuplicateTable({ duplicates }: { duplicates: ImportReportDuplicate[] }) {
  const columns: TableProps<ImportReportDuplicate>['columns'] = [
    {
      title: '类型',
      dataIndex: 'kind',
      width: 110,
      render: (value: string | undefined) => <Tag>{value ?? '—'}</Tag>,
    },
    { title: '名称', dataIndex: 'name', render: (value: string | undefined) => value ?? '—' },
    {
      title: '位置',
      dataIndex: 'location',
      render: (_value, record) =>
        record.location ? JSON.stringify(record.location) : '—',
    },
  ]
  return (
    <Table<ImportReportDuplicate>
      size="small"
      rowKey={(record) => `${record.kind}-${record.name}-${JSON.stringify(record.location ?? {})}`}
      columns={columns}
      dataSource={duplicates}
      pagination={{ pageSize: 10, showSizeChanger: false }}
      locale={{ emptyText: '没有重复定义' }}
    />
  )
}

/** ImportDiagnostics 汇总未支持语法、诊断与重复定义，供解析结果与预览页复用。 */
function ImportDiagnostics({ preview }: { preview: ImportPreview }) {
  const diagnostics = preview.diagnostics ?? []
  const duplicates = preview.report?.duplicates ?? []
  return (
    <Flex vertical gap="middle">
      <UnsupportedAlert preview={preview} />
      <DiagnosticsTable diagnostics={diagnostics} />
      {duplicates.length > 0 ? (
        <Flex vertical gap="small">
          <Typography.Title level={5}>重复定义（{duplicates.length}）</Typography.Title>
          <DuplicateTable duplicates={duplicates} />
        </Flex>
      ) : null}
    </Flex>
  )
}

interface ImportSummaryProps {
  preview: ImportPreview
}

/**
 * ImportSummary 展示解析结果：导入树、计数与诊断。这里只描述中间模型与导入
 * 元数据，不展示原始 tree/report JSON。
 */
export function ImportSummary({ preview }: ImportSummaryProps) {
  const counts = importCounts(preview)
  const diagnostics = preview.diagnostics ?? []
  return (
    <Flex vertical gap="middle">
      <Alert
        type={preview.import_id ? 'success' : 'error'}
        showIcon
        title={preview.import_id ? 'INI 解析成功' : 'INI 导入失败'}
        description={
          preview.import_id
            ? '已解析为路由中间模型；提交前请确认组、规则集与规则。'
            : '服务端返回了诊断信息，修正输入后重试。'
        }
      />
      {preview.import_id ? (
        <Descriptions
          size="small"
          column={{ xs: 1, md: 2 }}
          items={[
            {
              key: 'import_id',
              label: 'import_id',
              children: <Typography.Text code>{preview.import_id}</Typography.Text>,
            },
            {
              key: 'entry',
              label: '入口',
              children: preview.tree?.ref ?? '—',
            },
            {
              key: 'groups',
              label: '策略组',
              children: <Typography.Text>{counts.groups}</Typography.Text>,
            },
            {
              key: 'rulesets',
              label: '规则集',
              children: <Typography.Text>{counts.rulesets}</Typography.Text>,
            },
            {
              key: 'rules',
              label: '显式规则',
              children: <Typography.Text>{counts.rules}</Typography.Text>,
            },
            {
              key: 'diagnostics',
              label: '诊断',
              children: (
                <Typography.Text>
                  {diagnostics.length} 条
                  {preview.report?.unsupported?.length
                    ? `，其中不支持语法 ${preview.report.unsupported.length} 项`
                    : ''}
                </Typography.Text>
              ),
            },
          ]}
        />
      ) : null}
      <Typography.Title level={5}>导入树</Typography.Title>
      <ImportTreeView tree={preview.tree} />
      <Typography.Title level={5}>诊断（{diagnostics.length}）</Typography.Title>
      <ImportDiagnostics preview={preview} />
    </Flex>
  )
}

/** groupColumns 渲染策略组：名称、类型与展开前的成员选择器。 */
const groupColumns: TableProps<ImportPreviewGroup>['columns'] = [
  { title: '序号', key: 'order', width: 70, render: (_value, _record, index) => index + 1 },
  { title: '组名', dataIndex: 'name', render: (value: string | undefined) => value ?? '—' },
  {
    title: '类型',
    dataIndex: 'type',
    width: 120,
    render: (value: string | undefined) => <Tag>{groupTypeLabels[value ?? ''] ?? value ?? '—'}</Tag>,
  },
  {
    title: '成员选择器',
    dataIndex: 'members',
    render: (members: ImportPreviewGroup['members'] | undefined) =>
      members?.length ? (
        <Space wrap size="small">
          {members.map((member, index) => (
            <Tag key={`${member.kind}-${member.value}-${index}`}>
              {memberKindLabels[member.kind] ?? member.kind}：{member.value}
            </Tag>
          ))}
        </Space>
      ) : (
        '—'
      ),
  },
]

/** rulesetSource 渲染规则集来源：URL、GEOSITE/GEOIP 编码或内联条数。 */
function rulesetSource(ruleset: ImportPreviewRuleset): ReactNode {
  switch (ruleset.kind) {
    case 'url':
      return (
        <Typography.Text copyable ellipsis>
          {ruleset.url ?? '—'}
        </Typography.Text>
      )
    case 'geosite':
      return <Typography.Text code>{ruleset.geosite ?? '—'}</Typography.Text>
    case 'geoip':
      return <Typography.Text code>{ruleset.geoip ?? '—'}</Typography.Text>
    default:
      return <Typography.Text>{ruleset.items} 条内联规则</Typography.Text>
  }
}

/** rulesetColumns 渲染规则集：目标组、来源类型、来源与格式。 */
const rulesetColumns: TableProps<ImportPreviewRuleset>['columns'] = [
  { title: '序号', key: 'order', width: 70, render: (_value, _record, index) => index + 1 },
  {
    title: '目标组',
    dataIndex: 'group',
    render: (value: string | undefined) => <Tag color="geekblue">{value ?? '—'}</Tag>,
  },
  {
    title: '来源类型',
    dataIndex: 'kind',
    width: 130,
    render: (value: string | undefined) => (
      <Tag color={rulesetKindColors[value ?? ''] ?? 'default'}>
        {rulesetKindLabels[value ?? ''] ?? value ?? '—'}
      </Tag>
    ),
  },
  { title: '来源', dataIndex: 'url', render: (_value, record) => rulesetSource(record) },
  {
    title: '格式',
    dataIndex: 'format',
    width: 120,
    render: (value: string | undefined) => (value ? (rulesetFormatLabels[value] ?? value) : '—'),
  },
]

/** ruleColumns 渲染显式规则；规则集展开后的规则只存在于最终配置。 */
const ruleColumns: TableProps<ImportPreviewRule>['columns'] = [
  { title: '序号', key: 'order', width: 70, render: (_value, _record, index) => index + 1 },
  {
    title: '类型',
    dataIndex: 'type',
    width: 130,
    render: (value: string | undefined) =>
      value === 'MATCH' ? <Tag color="gold">{value}</Tag> : <Tag>{value ?? '—'}</Tag>,
  },
  {
    title: '规则',
    dataIndex: 'rule',
    render: (value: string | undefined) => (
      <Typography.Text code ellipsis>
        {value ?? '—'}
      </Typography.Text>
    ),
  },
]

// ImportDiffRow 为行补一个稳定 key，避免 Table 把无 key 的行当作重复 key。
interface ImportDiffRow extends ImportDiffEntry {
  rowKey: string
}

/** ImportDiffSection 展示重新导入的模型级差异摘要与行级变更。 */
export function ImportDiffSection({ diff, target }: { diff: ImportDiff; target?: RoutingSummary }) {
  const targetLabel = target?.name ?? target?.id ?? diff.target_routing_id ?? '现有 routing'
  const columns: TableProps<ImportDiffRow>['columns'] = [
    {
      title: '类型',
      dataIndex: 'kind',
      width: 110,
      render: (value: string | undefined) => (
        <Tag>{diffKindLabels[value ?? ''] ?? value ?? '—'}</Tag>
      ),
    },
    {
      title: '操作',
      dataIndex: 'op',
      width: 90,
      render: (value: string | undefined) => {
        const op = diffOpLabels[value ?? '']
        return op ? <Tag color={op.color}>{op.label}</Tag> : (value ?? '—')
      },
    },
    {
      title: '标识',
      dataIndex: 'name',
      render: (value: string | undefined) =>
        value ? (
          <Typography.Text ellipsis={{ tooltip: value }}>{value}</Typography.Text>
        ) : (
          '—'
        ),
    },
    {
      title: '变更前',
      dataIndex: 'before',
      width: 220,
      render: (value: string | undefined) =>
        value ? (
          <Typography.Text ellipsis={{ tooltip: value }} code>
            {value}
          </Typography.Text>
        ) : (
          '—'
        ),
    },
    {
      title: '变更后',
      dataIndex: 'after',
      width: 220,
      render: (value: string | undefined) =>
        value ? (
          <Typography.Text ellipsis={{ tooltip: value }} code>
            {value}
          </Typography.Text>
        ) : (
          '—'
        ),
    },
  ]

  return (
    <Flex vertical gap="middle">
      <Alert
        type={diff.changed ? 'warning' : 'success'}
        showIcon
        title={diff.changed ? '重新导入会整体替换现有 routing' : '导入结果与现有 routing 完全一致'}
        description={
          diff.changed
            ? `目标：${targetLabel}。提交后当前模型与所有手工修改都会被导入结果替换，且不保留历史版本。`
            : `目标：${targetLabel}。内容没有差异，提交仍会整体替换。`
        }
      />
      <Space wrap>
        {diffKinds.map(({ key, label }) => {
          const counts: ImportDiffCounts | undefined = diff.summary[key]
          if (!counts) {
            return null
          }
          const parts: string[] = []
          if (counts.added) {
            parts.push(`新增 ${counts.added}`)
          }
          if (counts.removed) {
            parts.push(`删除 ${counts.removed}`)
          }
          if (counts.modified) {
            parts.push(`修改 ${counts.modified}`)
          }
          if (counts.reordered) {
            parts.push('顺序变化')
          }
          if (parts.length === 0) {
            return null
          }
          return (
            <Tag key={key}>
              {label}：{parts.join(' / ')}
            </Tag>
          )
        })}
      </Space>
      <Table<ImportDiffRow>
        size="small"
        rowKey="rowKey"
        columns={columns}
        dataSource={(diff.changes ?? []).map((change, index) => ({
          ...change,
          rowKey: `${index}-${change.kind}-${change.op}-${change.name}`,
        }))}
        pagination={{ pageSize: 20, showSizeChanger: false }}
        scroll={{ x: 'max-content' }}
        locale={{ emptyText: '没有增删改；请检查“顺序变化”标记' }}
      />
    </Flex>
  )
}

/** ExpansionNotice 说明路由模型保留规则集 URL 是中间模型行为，并指向最终配置入口。 */
function ExpansionNotice() {
  return (
    <Alert
      type="info"
      showIcon
      title="规则集在最终配置生成时展开为内联 rules"
      description={
        <Flex vertical gap="small">
          <Typography.Text>
            当前是路由中间模型：规则集以 URL、GEOSITE、GEOIP 或内联形式保留，便于确认来源与目标组。
            这些 URL 不是可路由规则，也不会出现在最终 mihomo 配置里。
          </Typography.Text>
          <Typography.Text>
            提交后到 Profile 绑定该 routing 并刷新预览（或请求订阅时），系统按已批准内容把规则集展开为
            内联 rules，不生成 rule-providers，最终配置也不包含规则集 URL。
          </Typography.Text>
          <Typography.Text type="secondary">
            本向导不生成最终配置；最终 rules 请以 Profile 预览结果为准，避免把中间模型误当作最终状态。
          </Typography.Text>
        </Flex>
      }
    />
  )
}

interface ImportModelPreviewProps {
  preview: ImportPreview
  target?: RoutingSummary
}

/**
 * ImportModelPreview 以 AntD Table/Tabs 展示路由中间模型摘要：组、规则集、显式
 * 规则与诊断，并说明规则集在 Profile 生成阶段才展开为最终 rules。
 */
export function ImportModelPreview({ preview, target }: ImportModelPreviewProps) {
  const routing = preview.routing
  const counts = importCounts(preview)
  const groupCount = (routing?.groups ?? []).length
  const rulesetCount = (routing?.rulesets ?? []).length
  const ruleCount = (routing?.rules ?? []).length
  return (
    <Flex vertical gap="middle">
      <ExpansionNotice />
      <Space wrap>
        <Tag>组 {counts.groups}</Tag>
        <Tag>规则集 {counts.rulesets}</Tag>
        <Tag>显式规则 {counts.rules}</Tag>
        {preview.diff?.changed ? <Tag color="gold">与现有 routing 有差异</Tag> : null}
      </Space>
      <Tabs
        items={[
          ...(preview.diff
            ? [
                {
                  key: 'diff',
                  label: '与现有 routing 的差异',
                  children: <ImportDiffSection diff={preview.diff} target={target} />,
                },
              ]
            : []),
          {
            key: 'groups',
            label: `策略组（${groupCount}）`,
            children: (
              <Table<ImportPreviewGroup>
                size="small"
                rowKey={(record) => record.name}
                columns={groupColumns}
                dataSource={routing?.groups ?? []}
                pagination={{ pageSize: 15, showSizeChanger: false }}
                scroll={{ x: 'max-content' }}
                locale={{ emptyText: '没有策略组' }}
              />
            ),
          },
          {
            key: 'rulesets',
            label: `规则集（${rulesetCount}）`,
            children: (
              <Table<ImportPreviewRuleset>
                size="small"
                rowKey={(record) => `${record.kind}-${record.group}-${record.url ?? record.geosite ?? record.geoip ?? record.items}`}
                columns={rulesetColumns}
                dataSource={routing?.rulesets ?? []}
                pagination={{ pageSize: 15, showSizeChanger: false }}
                scroll={{ x: 'max-content' }}
                locale={{ emptyText: '没有规则集' }}
              />
            ),
          },
          {
            key: 'rules',
            label: `显式规则（${ruleCount}）`,
            children: (
              <Table<ImportPreviewRule>
                size="small"
                rowKey={(record) => record.rule}
                columns={ruleColumns}
                dataSource={routing?.rules ?? []}
                pagination={{ pageSize: 20, showSizeChanger: false }}
                locale={{ emptyText: '没有显式规则' }}
              />
            ),
          },
          {
            key: 'diagnostics',
            label: '诊断',
            children: <ImportDiagnostics preview={preview} />,
          },
          {
            key: 'model',
            label: 'routing YAML',
            children: (
              <CodeEditor
                value={routing?.model ?? ''}
                language="yaml"
                readOnly
                ariaLabel="导入预览 routing YAML"
              />
            ),
          },
        ]}
      />
    </Flex>
  )
}

