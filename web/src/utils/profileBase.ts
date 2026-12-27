import type {
  BaseDNSConfig,
  BaseDNSPatch,
  BaseFallbackFilter,
  BaseFallbackFilterOverrides,
  BaseFallbackFilterPatch,
  BaseGeoIPOverrides,
  BaseGeoIPPatch,
  BaseGeoXUrlOverrides,
  BaseGeoXUrlPatch,
  ProfileBaseView,
} from '../api/types'

export interface NameserverPolicyRow {
  domain?: string
  servers?: string[]
}

export interface DNSFormValues {
  enable: boolean
  listen: string
  ipv6: boolean
  enhancedMode: 'redir-host' | 'fake-ip'
  fakeIpRange: string
  fakeIpFilter: string[]
  useHosts: boolean
  respectRules: boolean
  defaultNameserver: string[]
  nameserver: string[]
  fallback: string[]
  fallbackFilter: {
    geoip: boolean
    geoipCode: string
    ipcidr: string[]
    domain: string[]
  }
  nameserverPolicy: NameserverPolicyRow[]
}

export interface GeoIPFormValues {
  geodataMode?: 'true' | 'false'
  geodataLoader?: string
  geoAutoUpdate?: 'true' | 'false'
  geoUpdateInterval?: number | null
  geoxGeoip?: string
  geoxGeosite?: string
  geoxMmdb?: string
  geoxAsn?: string
}

const GEOX_KEYS = ['geoip', 'geosite', 'mmdb', 'asn'] as const

function sameStrings(a: readonly string[] | undefined, b: readonly string[] | undefined): boolean {
  const left = a ?? []
  const right = b ?? []
  if (left.length !== right.length) {
    return false
  }
  return left.every((value, index) => value === right[index])
}

function samePolicyMap(
  a: Record<string, string[]>,
  b: Record<string, string[]>,
): boolean {
  const aKeys = Object.keys(a)
  const bKeys = Object.keys(b)
  if (aKeys.length !== bKeys.length) {
    return false
  }
  return aKeys.every((key) => sameStrings(a[key], b[key]))
}

function sameOverrides(
  a: Record<string, unknown>,
  b: Record<string, unknown>,
): boolean {
  const keys = new Set([...Object.keys(a), ...Object.keys(b)])
  for (const key of keys) {
    if (key === 'nameserver-policy' || key === 'fallback-filter' || key === 'geox-url') {
      continue
    }
    if (a[key] !== b[key]) {
      return false
    }
  }
  return true
}

/** 把 DNS 有效配置映射为表单值；nameserver-policy 转为可增删的行。 */
export function dnsConfigToForm(dns: BaseDNSConfig): DNSFormValues {
  return {
    enable: dns.enable,
    listen: dns.listen,
    ipv6: dns.ipv6,
    enhancedMode: dns['enhanced-mode'],
    fakeIpRange: dns['fake-ip-range'],
    fakeIpFilter: [...dns['fake-ip-filter']],
    useHosts: dns['use-hosts'],
    respectRules: dns['respect-rules'],
    defaultNameserver: [...dns['default-nameserver']],
    nameserver: [...dns.nameserver],
    fallback: [...dns.fallback],
    fallbackFilter: {
      geoip: dns['fallback-filter'].geoip,
      geoipCode: dns['fallback-filter']['geoip-code'],
      ipcidr: [...dns['fallback-filter'].ipcidr],
      domain: [...dns['fallback-filter'].domain],
    },
    nameserverPolicy: Object.entries(dns['nameserver-policy']).map(([domain, servers]) => ({
      domain,
      servers: [...servers],
    })),
  }
}

function normalizePolicyMap(
  rows: NameserverPolicyRow[] | undefined,
): { map: Record<string, string[]>; error?: string } {
  const map: Record<string, string[]> = {}
  const seen = new Set<string>()
  for (const row of rows ?? []) {
    const domain = (row.domain ?? '').trim()
    const servers = (row.servers ?? []).map((server) => server.trim()).filter(Boolean)
    if (!domain && servers.length === 0) {
      return { map, error: 'nameserver-policy 存在空行，请填写域名与服务器或删除该行' }
    }
    if (!domain) {
      return { map, error: 'nameserver-policy 每行都需要填写域名' }
    }
    if (servers.length === 0) {
      return { map, error: `nameserver-policy 域名 ${domain} 至少需要一个 DNS 服务器` }
    }
    const normalized = domain.toLowerCase().replace(/\.$/, '')
    if (seen.has(normalized)) {
      return { map, error: `nameserver-policy 域名重复：${domain}` }
    }
    seen.add(normalized)
    map[domain] = servers
  }
  return { map }
}

/**
 * 构造 DNS PATCH：只发送与当前有效值不同的字段；把已覆盖字段改回模板默认时发送
 * null 删除覆盖。resetRequested 时对 Base 中每个已覆盖的可编辑字段发送 null。
 */
export function buildDNSPatch(
  values: DNSFormValues,
  view: ProfileBaseView,
  resetRequested: boolean,
): { patch: BaseDNSPatch; error?: string } {
  const patch: BaseDNSPatch = {}
  const overrides = view.dns.overrides

  if (resetRequested) {
    const topKeys = [
      'enable',
      'listen',
      'ipv6',
      'enhanced-mode',
      'fake-ip-range',
      'fake-ip-filter',
      'use-hosts',
      'respect-rules',
      'default-nameserver',
      'nameserver',
      'fallback',
    ] as const
    for (const key of topKeys) {
      if (overrides[key] !== undefined) {
        patch[key] = null
      }
    }
    if (overrides['fallback-filter'] !== undefined) {
      const nested: BaseFallbackFilterPatch = {}
      const filter = overrides['fallback-filter']
      for (const key of ['geoip', 'geoip-code', 'ipcidr', 'domain'] as const) {
        if (filter[key] !== undefined) {
          nested[key] = null
        }
      }
      if (Object.keys(nested).length > 0) {
        patch['fallback-filter'] = nested
      }
    }
    if (overrides['nameserver-policy'] !== undefined) {
      patch['nameserver-policy'] = null
    }
    return { patch }
  }

  const effective = view.dns.effective
  const defaults = view.dns.defaults
  const diff = <T,>(
    current: T,
    original: T,
    defaultValue: T,
    wasOverridden: boolean,
    equals: (a: T, b: T) => boolean = (a, b) => a === b,
  ): T | null | undefined => {
    if (equals(current, original)) {
      return undefined
    }
    if (wasOverridden && equals(current, defaultValue)) {
      return null
    }
    return current
  }

  const enable = diff(values.enable, effective.enable, defaults.enable, overrides.enable !== undefined)
  if (enable !== undefined) patch.enable = enable
  const listen = diff(values.listen, effective.listen, defaults.listen, overrides.listen !== undefined)
  if (listen !== undefined) patch.listen = listen
  const ipv6 = diff(values.ipv6, effective.ipv6, defaults.ipv6, overrides.ipv6 !== undefined)
  if (ipv6 !== undefined) patch.ipv6 = ipv6
  const enhancedMode = diff(
    values.enhancedMode,
    effective['enhanced-mode'],
    defaults['enhanced-mode'],
    overrides['enhanced-mode'] !== undefined,
  )
  if (enhancedMode !== undefined) patch['enhanced-mode'] = enhancedMode
  const fakeIpRange = diff(
    values.fakeIpRange,
    effective['fake-ip-range'],
    defaults['fake-ip-range'],
    overrides['fake-ip-range'] !== undefined,
  )
  if (fakeIpRange !== undefined) patch['fake-ip-range'] = fakeIpRange
  const fakeIpFilter = diff(
    values.fakeIpFilter ?? [],
    effective['fake-ip-filter'],
    defaults['fake-ip-filter'],
    overrides['fake-ip-filter'] !== undefined,
    sameStrings,
  )
  if (fakeIpFilter !== undefined) patch['fake-ip-filter'] = fakeIpFilter
  const useHosts = diff(values.useHosts, effective['use-hosts'], defaults['use-hosts'], overrides['use-hosts'] !== undefined)
  if (useHosts !== undefined) patch['use-hosts'] = useHosts
  const respectRules = diff(
    values.respectRules,
    effective['respect-rules'],
    defaults['respect-rules'],
    overrides['respect-rules'] !== undefined,
  )
  if (respectRules !== undefined) patch['respect-rules'] = respectRules
  const defaultNameserver = diff(
    values.defaultNameserver ?? [],
    effective['default-nameserver'],
    defaults['default-nameserver'],
    overrides['default-nameserver'] !== undefined,
    sameStrings,
  )
  if (defaultNameserver !== undefined) patch['default-nameserver'] = defaultNameserver
  const nameserver = diff(
    values.nameserver ?? [],
    effective.nameserver,
    defaults.nameserver,
    overrides.nameserver !== undefined,
    sameStrings,
  )
  if (nameserver !== undefined) patch.nameserver = nameserver
  const fallback = diff(
    values.fallback ?? [],
    effective.fallback,
    defaults.fallback,
    overrides.fallback !== undefined,
    sameStrings,
  )
  if (fallback !== undefined) patch.fallback = fallback

  const filterValues = values.fallbackFilter
  const filterEffective: BaseFallbackFilter = effective['fallback-filter']
  const filterDefaults: BaseFallbackFilter = defaults['fallback-filter']
  const filterOverrides: BaseFallbackFilterOverrides | undefined = overrides['fallback-filter']
  const nested: BaseFallbackFilterPatch = {}
  const geoip = diff(
    filterValues.geoip,
    filterEffective.geoip,
    filterDefaults.geoip,
    filterOverrides?.geoip !== undefined,
  )
  if (geoip !== undefined) nested.geoip = geoip
  const geoipCode = diff(
    filterValues.geoipCode,
    filterEffective['geoip-code'],
    filterDefaults['geoip-code'],
    filterOverrides?.['geoip-code'] !== undefined,
  )
  if (geoipCode !== undefined) nested['geoip-code'] = geoipCode
  const ipcidr = diff(
    filterValues.ipcidr ?? [],
    filterEffective.ipcidr,
    filterDefaults.ipcidr,
    filterOverrides?.ipcidr !== undefined,
    sameStrings,
  )
  if (ipcidr !== undefined) nested.ipcidr = ipcidr
  const domain = diff(
    filterValues.domain ?? [],
    filterEffective.domain,
    filterDefaults.domain,
    filterOverrides?.domain !== undefined,
    sameStrings,
  )
  if (domain !== undefined) nested.domain = domain
  if (Object.keys(nested).length > 0) {
    patch['fallback-filter'] = nested
  }

  const policy = normalizePolicyMap(values.nameserverPolicy)
  if (policy.error) {
    return { patch, error: policy.error }
  }
  const policyOverrides = overrides['nameserver-policy']
  if (!samePolicyMap(policy.map, effective['nameserver-policy'])) {
    if (policyOverrides !== undefined && Object.keys(policy.map).length === 0) {
      patch['nameserver-policy'] = null
    } else {
      patch['nameserver-policy'] = policy.map
    }
  }
  return { patch }
}

/** 把 GeoIP 覆盖映射为表单值；未覆盖字段为空，由 placeholder 展示内核默认。 */
export function geoIPOverridesToForm(overrides: BaseGeoIPOverrides): GeoIPFormValues {
  const geox: BaseGeoXUrlOverrides = overrides['geox-url'] ?? {}
  const boolText = (value: boolean | undefined): 'true' | 'false' | undefined =>
    value === undefined ? undefined : value ? 'true' : 'false'
  return {
    geodataMode: boolText(overrides['geodata-mode']),
    geodataLoader: overrides['geodata-loader'],
    geoAutoUpdate: boolText(overrides['geo-auto-update']),
    geoUpdateInterval: overrides['geo-update-interval'],
    geoxGeoip: geox.geoip,
    geoxGeosite: geox.geosite,
    geoxMmdb: geox.mmdb,
    geoxAsn: geox.asn,
  }
}

/** 把 GeoIP 表单值转换为覆盖对象（用于恢复默认时的空值比较）。 */
export function geoIPFormToOverrides(values: GeoIPFormValues): BaseGeoIPOverrides {
  const clean = (value: string | undefined) => {
    const trimmed = (value ?? '').trim()
    return trimmed === '' ? undefined : trimmed
  }
  const overrides: BaseGeoIPOverrides = {}
  if (values.geodataMode !== undefined) overrides['geodata-mode'] = values.geodataMode === 'true'
  const loader = clean(values.geodataLoader)
  if (loader === 'memconservative' || loader === 'memc' || loader === 'standard') {
    overrides['geodata-loader'] = loader
  }
  if (values.geoAutoUpdate !== undefined) {
    overrides['geo-auto-update'] = values.geoAutoUpdate === 'true'
  }
  if (values.geoUpdateInterval !== undefined && values.geoUpdateInterval !== null) {
    overrides['geo-update-interval'] = values.geoUpdateInterval
  }
  const geox: BaseGeoXUrlOverrides = {}
  if (clean(values.geoxGeoip)) geox.geoip = clean(values.geoxGeoip)
  if (clean(values.geoxGeosite)) geox.geosite = clean(values.geoxGeosite)
  if (clean(values.geoxMmdb)) geox.mmdb = clean(values.geoxMmdb)
  if (clean(values.geoxAsn)) geox.asn = clean(values.geoxAsn)
  if (Object.keys(geox).length > 0) overrides['geox-url'] = geox
  return overrides
}

function sameGeoOverrides(a: BaseGeoIPOverrides, b: BaseGeoIPOverrides): boolean {
  if (!sameOverrides(a as Record<string, unknown>, b as Record<string, unknown>)) {
    return false
  }
  if ((a['geox-url'] === undefined) !== (b['geox-url'] === undefined)) {
    return false
  }
  for (const key of GEOX_KEYS) {
    if (a['geox-url']?.[key] !== b['geox-url']?.[key]) {
      return false
    }
  }
  return true
}

/**
 * 构造 GeoIP PATCH：空值表示删除 Base 覆盖（回退到内核默认），非空值写入覆盖。
 * resetRequested 时对 Base 中每个已覆盖字段发送 null。
 */
export function buildGeoIPPatch(
  values: GeoIPFormValues,
  view: ProfileBaseView,
  resetRequested: boolean,
): BaseGeoIPPatch {
  const overrides = view.geoip.overrides
  const patch: BaseGeoIPPatch = {}

  if (resetRequested) {
    if (overrides['geodata-mode'] !== undefined) patch['geodata-mode'] = null
    if (overrides['geodata-loader'] !== undefined) patch['geodata-loader'] = null
    if (overrides['geo-auto-update'] !== undefined) patch['geo-auto-update'] = null
    if (overrides['geo-update-interval'] !== undefined) patch['geo-update-interval'] = null
    if (overrides['geox-url'] !== undefined) {
      const nested: BaseGeoXUrlPatch = {}
      for (const key of GEOX_KEYS) {
        if (overrides['geox-url'][key] !== undefined) {
          nested[key] = null
        }
      }
      if (Object.keys(nested).length > 0) {
        patch['geox-url'] = nested
      }
    }
    return patch
  }

  const current = geoIPFormToOverrides(values)
  if (sameGeoOverrides(current, overrides)) {
    return patch
  }
  if (overrides['geodata-mode'] !== undefined) {
    patch['geodata-mode'] = current['geodata-mode'] ?? null
  } else if (current['geodata-mode'] !== undefined) {
    patch['geodata-mode'] = current['geodata-mode']
  }
  if (overrides['geodata-loader'] !== undefined) {
    patch['geodata-loader'] = current['geodata-loader'] ?? null
  } else if (current['geodata-loader'] !== undefined) {
    patch['geodata-loader'] = current['geodata-loader']
  }
  if (overrides['geo-auto-update'] !== undefined) {
    patch['geo-auto-update'] = current['geo-auto-update'] ?? null
  } else if (current['geo-auto-update'] !== undefined) {
    patch['geo-auto-update'] = current['geo-auto-update']
  }
  if (overrides['geo-update-interval'] !== undefined) {
    patch['geo-update-interval'] = current['geo-update-interval'] ?? null
  } else if (current['geo-update-interval'] !== undefined) {
    patch['geo-update-interval'] = current['geo-update-interval']
  }
  const currentGeox = current['geox-url'] ?? {}
  const overrideGeox = overrides['geox-url']
  const nested: BaseGeoXUrlPatch = {}
  for (const key of GEOX_KEYS) {
    if (overrideGeox?.[key] !== undefined) {
      nested[key] = currentGeox[key] ?? null
    } else if (currentGeox[key] !== undefined) {
      nested[key] = currentGeox[key]
    }
  }
  if (Object.keys(nested).length > 0) {
    patch['geox-url'] = nested
  }
  return patch
}
