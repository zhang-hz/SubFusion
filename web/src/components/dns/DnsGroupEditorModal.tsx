import { useState } from 'react'
import {
  Alert,
  Button,
  Flex,
  Form,
  Input,
  Modal,
  Select,
  Space,
  Table,
  Tag,
  Typography,
  type TableProps,
} from 'antd'
import { ArrowDownOutlined, ArrowUpOutlined, DeleteOutlined } from '@ant-design/icons'
import type { DNSGroup, DNSPolicy, DNSSource } from '../../api/types'
import {
  groupReferences,
  nextDnsGroupId,
  sourceById,
} from '../../utils/dnsDraft'
import { hasControlChars } from '../../utils/dnsModel'

interface DnsGroupEditorModalProps {
  /** 待编辑分组；null 表示新建。父组件在打开时挂载本弹窗。 */
  group: DNSGroup | null
  groups: readonly DNSGroup[]
  sources: readonly DNSSource[]
  policy: DNSPolicy
  onCancel: () => void
  onSubmit: (group: DNSGroup) => void
}

interface GroupErrors {
  name?: string
  members?: string
}

function validateGroupEditorState(
  name: string,
  members: readonly string[],
  id: string,
  groups: readonly DNSGroup[],
  sources: readonly DNSSource[],
): GroupErrors {
  const errors: GroupErrors = {}
  const trimmed = name.trim()
  if (!trimmed) {
    errors.name = '请输入分组名称'
  } else if (hasControlChars(trimmed)) {
    errors.name = '分组名称不能包含控制字符'
  } else if (groups.some((candidate) => candidate.id !== id && candidate.name.trim() === trimmed)) {
    errors.name = `已存在同名 DNS 分组「${trimmed}」，请换一个名称`
  }
  if (members.length === 0) {
    errors.members = '至少选择一个源作为分组有序成员'
  } else {
    const known = new Set(sources.map((source) => source.id))
    const missing = members.filter((sourceId) => !known.has(sourceId))
    if (missing.length > 0) {
      errors.members = `分组引用了不存在的源：${missing.join('、')}`
    } else if (new Set(members).size !== members.length) {
      errors.members = '同一个源不能在分组中重复出现'
    }
  }
  return errors
}

function errorProps(message: string | undefined) {
  return message ? { validateStatus: 'error' as const, help: message } : {}
}

/**
 * DNS 分组编辑器：名称 + 有序源成员（上移/下移/移除，禁止拖拽）。
 * 分组可被策略角色/规则复用；被引用时展示引用位置，删除入口由分组面板拦截。
 */
export function DnsGroupEditorModal({
  group,
  groups,
  sources,
  policy,
  onCancel,
  onSubmit,
}: DnsGroupEditorModalProps) {
  const [name, setName] = useState(group?.name ?? '')
  const [members, setMembers] = useState<string[]>(() => [...(group?.sources ?? [])])
  const [submitted, setSubmitted] = useState(false)
  const id = group?.id ?? nextDnsGroupId(groups)
  const errors = validateGroupEditorState(name, members, id, groups, sources)
  const shown = submitted ? errors : {}
  const references = group ? groupReferences(policy, group.id) : { roles: [], ruleCount: 0 }
  const referenced = references.roles.length > 0 || references.ruleCount > 0

  const moveMember = (index: number, direction: -1 | 1): void => {
    const target = index + direction
    if (target < 0 || target >= members.length) {
      return
    }
    setMembers((previous) => {
      const next = [...previous]
      const [item] = next.splice(index, 1)
      if (item === undefined) {
        return previous
      }
      next.splice(target, 0, item)
      return next
    })
  }

  const removeMember = (index: number): void => {
    setMembers((previous) => previous.filter((_, current) => current !== index))
  }

  const addMember = (sourceId: string): void => {
    setMembers((previous) => (previous.includes(sourceId) ? previous : [...previous, sourceId]))
  }

  const handleSubmit = (): void => {
    setSubmitted(true)
    if (Object.keys(errors).length > 0) {
      return
    }
    onSubmit({ id, name: name.trim(), sources: members })
  }

  const memberRows = members.map((sourceId, index) => {
    const source = sourceById(sources, sourceId)
    return {
      sourceId,
      index,
      name: source?.name ?? `未知源（${sourceId}）`,
      server: source?.server ?? '—',
      missing: !source,
    }
  })

  const availableOptions = sources
    .filter((source) => !members.includes(source.id))
    .map((source) => ({
      value: source.id,
      label: `${source.name}（${source.id}）`,
    }))

  const columns: TableProps<(typeof memberRows)[number]>['columns'] = [
    {
      title: '顺序',
      key: 'order',
      width: 64,
      render: (_value, _record, index) => index + 1,
    },
    {
      title: '源名称',
      dataIndex: 'name',
      render: (value: string, record) => (
        <Space size={4}>
          <span>{value}</span>
          {record.missing ? <Tag color="red">源不存在</Tag> : null}
        </Space>
      ),
    },
    {
      title: 'server',
      dataIndex: 'server',
      ellipsis: true,
    },
    {
      title: '操作',
      key: 'actions',
      width: 136,
      render: (_value, record) => (
        <Space size="small">
          <Button
            size="small"
            icon={<ArrowUpOutlined />}
            aria-label={`上移 ${record.name}`}
            disabled={record.index === 0}
            onClick={() => {
              moveMember(record.index, -1)
            }}
          />
          <Button
            size="small"
            icon={<ArrowDownOutlined />}
            aria-label={`下移 ${record.name}`}
            disabled={record.index === members.length - 1}
            onClick={() => {
              moveMember(record.index, 1)
            }}
          />
          <Button
            size="small"
            danger
            icon={<DeleteOutlined />}
            aria-label={`移除 ${record.name}`}
            onClick={() => {
              removeMember(record.index)
            }}
          />
        </Space>
      ),
    },
  ]

  return (
    <Modal
      title={group ? '编辑 DNS 分组' : '新建 DNS 分组'}
      open
      centered
      width={720}
      destroyOnHidden
      onCancel={onCancel}
      footer={
        <Space>
          <Button onClick={onCancel}>取消</Button>
          <Button type="primary" onClick={handleSubmit}>
            保存分组
          </Button>
        </Space>
      }
    >
      <Flex vertical gap="middle">
        <Typography.Text type="secondary">
          分组 ID：{id}（策略角色与规则按 ID 引用分组，自动生成且不可修改）
        </Typography.Text>
        {referenced ? (
          <Alert
            type="info"
            showIcon
            closable
            title="该分组当前被策略引用"
            description={`${[
              ...references.roles.map((role) => `${role.key} 角色`),
              ...(references.ruleCount > 0 ? [`${references.ruleCount} 条策略规则`] : []),
            ].join('、')}。改名或调整成员会立即影响这些策略；删除分组前请先在「DNS 策略」页解除引用。`}
          />
        ) : null}
        <Form layout="vertical">
          <Form.Item label="名称" required {...errorProps(shown.name)}>
            <Input
              aria-label="分组名称"
              value={name}
              placeholder="例如 国内 DNS 或 Default"
              onChange={(event) => {
                setName(event.target.value)
              }}
            />
          </Form.Item>
        </Form>
        <Flex vertical gap="small">
          <Typography.Title level={5}>有序成员</Typography.Title>
          <Typography.Text type="secondary">
            成员顺序决定编译后的 DNS 服务器顺序（nameserver / fallback 等）；使用上移/下移调整，禁止拖拽。
          </Typography.Text>
          {sources.length === 0 ? (
            <Alert
              type="warning"
              showIcon
              closable
              title="还没有 DNS 源"
              description="请先在「DNS 源」页添加源，再为分组选择成员。"
            />
          ) : null}
          <Table
            size="small"
            rowKey="sourceId"
            pagination={false}
            dataSource={memberRows}
            columns={columns}
            locale={{ emptyText: '尚未添加成员；从下方选择要加入的源' }}
          />
          {shown.members ? <Alert type="error" showIcon title={shown.members} /> : null}
          <Form.Item label="添加源到分组">
            <Select
              aria-label="添加源到分组"
              showSearch
              optionFilterProp="label"
              value={undefined}
              placeholder={
                sources.length === 0
                  ? '请先添加 DNS 源'
                  : availableOptions.length === 0
                    ? '所有源都已加入分组'
                    : '选择要追加到末尾的源'
              }
              disabled={availableOptions.length === 0}
              options={availableOptions}
              onChange={(sourceId: string) => {
                addMember(sourceId)
              }}
            />
          </Form.Item>
        </Flex>
      </Flex>
    </Modal>
  )
}
