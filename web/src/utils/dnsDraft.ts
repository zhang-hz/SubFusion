import type {
  DNSAdvanced,
  DNSGroup,
  DNSPolicy,
  DNSProfile,
  DNSRule,
  DNSSource,
  DNSView,
  ProfileDNSUpdate,
} from '../api/types'
import {
  findDuplicateDnsRuleGroups,
  hasControlChars,
  isValidDefaultNameserverEntry,
  isValidDnsListen,
  isValidFallbackDomainPattern,
  isValidGeositeCode,
  isValidIPv4Prefix,
  isValidIPv6Prefix,
  parseCidr,
  validateDnsRuleValue,
  validateDnsServer,
} from './dnsModel'

/** 可编辑的高级 DNS 字段；与后端 dnsAdvancedKeys 对齐。 */
export const DNS_ADVANCED_KEYS = [
  'enable',
  'prefer-h3',
  'ipv6',
  'ipv6-timeout',
  'use-hosts',
  'use-system-hosts',
  'respect-rules',
  'fallback-filter',
  'fallback-lazy-query',
  'listen',
  'listen-routing-mark',
  'enhanced-mode',
  'fake-ip-range',
  'fake-ip-range6',
  'fake-ip-filter',
  'fake-ip-filter-mode',
  'fake-ip-ttl',
  'cache-algorithm',
  'cache-max-size',
  'direct-nameserver-follow-policy',
] as const

export type DnsRoleKey =
  | 'nameserver'
  | 'fallback'
  | 'default-nameserver'
  | 'direct-nameserver'

export interface DnsRoleMeta {
  key: DnsRoleKey
  field:
    | 'nameserver_group'
    | 'fallback_group'
    | 'default_nameserver_group'
    | 'direct_nameserver_group'
  label: string
  /** 编译到的 mihomo 字段。 */
  compiledField: string
  required: boolean
  help: string
}

export const DNS_ROLES: readonly DnsRoleMeta[] = [
  {
    key: 'nameserver',
    field: 'nameserver_group',
    label: 'nameserver 组',
    compiledField: 'dns.nameserver',
    required: true,
    help: '必填；常规 DNS 解析使用的组。组内源按顺序展开为 dns.nameserver。',
  },
  {
    key: 'fallback',
    field: 'fallback_group',
    label: 'fallback 组',
    compiledField: 'dns.fallback',
    required: false,
    help: '可空；不选则省略 dns.fallback。与 fallback-filter 配合实现 GeoIP/GeoSite 分流。',
  },
  {
    key: 'default-nameserver',
    field: 'default_nameserver_group',
    label: 'default-nameserver 组',
    compiledField: 'dns.default-nameserver',
    required: false,
    help: '可空；不选则省略。组内源必须是纯 IP（可带协议/端口）或 system，用于解析其他 DNS 服务器地址。',
  },
  {
    key: 'direct-nameserver',
    field: 'direct_nameserver_group',
    label: 'direct-nameserver 组',
    compiledField: 'dns.direct-nameserver',
    required: false,
    help: '可空；不选则省略 dns.direct-nameserver（直连解析使用的 DNS）。',
  },
]

export interface DnsFallbackFilterForm {
  geoip: boolean
  'geoip-code': string
  geosite: string[]
  ipcidr: string[]
  domain: string[]
}

export interface DnsAdvancedFormValues {
  enable: boolean
  'prefer-h3': boolean
  ipv6: boolean
  'ipv6-timeout': number
  'use-hosts': boolean
  'use-system-hosts': boolean
  'respect-rules': boolean
  'fallback-filter': DnsFallbackFilterForm
  'fallback-lazy-query': boolean
  listen: string
  'listen-routing-mark': number
  'enhanced-mode': 'redir-host' | 'fake-ip'
  'fake-ip-range': string
  'fake-ip-range6': string
  'fake-ip-filter': string[]
  'fake-ip-filter-mode': 'blacklist' | 'whitelist' | 'rule'
  'fake-ip-ttl': number
  'cache-algorithm': '' | 'lru' | 'arc'
  'cache-max-size': number
  'direct-nameserver-follow-policy': boolean
}

/** 页面编辑中的完整 DNS 草稿：模型（源/分组/策略）+ 高级字段。 */
export interface DnsDraft {
  sources: DNSSource[]
  groups: DNSGroup[]
  policy: DNSPolicy
  advanced: DnsAdvancedFormValues
  /** Base 中保留但不在表单中展示的未知 DNS 字段名；保存时不发送、原样保留。 */
  unknownAdvancedKeys: string[]
}

export type DnsSection = 'sources' | 'groups' | 'policy' | 'advanced'

export interface DnsValidationIssue {
  section: DnsSection
  message: string
}

export const DNS_SECTION_LABELS: Record<DnsSection, string> = {
  sources: 'DNS 源',
  groups: 'DNS 分组',
  policy: 'DNS 策略',
  advanced: '高级',
}

export function emptyDnsAdvanced(): DnsAdvancedFormValues {
  return {
    enable: true,
    'prefer-h3': false,
    ipv6: false,
    'ipv6-timeout': 100,
    'use-hosts': true,
    'use-system-hosts': true,
    'respect-rules': false,
    'fallback-filter': {
      geoip: true,
      'geoip-code': 'CN',
      geosite: [],
      ipcidr: [],
      domain: [],
    },
    'fallback-lazy-query': false,
    listen: '',
    'listen-routing-mark': 0,
    'enhanced-mode': 'fake-ip',
    'fake-ip-range': '198.18.0.1/16',
    'fake-ip-range6': '',
    'fake-ip-filter': [],
    'fake-ip-filter-mode': 'blacklist',
    'fake-ip-ttl': 1,
    'cache-algorithm': '',
    'cache-max-size': 4096,
    'direct-nameserver-follow-policy': false,
  }
}

function copyList(value: readonly string[] | undefined): string[] {
  return [...(value ?? [])]
}

/**
 * 从 GET /dns 视图构造草稿。模型与高级字段深拷贝；高级字段缺失时回退内置模板默认，
 * 未知 DNS 字段只记录 key（保存时不覆盖，由后端原样保留）。
 */
export function draftFromView(view: DNSView): DnsDraft {
  const model = view.model
  const policy = model.policy
  const advanced = view.advanced
  const fallbackFilter = advanced['fallback-filter']
  const defaults = emptyDnsAdvanced()
  const known = new Set<string>(DNS_ADVANCED_KEYS)
  const unknownAdvancedKeys = Object.keys(advanced)
    .filter((key) => !known.has(key))
    .sort()
  return {
    sources: (model.sources ?? []).map((source) => ({
      id: source.id,
      name: source.name,
      server: source.server,
    })),
    groups: (model.groups ?? []).map((group) => ({
      id: group.id,
      name: group.name,
      sources: [...group.sources],
    })),
    policy: {
      nameserver_group: policy.nameserver_group ?? '',
      fallback_group: policy.fallback_group ?? '',
      default_nameserver_group: policy.default_nameserver_group ?? '',
      direct_nameserver_group: policy.direct_nameserver_group ?? '',
      rules: (policy.rules ?? []).map((rule) => ({
        kind: rule.kind,
        value: rule.value,
        group: rule.group,
      })),
    },
    advanced: {
      enable: advanced.enable ?? defaults.enable,
      'prefer-h3': advanced['prefer-h3'] ?? defaults['prefer-h3'],
      ipv6: advanced.ipv6 ?? defaults.ipv6,
      'ipv6-timeout': advanced['ipv6-timeout'] ?? defaults['ipv6-timeout'],
      'use-hosts': advanced['use-hosts'] ?? defaults['use-hosts'],
      'use-system-hosts': advanced['use-system-hosts'] ?? defaults['use-system-hosts'],
      'respect-rules': advanced['respect-rules'] ?? defaults['respect-rules'],
      'fallback-filter': {
        geoip: fallbackFilter?.geoip ?? defaults['fallback-filter'].geoip,
        'geoip-code': fallbackFilter?.['geoip-code'] ?? defaults['fallback-filter']['geoip-code'],
        geosite: copyList(fallbackFilter?.geosite ?? defaults['fallback-filter'].geosite),
        ipcidr: copyList(fallbackFilter?.ipcidr ?? defaults['fallback-filter'].ipcidr),
        domain: copyList(fallbackFilter?.domain ?? defaults['fallback-filter'].domain),
      },
      'fallback-lazy-query': advanced['fallback-lazy-query'] ?? defaults['fallback-lazy-query'],
      listen: advanced.listen ?? defaults.listen,
      'listen-routing-mark':
        advanced['listen-routing-mark'] ?? defaults['listen-routing-mark'],
      'enhanced-mode': advanced['enhanced-mode'] ?? defaults['enhanced-mode'],
      'fake-ip-range': advanced['fake-ip-range'] ?? defaults['fake-ip-range'],
      'fake-ip-range6': advanced['fake-ip-range6'] ?? defaults['fake-ip-range6'],
      'fake-ip-filter': copyList(advanced['fake-ip-filter'] ?? defaults['fake-ip-filter']),
      'fake-ip-filter-mode':
        advanced['fake-ip-filter-mode'] ?? defaults['fake-ip-filter-mode'],
      'fake-ip-ttl': advanced['fake-ip-ttl'] ?? defaults['fake-ip-ttl'],
      'cache-algorithm': advanced['cache-algorithm'] ?? defaults['cache-algorithm'],
      'cache-max-size': advanced['cache-max-size'] ?? defaults['cache-max-size'],
      'direct-nameserver-follow-policy':
        advanced['direct-nameserver-follow-policy'] ??
        defaults['direct-nameserver-follow-policy'],
    },
    unknownAdvancedKeys,
  }
}

function cleanList(values: readonly string[]): string[] {
  return values
    .map((value) => value.trim())
    .filter((value) => value !== '')
}

/**
 * 构造 PUT /api/profiles/:id/dns 的完整请求体：完整 model + 全部已知 advanced 字段。
 * 未知 DNS 字段不发送，由后端保留原值；数组字段 trim 并丢弃空项（与后端一致）。
 */
export function buildDnsUpdate(draft: DnsDraft): ProfileDNSUpdate {
  const advanced: DNSAdvanced = {
    enable: draft.advanced.enable,
    'prefer-h3': draft.advanced['prefer-h3'],
    ipv6: draft.advanced.ipv6,
    'ipv6-timeout': draft.advanced['ipv6-timeout'],
    'use-hosts': draft.advanced['use-hosts'],
    'use-system-hosts': draft.advanced['use-system-hosts'],
    'respect-rules': draft.advanced['respect-rules'],
    'fallback-filter': {
      geoip: draft.advanced['fallback-filter'].geoip,
      'geoip-code': draft.advanced['fallback-filter']['geoip-code'].trim(),
      geosite: cleanList(draft.advanced['fallback-filter'].geosite),
      ipcidr: cleanList(draft.advanced['fallback-filter'].ipcidr),
      domain: cleanList(draft.advanced['fallback-filter'].domain),
    },
    'fallback-lazy-query': draft.advanced['fallback-lazy-query'],
    listen: draft.advanced.listen.trim(),
    'listen-routing-mark': draft.advanced['listen-routing-mark'],
    'enhanced-mode': draft.advanced['enhanced-mode'],
    'fake-ip-range': draft.advanced['fake-ip-range'].trim(),
    'fake-ip-range6': draft.advanced['fake-ip-range6'].trim(),
    'fake-ip-filter': cleanList(draft.advanced['fake-ip-filter']),
    'fake-ip-filter-mode': draft.advanced['fake-ip-filter-mode'],
    'fake-ip-ttl': draft.advanced['fake-ip-ttl'],
    'cache-algorithm': draft.advanced['cache-algorithm'],
    'cache-max-size': draft.advanced['cache-max-size'],
    'direct-nameserver-follow-policy': draft.advanced['direct-nameserver-follow-policy'],
  }
  const model: DNSProfile = {
    version: 1,
    sources: draft.sources.map((source) => ({
      id: source.id.trim(),
      name: source.name.trim(),
      server: source.server.trim(),
    })),
    groups: draft.groups.map((group) => ({
      id: group.id.trim(),
      name: group.name.trim(),
      sources: [...group.sources],
    })),
    policy: {
      nameserver_group: draft.policy.nameserver_group,
      fallback_group: draft.policy.fallback_group,
      default_nameserver_group: draft.policy.default_nameserver_group,
      direct_nameserver_group: draft.policy.direct_nameserver_group,
      rules: draft.policy.rules.map((rule) => ({
        kind: rule.kind,
        value: rule.value.trim(),
        group: rule.group,
      })),
    },
  }
  return { model, advanced }
}

export function serializeDnsDraft(draft: DnsDraft): string {
  return JSON.stringify(draft)
}

/** 生成下一个未被占用的实体 ID（如 s1、g2）；保留派生模型的既有 ID 空间。 */
export function nextDnsEntityId(prefix: 's' | 'g', existing: readonly string[]): string {
  let max = 0
  const pattern = new RegExp(`^${prefix}(\\d+)$`)
  for (const id of existing) {
    const match = pattern.exec(id)
    if (match) {
      max = Math.max(max, Number(match[1]))
    }
  }
  let next = max + 1
  while (existing.includes(`${prefix}${next}`)) {
    next += 1
  }
  return `${prefix}${next}`
}

export function nextDnsSourceId(sources: readonly DNSSource[]): string {
  return nextDnsEntityId(
    's',
    sources.map((source) => source.id),
  )
}

export function nextDnsGroupId(groups: readonly DNSGroup[]): string {
  return nextDnsEntityId(
    'g',
    groups.map((group) => group.id),
  )
}

export function sourceGroups(
  groups: readonly DNSGroup[],
  sourceId: string,
): DNSGroup[] {
  return groups.filter((group) => group.sources.includes(sourceId))
}

export interface GroupReferences {
  roles: DnsRoleMeta[]
  ruleCount: number
}

/** 分组当前被策略角色/规则引用的位置；删除分组与角色组展示共用。 */
export function groupReferences(policy: DNSPolicy, groupId: string): GroupReferences {
  const roles = DNS_ROLES.filter((role) => policy[role.field] === groupId)
  const ruleCount = policy.rules.filter((rule) => rule.group === groupId).length
  return { roles, ruleCount }
}

export function sourceById(
  sources: readonly DNSSource[],
  id: string,
): DNSSource | undefined {
  return sources.find((source) => source.id === id)
}

export function groupById(groups: readonly DNSGroup[], id: string): DNSGroup | undefined {
  return groups.find((group) => group.id === id)
}

/** 分组中不能用于 default-nameserver 的源（纯 IP 或 system 之外）。 */
export function defaultNameserverProblems(
  group: DNSGroup | undefined,
  sources: readonly DNSSource[],
): DNSSource[] {
  if (!group) {
    return []
  }
  const problems: DNSSource[] = []
  for (const sourceId of group.sources) {
    const source = sourceById(sources, sourceId)
    if (!source) {
      continue
    }
    if (!isValidDefaultNameserverEntry(source.server)) {
      problems.push(source)
    }
  }
  return problems
}

/** 判断一个源能否用于 default-nameserver（用于源表格/策略提示）。 */
export function isDefaultNameserverSource(source: DNSSource): boolean {
  return isValidDefaultNameserverEntry(source.server)
}

/**
 * 保存前校验：镜像后端 DNS 模型与高级字段约束，返回分区的可操作问题列表。
 * 空列表表示可提交；后端仍会做最终校验（如 rule_set 对应的 rule-provider 是否存在）。
 */
export function validateDnsDraft(draft: DnsDraft): DnsValidationIssue[] {
  const issues: DnsValidationIssue[] = []
  const add = (section: DnsSection, message: string): void => {
    issues.push({ section, message })
  }

  /* DNS 源 */
  if (draft.sources.length === 0) {
    add('sources', '至少需要一个 DNS 源；nameserver 角色组不能为空')
  }
  const sourceIds = new Set<string>()
  const sourceNames = new Map<string, number>()
  draft.sources.forEach((source, index) => {
    const label = source.name.trim() || `第 ${index + 1} 个源`
    const id = source.id.trim()
    const name = source.name.trim()
    if (!id) {
      add('sources', `DNS 源 ${index + 1} 缺少 id`)
    } else if (hasControlChars(id)) {
      add('sources', `DNS 源 ${index + 1} 的 id 包含控制字符`)
    } else if (sourceIds.has(id)) {
      add('sources', `DNS 源 id「${id}」重复`)
    } else {
      sourceIds.add(id)
    }
    if (!name) {
      add('sources', `DNS 源 ${index + 1} 缺少名称`)
    } else if (hasControlChars(name)) {
      add('sources', `DNS 源「${label}」的名称包含控制字符`)
    } else if (sourceNames.has(name)) {
      add('sources', `DNS 源名称「${name}」重复`)
    } else {
      sourceNames.set(name, index)
    }
    const server = source.server.trim()
    if (!server) {
      add('sources', `DNS 源「${label}」缺少 server 字符串`)
      return
    }
    const serverError = validateDnsServer(server)
    if (serverError) {
      add('sources', `DNS 源「${label}」的 server 不合法：${serverError}`)
    }
  })

  /* DNS 分组 */
  const groupIds = new Set<string>()
  const groupNames = new Map<string, number>()
  draft.groups.forEach((group, index) => {
    const id = group.id.trim()
    const name = group.name.trim()
    const label = name || `第 ${index + 1} 个分组`
    if (!id) {
      add('groups', `DNS 分组 ${index + 1} 缺少 id`)
    } else if (hasControlChars(id)) {
      add('groups', `DNS 分组 ${index + 1} 的 id 包含控制字符`)
    } else if (groupIds.has(id)) {
      add('groups', `DNS 分组 id「${id}」重复`)
    } else {
      groupIds.add(id)
    }
    if (!name) {
      add('groups', `DNS 分组 ${index + 1} 缺少名称`)
    } else if (hasControlChars(name)) {
      add('groups', `DNS 分组「${label}」的名称包含控制字符`)
    } else if (groupNames.has(name)) {
      add('groups', `DNS 分组名称「${name}」重复`)
    } else {
      groupNames.set(name, index)
    }
    if (group.sources.length === 0) {
      add('groups', `分组「${label}」至少需要一个源`)
    }
    const seen = new Set<string>()
    for (const sourceId of group.sources) {
      const source = sourceById(draft.sources, sourceId)
      if (!source) {
        add('groups', `分组「${label}」引用了不存在的源「${sourceId}」`)
        continue
      }
      if (seen.has(sourceId)) {
        add('groups', `分组「${label}」重复包含源「${source.name}」`)
      }
      seen.add(sourceId)
    }
  })

  /* DNS 策略 */
  const policy = draft.policy
  const roleGroupValid = (role: DnsRoleMeta): boolean => {
    const groupId = policy[role.field]
    if (!groupId) {
      if (role.required) {
        add('policy', `${role.label}必须选择一个分组（编译为 ${role.compiledField}）`)
      }
      return false
    }
    if (!groupIds.has(groupId)) {
      add('policy', `${role.label}引用了不存在的分组「${groupId}」`)
      return false
    }
    return true
  }
  for (const role of DNS_ROLES) {
    roleGroupValid(role)
  }
  if (policy.default_nameserver_group && groupIds.has(policy.default_nameserver_group)) {
    const group = groupById(draft.groups, policy.default_nameserver_group)
    const problems = defaultNameserverProblems(group, draft.sources)
    if (problems.length > 0) {
      const detail = problems.map((source) => `${source.name}（${source.server}）`).join('、')
      add(
        'policy',
        `default-nameserver 组「${group?.name ?? policy.default_nameserver_group}」包含不能用作默认解析器的源：${detail}；该角色只接受纯 IP（可带协议/端口）或 system`,
      )
    }
  }
  policy.rules.forEach((rule, index) => {
    const valueError = validateDnsRuleValue(rule.kind, rule.value)
    if (valueError) {
      add('policy', `规则 #${index + 1}（${rule.kind}）：${valueError}`)
    }
    if (!rule.group) {
      add('policy', `规则 #${index + 1} 必须选择目标分组`)
    } else if (!groupIds.has(rule.group)) {
      add('policy', `规则 #${index + 1} 引用了不存在的分组「${rule.group}」`)
    }
  })
  for (const duplicate of findDuplicateDnsRuleGroups(policy.rules)) {
    const positions = duplicate.indices.map((index) => `#${index + 1}`).join('、')
    add(
      'policy',
      `规则 ${positions} 声明了重复的 nameserver-policy key「${duplicate.key}」；重复 key 会被拒绝，请合并或删除`,
    )
  }

  /* 高级 */
  const advanced = draft.advanced
  const nonNegativeIntFields: Array<[keyof DnsAdvancedFormValues, string]> = [
    ['ipv6-timeout', 'ipv6-timeout'],
    ['listen-routing-mark', 'listen-routing-mark'],
    ['fake-ip-ttl', 'fake-ip-ttl'],
    ['cache-max-size', 'cache-max-size'],
  ]
  for (const [field, label] of nonNegativeIntFields) {
    const value = advanced[field]
    if (typeof value !== 'number' || !Number.isInteger(value) || value < 0) {
      add('advanced', `${label} 必须是非负整数`)
    }
  }
  if (!['redir-host', 'fake-ip'].includes(advanced['enhanced-mode'])) {
    add('advanced', 'enhanced-mode 只能是 fake-ip 或 redir-host')
  }
  if (!isValidIPv4Prefix(advanced['fake-ip-range'])) {
    add('advanced', 'fake-ip-range 必须是 IPv4 CIDR，例如 198.18.0.1/16')
  }
  if (advanced['fake-ip-range6'].trim() !== '' && !isValidIPv6Prefix(advanced['fake-ip-range6'])) {
    add('advanced', 'fake-ip-range6 必须为空或 IPv6 CIDR')
  }
  if (!['blacklist', 'whitelist', 'rule'].includes(advanced['fake-ip-filter-mode'])) {
    add('advanced', 'fake-ip-filter-mode 只能是 blacklist、whitelist 或 rule')
  }
  if (!['', 'lru', 'arc'].includes(advanced['cache-algorithm'])) {
    add('advanced', 'cache-algorithm 只能是空（默认）、lru 或 arc')
  }
  if (!isValidDnsListen(advanced.listen)) {
    add('advanced', 'listen 必须为空或 host:port（端口 1-65535），例如 0.0.0.0:7874')
  }
  const filter = advanced['fallback-filter']
  // fallback-filter 在「DNS 策略」页编辑，问题归入 policy 子页以便保存时定位。
  if (filter.geoip && !filter['geoip-code'].trim()) {
    add('policy', 'fallback-filter.geoip-code 不能为空（例如 CN）')
  }
  for (const raw of filter.geosite) {
    const value = raw.trim()
    if (value === '') {
      continue
    }
    if (!isValidGeositeCode(value)) {
      add('policy', `fallback-filter.geosite 条目「${value}」不是合法的 GeoSite code`)
    }
  }
  for (const raw of filter.ipcidr) {
    const value = raw.trim()
    if (value === '') {
      continue
    }
    if (parseCidr(value) === null) {
      add('policy', `fallback-filter.ipcidr 条目「${value}」不是合法的 CIDR 前缀`)
    }
  }
  for (const raw of filter.domain) {
    const value = raw.trim()
    if (value === '') {
      continue
    }
    if (!isValidFallbackDomainPattern(value)) {
      add('policy', `fallback-filter.domain 条目「${value}」不能为空且不能包含空白或 /`)
    }
  }
  return issues
}

/** 规则值校验提示：给规则编辑器/策略页共用的 GeoIP 引导。 */
export function isGeoipRuleValue(value: string): boolean {
  return value.trim().toLowerCase().startsWith('geoip:')
}

/** 角色组选项：label 附带成员数，便于在策略页识别。 */
export function groupSelectOptions(groups: readonly DNSGroup[]): Array<{
  value: string
  label: string
}> {
  return groups.map((group) => ({
    value: group.id,
    label: `${group.name}（${group.sources.length} 个源）`,
  }))
}

/** 判断规则列表是否存在重复 key（策略页实时提示）。 */
export function hasDuplicateRuleKeys(rules: readonly DNSRule[]): boolean {
  return findDuplicateDnsRuleGroups(rules).length > 0
}
