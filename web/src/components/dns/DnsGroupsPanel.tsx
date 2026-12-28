import { useState } from 'react'
import {
  Alert,
  App as AntdApp,
  Button,
  Flex,
  Space,
  Table,
  Tag,
  Typography,
  type TableProps,
} from 'antd'
import { DeleteOutlined, EditOutlined, PlusOutlined } from '@ant-design/icons'
import type { DNSGroup } from '../../api/types'
import type { DnsDraft, DnsValidationIssue } from '../../utils/dnsDraft'
import { groupReferences, sourceById } from '../../utils/dnsDraft'
import { DnsGroupEditorModal } from './DnsGroupEditorModal'
import { DnsIssuesAlert } from './DnsIssuesAlert'

interface DnsGroupsPanelProps {
  draft: DnsDraft
  issues: readonly DnsValidationIssue[]
  disabled: boolean
  onChange: (draft: DnsDraft) => void
}

/**
 * DNS 分组子页：分组名称、成员数/顺序与策略角色引用；添加/编辑用居中 Modal
 * （有序源列表 + 上移/下移，禁止拖拽）；被策略引用的分组禁止直接删除。
 */
export function DnsGroupsPanel({ draft, issues, disabled, onChange }: DnsGroupsPanelProps) {
  const { message, modal } = AntdApp.useApp()
  const [editing, setEditing] = useState<{ group: DNSGroup | null } | null>(null)

  const handleSubmit = (group: DNSGroup): void => {
    const exists = draft.groups.some((item) => item.id === group.id)
    const groups = exists
      ? draft.groups.map((item) => (item.id === group.id ? group : item))
      : [...draft.groups, group]
    onChange({ ...draft, groups })
    setEditing(null)
    message.success(exists ? 'DNS 分组已更新' : 'DNS 分组已添加')
  }

  const handleDelete = (group: DNSGroup): void => {
    const refs = groupReferences(draft.policy, group.id)
    if (refs.roles.length > 0 || refs.ruleCount > 0) {
      const parts = [
        ...refs.roles.map((role) => `${role.key} 角色`),
        ...(refs.ruleCount > 0 ? [`${refs.ruleCount} 条策略规则`] : []),
      ]
      message.warning(
        `无法删除：该分组正被策略引用（${parts.join('、')}）；请先在「DNS 策略」页解除引用。`,
      )
      return
    }
    modal.confirm({
      title: `删除 DNS 分组「${group.name}」？`,
      content: '删除后不可恢复；该分组当前未被策略角色或规则引用。',
      okText: '删除',
      okButtonProps: { danger: true },
      cancelText: '取消',
      onOk: () => {
        onChange({
          ...draft,
          groups: draft.groups.filter((item) => item.id !== group.id),
        })
        message.success('DNS 分组已删除')
      },
    })
  }

  const columns: TableProps<DNSGroup>['columns'] = [
    {
      title: '名称',
      key: 'name',
      render: (_value, group) => (
        <Flex vertical gap={0}>
          <Typography.Text strong>{group.name || '（未命名）'}</Typography.Text>
          <Typography.Text type="secondary">ID: {group.id}</Typography.Text>
        </Flex>
      ),
    },
    {
      title: '成员',
      key: 'members',
      render: (_value, group) => (
        <Flex vertical gap={4}>
          <Typography.Text type="secondary">共 {group.sources.length} 个源</Typography.Text>
          {group.sources.length === 0 ? (
            <Typography.Text type="danger">尚未选择源</Typography.Text>
          ) : (
            <Flex wrap gap={4}>
              {group.sources.map((sourceId, index) => {
                const source = sourceById(draft.sources, sourceId)
                return (
                  <Tag key={`${sourceId}-${index}`} color={source ? undefined : 'red'}>
                    {index + 1}. {source?.name ?? `未知源（${sourceId}）`}
                  </Tag>
                )
              })}
            </Flex>
          )}
        </Flex>
      ),
    },
    {
      title: '策略角色',
      key: 'roles',
      render: (_value, group) => {
        const refs = groupReferences(draft.policy, group.id)
        if (refs.roles.length === 0 && refs.ruleCount === 0) {
          return <Typography.Text type="secondary">未引用</Typography.Text>
        }
        return (
          <Flex wrap gap={4}>
            {refs.roles.map((role) => (
              <Tag key={role.key} color="blue">
                {role.key}
              </Tag>
            ))}
            {refs.ruleCount > 0 ? <Tag color="purple">规则目标 × {refs.ruleCount}</Tag> : null}
          </Flex>
        )
      },
    },
    {
      title: '操作',
      key: 'actions',
      width: 168,
      render: (_value, group) => (
        <Space size="small">
          <Button
            size="small"
            icon={<EditOutlined />}
            aria-label={`编辑分组 ${group.name}`}
            disabled={disabled}
            onClick={() => {
              setEditing({ group })
            }}
          >
            编辑
          </Button>
          <Button
            size="small"
            danger
            icon={<DeleteOutlined />}
            aria-label={`删除分组 ${group.name}`}
            disabled={disabled}
            onClick={() => {
              handleDelete(group)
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
          分组把源按顺序组合成 DNS 服务器列表，再在「DNS 策略」中分配给 nameserver / fallback / default-nameserver / direct-nameserver 角色。成员顺序决定解析顺序。
        </Typography.Text>
        <Button
          type="primary"
          icon={<PlusOutlined />}
          disabled={disabled || draft.sources.length === 0}
          onClick={() => {
            setEditing({ group: null })
          }}
        >
          添加 DNS 分组
        </Button>
      </Flex>
      {draft.sources.length === 0 ? (
        <Alert
          type="warning"
          showIcon
          title="尚无 DNS 源"
          description="请先在「DNS 源」页添加源，再创建分组并选择有序成员。"
        />
      ) : null}
      <DnsIssuesAlert title="DNS 分组校验未通过" issues={issues} />
      <Table<DNSGroup>
        size="small"
        rowKey="id"
        columns={columns}
        dataSource={draft.groups}
        pagination={false}
        scroll={{ x: 'max-content' }}
        locale={{ emptyText: '尚未定义 DNS 分组；点击“添加 DNS 分组”创建' }}
      />
      {editing ? (
        <DnsGroupEditorModal
          group={editing.group}
          groups={draft.groups}
          sources={draft.sources}
          policy={draft.policy}
          onCancel={() => {
            setEditing(null)
          }}
          onSubmit={handleSubmit}
        />
      ) : null}
    </Flex>
  )
}
