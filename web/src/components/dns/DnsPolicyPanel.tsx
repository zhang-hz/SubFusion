import { useState } from 'react'
import {
  App as AntdApp,
  Button,
  Card,
  Col,
  Flex,
  Form,
  Input,
  Row,
  Select,
  Space,
  Switch,
  Table,
  Tag,
  Tooltip,
  Typography,
  type TableProps,
} from 'antd'
import {
  ArrowDownOutlined,
  ArrowUpOutlined,
  DeleteOutlined,
  EditOutlined,
  PlusOutlined,
} from '@ant-design/icons'
import type { DNSPolicy, DNSRule } from '../../api/types'
import type { DnsFallbackFilterForm } from '../../utils/dnsDraft'
import type { DnsDraft, DnsValidationIssue } from '../../utils/dnsDraft'
import { DNS_ROLES, groupById, groupSelectOptions } from '../../utils/dnsDraft'
import { compileDnsPolicyKey } from '../../utils/dnsModel'
import { DnsIssuesAlert } from './DnsIssuesAlert'
import { DnsRuleEditorModal } from './DnsRuleEditorModal'

interface DnsPolicyPanelProps {
  draft: DnsDraft
  issues: readonly DnsValidationIssue[]
  disabled: boolean
  onChange: (draft: DnsDraft) => void
}

function isGeoipPolicyValue(value: string): boolean {
  return value.trim().toLowerCase().startsWith('geoip:')
}

/**
 * DNS 策略子页：角色组选择（nameserver 必填，其余可空省略）、有序
 * nameserver-policy 规则（重复 key 提示 + GeoIP 非合法 key 的标记）以及
 * fallback-filter（GeoIP/GeoSite 分流的正确入口，与 fallback 组配合）。
 */
export function DnsPolicyPanel({ draft, issues, disabled, onChange }: DnsPolicyPanelProps) {
  const { message } = AntdApp.useApp()
  const [ruleModal, setRuleModal] = useState<{ rule: DNSRule | null; index: number | null } | null>(
    null,
  )
  const policy = draft.policy
  const filter = draft.advanced['fallback-filter']
  const geoipCodeInvalid = filter.geoip && filter['geoip-code'].trim() === ''

  const updatePolicy = (patch: Partial<DNSPolicy>): void => {
    onChange({ ...draft, policy: { ...draft.policy, ...patch } })
  }

  const updateRole = (field: (typeof DNS_ROLES)[number]['field'], value: string | undefined): void => {
    updatePolicy({ [field]: value ?? '' })
  }

  const updateFilter = (patch: Partial<DnsFallbackFilterForm>): void => {
    onChange({
      ...draft,
      advanced: {
        ...draft.advanced,
        'fallback-filter': { ...draft.advanced['fallback-filter'], ...patch },
      },
    })
  }

  const moveRule = (index: number, direction: -1 | 1): void => {
    const target = index + direction
    if (target < 0 || target >= policy.rules.length) {
      return
    }
    const next = [...policy.rules]
    const [item] = next.splice(index, 1)
    if (!item) {
      return
    }
    next.splice(target, 0, item)
    updatePolicy({ rules: next })
  }

  const deleteRule = (index: number): void => {
    updatePolicy({ rules: policy.rules.filter((_, current) => current !== index) })
  }

  const handleRuleSubmit = (rule: DNSRule): void => {
    const index = ruleModal?.index ?? null
    const rules =
      index === null
        ? [...policy.rules, rule]
        : policy.rules.map((item, current) => (current === index ? rule : item))
    updatePolicy({ rules })
    setRuleModal(null)
    message.success(index === null ? '策略规则已添加' : '策略规则已更新')
  }

  // 规则没有稳定 ID 且允许重复 key 草稿，使用渲染下标作为行 key 字段。
  const ruleRows = policy.rules.map((rule, index) => ({ ...rule, rowKey: String(index) }))

  const ruleColumns: TableProps<(typeof ruleRows)[number]>['columns'] = [
    {
      title: '顺序',
      key: 'order',
      width: 64,
      render: (_value, _rule, index) => index + 1,
    },
    {
      title: '匹配类型',
      dataIndex: 'kind',
      render: (kind: string) => <Tag color="blue">{kind}</Tag>,
    },
    {
      title: '规则值',
      dataIndex: 'value',
      render: (value: string) => (
        <Space size={4} wrap>
          <Typography.Text code>{value || '—'}</Typography.Text>
          {isGeoipPolicyValue(value) ? <Tag color="red">geoip 不合法</Tag> : null}
        </Space>
      ),
    },
    {
      title: '编译后的 policy key',
      key: 'key',
      render: (_value, rule) => {
        const key = compileDnsPolicyKey(rule.kind, rule.value)
        return key ? (
          <Typography.Text code>{key}</Typography.Text>
        ) : (
          <Typography.Text type="danger">无法编译</Typography.Text>
        )
      },
    },
    {
      title: '目标组',
      key: 'group',
      render: (_value, rule) => {
        const group = groupById(draft.groups, rule.group)
        return group ? (
          <Flex vertical gap={0}>
            <span>{group.name}</span>
            <Typography.Text type="secondary">ID: {group.id}</Typography.Text>
          </Flex>
        ) : (
          <Typography.Text type="danger">未知分组（{rule.group || '未选择'}）</Typography.Text>
        )
      },
    },
    {
      title: '操作',
      key: 'actions',
      width: 208,
      render: (_value, rule, index) => (
        <Space size="small">
          <Button
            size="small"
            icon={<EditOutlined />}
            aria-label={`编辑规则 ${index + 1}`}
            disabled={disabled}
            onClick={() => {
              setRuleModal({ rule, index })
            }}
          />
          <Button
            size="small"
            icon={<ArrowUpOutlined />}
            aria-label={`上移规则 ${index + 1}`}
            disabled={disabled || index === 0}
            onClick={() => {
              moveRule(index, -1)
            }}
          />
          <Button
            size="small"
            icon={<ArrowDownOutlined />}
            aria-label={`下移规则 ${index + 1}`}
            disabled={disabled || index === policy.rules.length - 1}
            onClick={() => {
              moveRule(index, 1)
            }}
          />
          <Tooltip title="删除规则">
            <Button
              size="small"
              danger
              icon={<DeleteOutlined />}
              aria-label={`删除规则 ${index + 1}`}
              disabled={disabled}
              onClick={() => {
                deleteRule(index)
              }}
            />
          </Tooltip>
        </Space>
      ),
    },
  ]

  return (
    <Flex vertical gap="middle">
      <DnsIssuesAlert title="DNS 策略校验未通过" issues={issues} />

      <Card title="角色组" size="small">
        <Flex vertical gap="middle">
          <Form layout="vertical">
            <Row gutter={[16, 0]} align="top">
              {DNS_ROLES.map((role) => (
                <Col key={role.key} xs={24} md={12}>
                  <Form.Item
                    label={`${role.label}${role.required ? '（必填）' : ''}`}
                    required={role.required}
                    extra={role.help}
                  >
                    <Select
                      aria-label={role.label}
                      allowClear={!role.required}
                      disabled={disabled || draft.groups.length === 0}
                      value={policy[role.field] || undefined}
                      placeholder={
                        role.required ? '选择 nameserver 组（必填）' : '不设置（省略该字段）'
                      }
                      options={groupSelectOptions(draft.groups)}
                      onChange={(value: string | undefined) => {
                        updateRole(role.field, value)
                      }}
                    />
                  </Form.Item>
                </Col>
              ))}
            </Row>
          </Form>
        </Flex>
      </Card>

      <Card
        title="nameserver-policy 规则"
        size="small"
        extra={
          <Button
            type="primary"
            size="small"
            icon={<PlusOutlined />}
            disabled={disabled || draft.groups.length === 0}
            onClick={() => {
              setRuleModal({ rule: null, index: null })
            }}
          >
            添加规则
          </Button>
        }
      >
        <Flex vertical gap="small">
          <Typography.Text type="secondary">
            规则按声明顺序编译为 nameserver-policy：domain 原样、suffix_plus 为 +.value、suffix_dot 为 .value、geosite 为 geosite:value、rule_set 为 rule-set:value；重复 key 会被拒绝，未命中规则时使用 nameserver 组解析。
          </Typography.Text>
          <Table<(typeof ruleRows)[number]>
            size="small"
            rowKey="rowKey"
            columns={ruleColumns}
            dataSource={ruleRows}
            pagination={false}
            scroll={{ x: 'max-content' }}
            locale={{
              emptyText: '尚未添加策略规则；未命中规则时使用 nameserver 组解析',
            }}
          />
        </Flex>
      </Card>

      <Card title="fallback-filter（GeoIP / GeoSite 分流）" size="small">
        <Flex vertical gap="middle">
          <Typography.Text type="secondary">
            仅在选中 fallback 组时生效：解析结果 IP 不属于 geoip-code 地区或命中 IP 段时改用 fallback 组；域名 / GeoSite 命中时只查 fallback 组。
          </Typography.Text>
          <Form layout="vertical">
            <Row gutter={[16, 0]} align="top">
              <Col xs={24} md={12}>
                <Form.Item
                  label="GeoIP 结果判断"
                  tooltip="对应 fallback-filter.geoip 与 fallback-filter.geoip-code：开启后，主 DNS 返回的 IP 不属于 geoip-code 地区（LAN / 私有地址除外）时改用 fallback 组；关闭时忽略 geoip-code。"
                  required={filter.geoip}
                  validateStatus={geoipCodeInvalid ? 'error' : undefined}
                  help={geoipCodeInvalid ? 'geoip-code 不能为空（例如 CN）' : undefined}
                >
                  <Flex align="center" gap="small">
                    <Switch
                      aria-label="fallback-filter geoip"
                      checked={filter.geoip}
                      disabled={disabled}
                      onChange={(checked) => {
                        updateFilter({ geoip: checked })
                      }}
                    />
                    <Input
                      aria-label="fallback-filter geoip-code"
                      addonBefore="不在"
                      addonAfter="地区时改用 fallback"
                      value={filter['geoip-code']}
                      placeholder="CN"
                      status={geoipCodeInvalid ? 'error' : undefined}
                      disabled={disabled || !filter.geoip}
                      onChange={(event) => {
                        updateFilter({ 'geoip-code': event.target.value })
                      }}
                    />
                  </Flex>
                </Form.Item>
              </Col>
              <Col xs={24} md={12}>
                <Form.Item
                  label="IP 段命中（改用 fallback）"
                  tooltip="对应 fallback-filter.ipcidr：主 DNS 返回的 IP 命中 CIDR 列表时改用 fallback 组；仅在选中 fallback 组时生效。"
                >
                  <Select
                    aria-label="fallback-filter ipcidr"
                    mode="tags"
                    value={filter.ipcidr}
                    placeholder="输入 CIDR 后回车，例如 240.0.0.0/4"
                    disabled={disabled}
                    onChange={(values: string[]) => {
                      updateFilter({ ipcidr: values })
                    }}
                  />
                </Form.Item>
              </Col>
            </Row>
            <Row gutter={[16, 0]} align="top">
              <Col xs={24} md={12}>
                <Form.Item
                  label="GeoSite 命中（只查 fallback）"
                  tooltip="对应 fallback-filter.geosite：查询前判断，命中 GeoSite code 时只查询 fallback 组，不查 nameserver。"
                >
                  <Select
                    aria-label="fallback-filter geosite"
                    mode="tags"
                    value={filter.geosite}
                    placeholder="输入 GeoSite code 后回车，例如 gfw"
                    disabled={disabled}
                    onChange={(values: string[]) => {
                      updateFilter({ geosite: values })
                    }}
                  />
                </Form.Item>
              </Col>
              <Col xs={24} md={12}>
                <Form.Item
                  label="域名命中（只查 fallback）"
                  tooltip="对应 fallback-filter.domain：查询前判断，域名匹配列表时只查询 fallback 组，不查 nameserver。"
                >
                  <Select
                    aria-label="fallback-filter domain"
                    mode="tags"
                    value={filter.domain}
                    placeholder="输入域名模式后回车，例如 +.example.com"
                    disabled={disabled}
                    onChange={(values: string[]) => {
                      updateFilter({ domain: values })
                    }}
                  />
                </Form.Item>
              </Col>
            </Row>
          </Form>
        </Flex>
      </Card>

      {ruleModal ? (
        <DnsRuleEditorModal
          rule={ruleModal.rule}
          index={ruleModal.index}
          rules={policy.rules}
          groups={draft.groups}
          onCancel={() => {
            setRuleModal(null)
          }}
          onSubmit={handleRuleSubmit}
        />
      ) : null}
    </Flex>
  )
}
