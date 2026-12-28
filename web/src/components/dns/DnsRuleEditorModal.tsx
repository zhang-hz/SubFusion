import { useState } from 'react'
import {
  Alert,
  Button,
  Card,
  Flex,
  Form,
  Input,
  Modal,
  Select,
  Space,
  Typography,
} from 'antd'
import type { DNSGroup, DNSRule, DNSRuleKind } from '../../api/types'
import {
  DNS_RULE_KIND_OPTIONS,
  compileDnsPolicyKey,
  findDuplicateDnsRule,
  validateDnsRuleValue,
} from '../../utils/dnsModel'
import { groupSelectOptions, isGeoipRuleValue } from '../../utils/dnsDraft'

interface DnsRuleEditorModalProps {
  /** 待编辑规则；null 表示新增。父组件在打开时挂载本弹窗。 */
  rule: DNSRule | null
  /** 编辑的规则下标；新增为 null。 */
  index: number | null
  rules: readonly DNSRule[]
  groups: readonly DNSGroup[]
  onCancel: () => void
  onSubmit: (rule: DNSRule) => void
}

interface RuleErrors {
  value?: string
  group?: string
}

const VALUE_PLACEHOLDERS: Record<DNSRuleKind, string> = {
  domain: 'example.com',
  suffix_plus: 'example.com',
  suffix_dot: 'example.com',
  geosite: 'cn 或 geolocation-!cn',
  rule_set: 'Base rule-providers 中的 key，例如 my-ruleset',
}

function validateRuleEditorState(
  kind: DNSRuleKind,
  value: string,
  group: string,
  rules: readonly DNSRule[],
  groups: readonly DNSGroup[],
  excludeIndex: number | null,
): RuleErrors {
  const errors: RuleErrors = {}
  const trimmed = value.trim()
  if (!trimmed) {
    errors.value = '请输入规则值'
  } else {
    const valueError = validateDnsRuleValue(kind, trimmed)
    if (valueError) {
      errors.value = valueError
    } else {
      const duplicate = findDuplicateDnsRule(
        rules,
        { kind, value: trimmed },
        excludeIndex ?? undefined,
      )
      if (duplicate) {
        errors.value = `与第 ${duplicate.firstIndex + 1} 条规则重复：策略 key「${duplicate.key}」已存在，后端会拒绝重复 key，请合并或修改规则`
      }
    }
  }
  if (!group) {
    errors.group = '请选择目标分组'
  } else if (!groups.some((candidate) => candidate.id === group)) {
    errors.group = `目标分组「${group}」不存在，请重新选择`
  }
  return errors
}

function errorProps(message: string | undefined) {
  return message ? { validateStatus: 'error' as const, help: message } : {}
}

/**
 * nameserver-policy 规则编辑器：匹配类型 + 值 + 目标组，实时展示编译后的 key、
 * 重复 key 提示与 GeoIP 语义引导。
 */
export function DnsRuleEditorModal({
  rule,
  index,
  rules,
  groups,
  onCancel,
  onSubmit,
}: DnsRuleEditorModalProps) {
  const [kind, setKind] = useState<DNSRuleKind>(rule?.kind ?? 'domain')
  const [value, setValue] = useState(rule?.value ?? '')
  const [group, setGroup] = useState(rule?.group ?? '')
  const [submitted, setSubmitted] = useState(false)

  const errors = validateRuleEditorState(kind, value, group, rules, groups, index)
  const shown = submitted ? errors : {}
  const compiledKey = compileDnsPolicyKey(kind, value)
  const kindMeta = DNS_RULE_KIND_OPTIONS.find((option) => option.value === kind)
  const geoipValue = isGeoipRuleValue(value)

  const handleSubmit = (): void => {
    setSubmitted(true)
    if (Object.keys(errors).length > 0) {
      return
    }
    onSubmit({ kind, value: value.trim(), group })
  }

  return (
    <Modal
      title={rule ? `编辑策略规则 #${(index ?? 0) + 1}` : '添加策略规则'}
      open
      centered
      width={640}
      destroyOnHidden
      onCancel={onCancel}
      footer={
        <Space>
          <Button onClick={onCancel}>取消</Button>
          <Button type="primary" onClick={handleSubmit}>
            保存规则
          </Button>
        </Space>
      }
    >
      <Flex vertical gap="middle">
        {groups.length === 0 ? (
          <Alert
            type="warning"
            showIcon
            title="尚无 DNS 分组"
            description="请先在「DNS 分组」页创建分组并添加源，再添加策略规则。"
          />
        ) : null}
        <Form layout="vertical">
          <Form.Item label="匹配类型" required>
            <Select
              aria-label="匹配类型"
              value={kind}
              options={DNS_RULE_KIND_OPTIONS.map((option) => ({
                value: option.value,
                label: option.label,
              }))}
              onChange={(next: DNSRuleKind) => {
                setKind(next)
              }}
            />
          </Form.Item>
          <Typography.Text type="secondary">{kindMeta?.description}</Typography.Text>
          <Form.Item
            label="规则值"
            required
            extra={
              kind === 'suffix_plus' || kind === 'suffix_dot'
                ? '填写裸域名；+./. 前缀由匹配类型自动添加。'
                : kind === 'geosite'
                  ? '填写 GeoSite code，不带 geosite: 前缀。'
                  : kind === 'rule_set'
                    ? '填写 Base rule-providers 的 key，不带 rule-set: 前缀；缺少对应 rule-provider 时后端会返回 422。'
                    : '填写裸域名，不带协议、路径、通配符或 +./. 前缀。'
            }
            {...errorProps(shown.value)}
          >
            <Input
              aria-label="规则值"
              value={value}
              placeholder={VALUE_PLACEHOLDERS[kind]}
              onChange={(event) => {
                setValue(event.target.value)
              }}
            />
          </Form.Item>
          <Form.Item label="目标组" required {...errorProps(shown.group)}>
            <Select
              aria-label="目标组"
              value={group || undefined}
              placeholder="选择命中后使用的 DNS 分组"
              disabled={groups.length === 0}
              options={groupSelectOptions(groups)}
              onChange={(next: string) => {
                setGroup(next)
              }}
            />
          </Form.Item>
        </Form>
        {geoipValue ? (
          <Alert
            type="warning"
            showIcon
            title="GeoIP 不是 nameserver-policy 的合法 key"
            description="mihomo 的 nameserver-policy 只支持 domain / suffix_plus / suffix_dot / geosite / rule_set。按 GeoIP 分流请在「DNS 策略」页配置 fallback 组与 fallback-filter（geoip / geoip-code / geosite / ipcidr / domain）；GeoSite 也可改用 geosite 规则。"
          />
        ) : null}
        <Card size="small" title="编译后的 nameserver-policy key">
          <Flex vertical gap={4}>
            <Typography.Text code data-testid="dns-rule-key-preview">
              {compiledKey ?? '—'}
            </Typography.Text>
            <Typography.Text type="secondary">
              规则按声明顺序编译；重复 key 会被后端拒绝。
            </Typography.Text>
          </Flex>
        </Card>
      </Flex>
    </Modal>
  )
}
