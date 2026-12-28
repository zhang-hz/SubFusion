import { useState } from 'react'
import {
  Alert,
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
import {
  DNS_ROLES,
  defaultNameserverProblems,
  groupById,
  groupSelectOptions,
} from '../../utils/dnsDraft'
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
 * nameserver-policy 规则（重复 key 提示 + GeoIP 非合法 key 的明确说明）以及
 * fallback-filter（GeoIP/GeoSite 分流的正确入口，与 fallback 组配合）。
 */
export function DnsPolicyPanel({ draft, issues, disabled, onChange }: DnsPolicyPanelProps) {
  const { message } = AntdApp.useApp()
  const [ruleModal, setRuleModal] = useState<{ rule: DNSRule | null; index: number | null } | null>(
    null,
  )
  const policy = draft.policy
  const filter = draft.advanced['fallback-filter']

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

  const defaultGroup = groupById(draft.groups, policy.default_nameserver_group ?? '')
  const defaultProblems = defaultNameserverProblems(defaultGroup, draft.sources)
  const fallbackGroupSelected = Boolean(policy.fallback_group)
  const customFallbackFilter =
    filter.geosite.length > 0 ||
    filter.ipcidr.length > 0 ||
    filter.domain.length > 0 ||
    filter['geoip-code'].trim() !== 'CN'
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
      <Alert
        type="warning"
        showIcon
        title="GeoIP 不是 mihomo nameserver-policy 的合法 key"
        description="nameserver-policy 规则只支持 domain / suffix_plus / suffix_dot / geosite / rule_set。按 GeoIP / GeoSite 区分 DNS 请配置下方 fallback 组 + fallback-filter（geoip / geoip-code / geosite / ipcidr / domain）；GeoSite 也可以直接写成 geosite 规则。fallback-filter 仅在选择了 fallback 组时生效。"
      />
      <DnsIssuesAlert title="DNS 策略校验未通过" issues={issues} />

      <Card title="角色组" size="small">
        <Flex vertical gap="middle">
          {draft.groups.length === 0 ? (
            <Alert
              type="warning"
              showIcon
              title="尚无 DNS 分组"
              description="请先在「DNS 分组」页创建分组并添加源；nameserver 角色必须选择一个分组。"
            />
          ) : null}
          <Form layout="vertical">
            <Row gutter={[16, 0]}>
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
          {defaultProblems.length > 0 ? (
            <Alert
              type="warning"
              showIcon
              title="default-nameserver 组包含不能用作默认解析器的源"
              description={`${defaultProblems
                .map((source) => `${source.name}（${source.server}）`)
                .join('、')}。该角色只接受纯 IP（可带协议/端口）或 system；请调整分组或改选其他分组。`}
            />
          ) : null}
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
            选择 fallback 组后，命中以下条件的解析请求改走 fallback 组，未命中走 nameserver 组；未选择 fallback 组时该配置不生效。geoip / geoip-code 基于 GeoIP 数据，geosite 为 GeoSite code 列表，ipcidr 为 CIDR 列表，domain 为域名模式列表。
          </Typography.Text>
          {!fallbackGroupSelected ? (
            <Alert
              type={customFallbackFilter ? 'warning' : 'info'}
              showIcon
              title={
                customFallbackFilter
                  ? '未选择 fallback 组：已配置的 fallback-filter 不会生效'
                  : '尚未选择 fallback 组'
              }
              description="fallback-filter 需要与 fallback 组配合使用；请在角色组选择 fallback 组后再依赖此配置分流。"
            />
          ) : null}
          <Form layout="vertical">
            <Row gutter={[16, 0]}>
              <Col xs={24} md={8}>
                <Form.Item
                  label="geoip"
                  tooltip="启用 GeoIP 判断：命中 geoip-code 的解析走 fallback 组"
                >
                  <Switch
                    aria-label="fallback-filter geoip"
                    checked={filter.geoip}
                    disabled={disabled}
                    onChange={(checked) => {
                      updateFilter({ geoip: checked })
                    }}
                  />
                </Form.Item>
              </Col>
              <Col xs={24} md={8}>
                <Form.Item
                  label="geoip-code"
                  required
                  validateStatus={filter['geoip-code'].trim() === '' ? 'error' : undefined}
                  help={
                    filter['geoip-code'].trim() === ''
                      ? 'geoip-code 不能为空（例如 CN）'
                      : 'GeoIP 国家/地区代码，例如 CN'
                  }
                >
                  <Input
                    aria-label="fallback-filter geoip-code"
                    value={filter['geoip-code']}
                    placeholder="CN"
                    disabled={disabled}
                    onChange={(event) => {
                      updateFilter({ 'geoip-code': event.target.value })
                    }}
                  />
                </Form.Item>
              </Col>
              <Col xs={24} md={8}>
                <Form.Item label="geosite" extra="GeoSite code 列表，例如 gfw、cn">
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
                <Form.Item label="ipcidr" extra="CIDR 前缀列表，例如 240.0.0.0/4">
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
              <Col xs={24} md={12}>
                <Form.Item label="domain" extra="域名模式列表，例如 +.example.com">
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
