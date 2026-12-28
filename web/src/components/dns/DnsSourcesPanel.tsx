import { useState } from 'react'
import {
  App as AntdApp,
  Button,
  Flex,
  Space,
  Table,
  Tag,
  Tooltip,
  Typography,
  type TableProps,
} from 'antd'
import { DeleteOutlined, EditOutlined, PlusOutlined } from '@ant-design/icons'
import type { DNSSource } from '../../api/types'
import type { DnsDraft, DnsValidationIssue } from '../../utils/dnsDraft'
import { sourceGroups } from '../../utils/dnsDraft'
import { describeDnsServer } from '../../utils/dnsModel'
import { DnsIssuesAlert } from './DnsIssuesAlert'
import { DnsSourceEditorModal } from './DnsSourceEditorModal'

interface DnsSourcesPanelProps {
  draft: DnsDraft
  issues: readonly DnsValidationIssue[]
  disabled: boolean
  onChange: (draft: DnsDraft) => void
}

/**
 * DNS 源子页：Table 展示源名称、协议、地址、参数摘要与被分组引用情况；
 * 添加/编辑走居中 Modal；被分组引用的源禁止直接删除。
 */
export function DnsSourcesPanel({ draft, issues, disabled, onChange }: DnsSourcesPanelProps) {
  const { message, modal } = AntdApp.useApp()
  const [editing, setEditing] = useState<{ source: DNSSource | null } | null>(null)

  const handleSubmit = (source: DNSSource): void => {
    const exists = draft.sources.some((item) => item.id === source.id)
    const sources = exists
      ? draft.sources.map((item) => (item.id === source.id ? source : item))
      : [...draft.sources, source]
    onChange({ ...draft, sources })
    setEditing(null)
    message.success(exists ? 'DNS 源已更新' : 'DNS 源已添加')
  }

  const handleDelete = (source: DNSSource): void => {
    const usedBy = sourceGroups(draft.groups, source.id)
    if (usedBy.length > 0) {
      message.warning(
        `无法删除：该源正被分组 ${usedBy.map((group) => `「${group.name}」`).join('、')} 使用；请先在「DNS 分组」页移除。`,
      )
      return
    }
    modal.confirm({
      title: `删除 DNS 源「${source.name}」？`,
      content: '删除后不可恢复；该源当前未被任何分组引用。',
      okText: '删除',
      okButtonProps: { danger: true },
      cancelText: '取消',
      onOk: () => {
        onChange({
          ...draft,
          sources: draft.sources.filter((item) => item.id !== source.id),
        })
        message.success('DNS 源已删除')
      },
    })
  }

  const columns: TableProps<DNSSource>['columns'] = [
    {
      title: '名称',
      key: 'name',
      render: (_value, source) => (
        <Flex vertical gap={0}>
          <Typography.Text strong>{source.name || '（未命名）'}</Typography.Text>
          <Typography.Text type="secondary">ID: {source.id}</Typography.Text>
        </Flex>
      ),
    },
    {
      title: '协议',
      key: 'protocol',
      render: (_value, source) => {
        const summary = describeDnsServer(source.server)
        return (
          <Tooltip
            title={
              summary.rawOnlyReason
                ? `原始 server（无法结构化）：${summary.rawOnlyReason}`
                : '结构化可编辑'
            }
          >
            <Tag color={summary.structured ? 'blue' : 'orange'}>{summary.protocolLabel}</Tag>
          </Tooltip>
        )
      },
    },
    {
      title: '地址',
      key: 'address',
      render: (_value, source) => {
        const summary = describeDnsServer(source.server)
        return <Typography.Text>{summary.address || '—'}</Typography.Text>
      },
    },
    {
      title: '参数摘要',
      key: 'params',
      render: (_value, source) => {
        const summary = describeDnsServer(source.server)
        if (summary.parameterSummary.length === 0) {
          return <Typography.Text type="secondary">—</Typography.Text>
        }
        return (
          <Flex wrap gap={4}>
            {summary.parameterSummary.map((token, index) => (
              <Tag key={`${token}-${index}`}>{token}</Tag>
            ))}
          </Flex>
        )
      },
    },
    {
      title: '引用分组',
      key: 'groups',
      render: (_value, source) => {
        const groups = sourceGroups(draft.groups, source.id)
        if (groups.length === 0) {
          return <Typography.Text type="secondary">未引用</Typography.Text>
        }
        return (
          <Flex wrap gap={4}>
            {groups.map((group) => (
              <Tag key={group.id} color="geekblue">
                {group.name}
              </Tag>
            ))}
          </Flex>
        )
      },
    },
    {
      title: '操作',
      key: 'actions',
      width: 168,
      render: (_value, source) => (
        <Space size="small">
          <Button
            size="small"
            icon={<EditOutlined />}
            aria-label={`编辑源 ${source.name}`}
            disabled={disabled}
            onClick={() => {
              setEditing({ source })
            }}
          >
            编辑
          </Button>
          <Button
            size="small"
            danger
            icon={<DeleteOutlined />}
            aria-label={`删除源 ${source.name}`}
            disabled={disabled}
            onClick={() => {
              handleDelete(source)
            }}
          >
            删除
          </Button>
        </Space>
      ),
    },
  ]

  return (
    <Flex vertical gap="middle">
      <Flex justify="space-between" align="center" wrap gap="small">
        <Typography.Text type="secondary">
          源是可复用的 DNS 服务器定义；在「DNS 分组」中按顺序组合并分配给策略角色。未知协议/参数可切到原始 server 字符串，未知参数不会丢失。
        </Typography.Text>
        <Button
          type="primary"
          icon={<PlusOutlined />}
          disabled={disabled}
          onClick={() => {
            setEditing({ source: null })
          }}
        >
          添加 DNS 源
        </Button>
      </Flex>
      <DnsIssuesAlert title="DNS 源校验未通过" issues={issues} />
      <Table<DNSSource>
        size="small"
        rowKey="id"
        columns={columns}
        dataSource={draft.sources}
        pagination={false}
        scroll={{ x: 'max-content' }}
        locale={{ emptyText: '尚未定义 DNS 源；点击“添加 DNS 源”创建第一个源' }}
      />
      {editing ? (
        <DnsSourceEditorModal
          source={editing.source}
          sources={draft.sources}
          onCancel={() => {
            setEditing(null)
          }}
          onSubmit={handleSubmit}
        />
      ) : null}
    </Flex>
  )
}
