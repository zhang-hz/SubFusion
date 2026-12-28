import type { DNSRuleKind } from '../api/types'
import {
  hasControlChars,
  isIpLiteral,
  isIPv6Literal,
  isValidDnsHost,
  isValidDnsPort,
  parseCidr,
} from './dnsServer'

/**
 * DNS 策略与高级字段约束：nameserver-policy 规则 key 编译/去重/校验、fallback-filter
 * 与监听/前缀校验。与后端 internal/domain/dns_model.go、internal/app/base_view.go
 * 对齐；最终仍以后端 422 诊断与 mihomo -t 为准。
 */

/** 校验 dns.listen：空或 host:port（端口 1-65535，允许 ":7874" 与 "[::]:7874"）。 */
export function isValidDnsListen(value: string): boolean {
  const text = value.trim()
  if (!text) {
    return true
  }
  let hostPart: string
  let portPart: string
  if (text.startsWith('[')) {
    const end = text.indexOf(']')
    if (end < 0 || text[end + 1] !== ':') {
      return false
    }
    hostPart = text.slice(1, end)
    portPart = text.slice(end + 2)
    if (!isIPv6Literal(hostPart)) {
      return false
    }
  } else {
    const colon = text.indexOf(':')
    if (colon < 0 || colon !== text.lastIndexOf(':')) {
      return false
    }
    hostPart = text.slice(0, colon)
    portPart = text.slice(colon + 1)
    if (hostPart && !isValidDnsHost(hostPart)) {
      return false
    }
  }
  return isValidDnsPort(portPart)
}

export function isValidIPv4Prefix(value: string): boolean {
  const parsed = parseCidr(value.trim())
  return parsed !== null && parsed.family === 4
}

export function isValidIPv6Prefix(value: string): boolean {
  const parsed = parseCidr(value.trim())
  return parsed !== null && parsed.family === 6
}

export function isValidGeositeCode(value: string): boolean {
  return value !== '' && value.length <= 128 && !hasControlChars(value) && !/[ \t\r\n,:]/.test(value)
}

/** 与后端 validDomainPattern 一致：非空且不含空白与 /。 */
export function isValidFallbackDomainPattern(value: string): boolean {
  return value !== '' && !/[ \t/]/.test(value)
}

/* -------------------------------------------------------------------------- */
/* nameserver-policy 规则                                                      */
/* -------------------------------------------------------------------------- */

export const DNS_RULE_KIND_OPTIONS: Array<{
  value: DNSRuleKind
  label: string
  description: string
}> = [
  {
    value: 'domain',
    label: 'domain（精确域名）',
    description: '仅匹配该域名本身，编译为原样 key，例如 example.com。',
  },
  {
    value: 'suffix_plus',
    label: 'suffix_plus（子域名，+.value）',
    description: '匹配该域名及其子域名，编译为 +.example.com。',
  },
  {
    value: 'suffix_dot',
    label: 'suffix_dot（后缀，.value）',
    description: '匹配该域名及其子域名，编译为 .example.com。',
  },
  {
    value: 'geosite',
    label: 'geosite（GeoSite 分类）',
    description: '按 GeoSite 分类匹配，编译为 geosite:code，例如 cn。',
  },
  {
    value: 'rule_set',
    label: 'rule_set（规则集）',
    description: '按 Base rule-providers 的规则集匹配，编译为 rule-set:name。',
  },
]

function normalizeModelDomain(raw: string): string | null {
  let text = raw.trim().toLowerCase()
  text = text.replace(/\.$/, '')
  if (!text || text.startsWith('+') || text.startsWith('.')) {
    return null
  }
  if (isIpLiteral(text)) {
    return null
  }
  if (/[ ,#/:*@?\\\t\r\n]/.test(text)) {
    return null
  }
  const labels = text.split('.')
  for (const label of labels) {
    if (!label || label.length > 63) {
      return null
    }
    for (const char of label) {
      const code = char.codePointAt(0) ?? 0
      const valid =
        (char >= 'a' && char <= 'z') ||
        (char >= '0' && char <= '9') ||
        char === '-' ||
        char === '_' ||
        code > 127
      if (!valid) {
        return null
      }
    }
  }
  if (text.length > 253) {
    return null
  }
  return text
}

function isValidRuleSetValue(value: string): boolean {
  return value !== '' && value.length <= 128 && !hasControlChars(value) && !/[ \t\r\n,:]/.test(value)
}

/** 校验规则值并返回可操作错误；合法返回 null。 */
export function validateDnsRuleValue(kind: DNSRuleKind, rawValue: string): string | null {
  const value = rawValue.trim()
  if (!value) {
    return '请输入规则值'
  }
  if (value.toLowerCase().startsWith('geoip:')) {
    return 'GeoIP 不是 mihomo nameserver-policy 的合法 key；请改用 fallback-filter（geoip/geosite）+ fallback 组，或使用 geosite 规则匹配 GeoSite 分类'
  }
  if (kind === 'domain' || kind === 'suffix_plus' || kind === 'suffix_dot') {
    if (value.startsWith('+.') || value.startsWith('.')) {
      return '请输入裸域名（不要带 +. 或 . 前缀）；匹配类型已经决定前缀'
    }
    if (isIpLiteral(value)) {
      return '规则值必须是域名，不能是 IP；IP 分流请使用 fallback-filter.ipcidr'
    }
    if (normalizeModelDomain(value) === null) {
      return '域名格式不合法：使用裸域名（例如 example.com），不能包含协议、路径、通配符、空格或非法字符'
    }
    return null
  }
  if (kind === 'geosite') {
    if (/^geosite:/i.test(value)) {
      return '请输入不含 geosite: 前缀的 GeoSite code，例如 cn'
    }
    if (!isValidGeositeCode(value)) {
      return 'GeoSite code 不能包含空格、逗号或冒号，例如 cn、geolocation-!cn'
    }
    return null
  }
  if (kind === 'rule_set') {
    if (/^rule-set:/i.test(value)) {
      return '请输入不含 rule-set: 前缀的名称，需对应 Base rule-providers 的 key'
    }
    if (!isValidRuleSetValue(value)) {
      return 'rule-set 名称不能包含空格、逗号或冒号，应对应 Base rule-providers 的 key'
    }
    return null
  }
  return '不支持的规则类型'
}

/** 编译后的 mihomo nameserver-policy key；值非法返回 null。 */
export function compileDnsPolicyKey(kind: DNSRuleKind, rawValue: string): string | null {
  const value = rawValue.trim()
  if (validateDnsRuleValue(kind, value) !== null) {
    return null
  }
  switch (kind) {
    case 'domain':
      return value
    case 'suffix_plus':
      return `+.${value}`
    case 'suffix_dot':
      return `.${value}`
    case 'geosite':
      return `geosite:${value}`
    case 'rule_set':
      return `rule-set:${value}`
    default:
      return null
  }
}

/** 与后端 ruleDedupeKey 一致：域名大小写不敏感，geosite 忽略大小写，rule_set 区分大小写。 */
export function dnsRuleDedupeKey(kind: DNSRuleKind, rawValue: string): string | null {
  const key = compileDnsPolicyKey(kind, rawValue)
  if (key === null) {
    return null
  }
  if (kind === 'rule_set') {
    return key
  }
  if (kind === 'geosite') {
    return key.toLowerCase()
  }
  return key.toLowerCase().replace(/\.$/, '')
}

export interface DnsDuplicateRule {
  key: string
  /** 第一条声明该 key 的规则下标。 */
  firstIndex: number
  /** 重复声明该 key 的规则下标。 */
  duplicateIndex: number
}

/** 查找候选规则是否与现有规则重复（编辑时排除自身下标）。 */
export function findDuplicateDnsRule(
  rules: ReadonlyArray<{ kind: DNSRuleKind; value: string }>,
  candidate: { kind: DNSRuleKind; value: string },
  excludeIndex?: number,
): DnsDuplicateRule | null {
  const key = dnsRuleDedupeKey(candidate.kind, candidate.value)
  if (key === null) {
    return null
  }
  for (let index = 0; index < rules.length; index += 1) {
    if (index === excludeIndex) {
      continue
    }
    const rule = rules[index]
    if (!rule) {
      continue
    }
    if (dnsRuleDedupeKey(rule.kind, rule.value) === key) {
      return {
        key: compileDnsPolicyKey(candidate.kind, candidate.value) ?? key,
        firstIndex: index,
        duplicateIndex: excludeIndex ?? rules.length,
      }
    }
  }
  return null
}

/** 找出整个规则列表中的重复 key 组。 */
export function findDuplicateDnsRuleGroups(
  rules: ReadonlyArray<{ kind: DNSRuleKind; value: string }>,
): Array<{ key: string; indices: number[] }> {
  const seen = new Map<string, { key: string; indices: number[] }>()
  rules.forEach((rule, index) => {
    const dedupe = dnsRuleDedupeKey(rule.kind, rule.value)
    if (dedupe === null) {
      return
    }
    const existing = seen.get(dedupe)
    if (existing) {
      existing.indices.push(index)
      return
    }
    seen.set(dedupe, {
      key: compileDnsPolicyKey(rule.kind, rule.value) ?? dedupe,
      indices: [index],
    })
  })
  return [...seen.values()].filter((entry) => entry.indices.length > 1)
}
