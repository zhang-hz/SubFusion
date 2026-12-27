import { installApiMock, type ApiMockRoute } from './apiMock'

export const GEOX_DEFAULTS = {
  geoip: 'https://github.com/MetaCubeX/meta-rules-dat/releases/download/latest/geoip.dat',
  geosite: 'https://github.com/MetaCubeX/meta-rules-dat/releases/download/latest/geosite.dat',
  mmdb: 'https://github.com/MetaCubeX/meta-rules-dat/releases/download/latest/geoip.metadb',
  asn: 'https://github.com/MetaCubeX/meta-rules-dat/releases/download/latest/GeoLite2-ASN.mmdb',
}

export const DNS_DEFAULTS = {
  enable: true,
  listen: '',
  ipv6: false,
  'enhanced-mode': 'fake-ip' as const,
  'fake-ip-range': '198.18.0.1/16',
  'fake-ip-filter': ['+.lan', '*.local'],
  'use-hosts': true,
  'respect-rules': false,
  'default-nameserver': ['223.5.5.5', '119.29.29.29'],
  nameserver: ['https://dns.alidns.com/dns-query', 'https://doh.pub/dns-query'],
  fallback: [] as string[],
  'fallback-filter': {
    geoip: true,
    'geoip-code': 'CN',
    ipcidr: [] as string[],
    domain: [] as string[],
  },
  'nameserver-policy': {} as Record<string, string[]>,
}

export const GEOIP_DEFAULTS = {
  'geodata-mode': false,
  'geodata-loader': 'memconservative',
  'geo-auto-update': false,
  'geo-update-interval': 24,
  'geox-url': GEOX_DEFAULTS,
}

export interface BaseViewOverrides {
  base?: string
  dnsOverrides?: Record<string, unknown>
  geoOverrides?: Record<string, unknown>
  ignoredManaged?: string[]
}

export function baseView(overrides: BaseViewOverrides = {}, profileId = 'router') {
  const dnsOverrides = overrides.dnsOverrides ?? {}
  const geoOverrides = overrides.geoOverrides ?? {}
  return {
    profile_id: profileId,
    base: overrides.base ?? 'mixed-port: 7891\nalpha-section:\n  keep: true\n',
    dns: {
      effective: { ...DNS_DEFAULTS, ...dnsOverrides },
      overrides: dnsOverrides,
      defaults: DNS_DEFAULTS,
    },
    geoip: {
      effective: { ...GEOIP_DEFAULTS, ...geoOverrides },
      overrides: geoOverrides,
      defaults: GEOIP_DEFAULTS,
    },
    managed_dns: {
      keys: ['dns.proxy-server-nameserver', 'dns.proxy-server-nameserver-policy'],
      ignored: overrides.ignoredManaged ?? [],
    },
  }
}

export function profile(
  base: string,
  identity: { id?: string; name?: string } = {},
) {
  const id = identity.id ?? 'router'
  return {
    id,
    name: identity.name ?? 'Router',
    enabled: true,
    source_ids: ['vpn1'],
    routing_id: 'rt',
    base,
    output: { mode: 'inline' },
    subscription_url: `https://sub.example.test/sub/${id}.yaml`,
    current: {
      generation: 'g-current',
      status: 'published',
      stale: false,
      updated_at: '2026-01-02T03:04:05Z',
    },
  }
}

export function profileSummary(id = 'router', name = 'Router') {
  return {
    id,
    name,
    enabled: true,
    source_count: 1,
    routing_id: 'rt',
    current: {
      generation: 'g-current',
      status: 'published',
      stale: false,
      updated_at: '2026-01-02T03:04:05Z',
    },
  }
}

export function mockRoutes(view: ReturnType<typeof baseView>, extra: ApiMockRoute[] = []) {
  return installApiMock([
    { match: '/api/profiles/router', body: profile(view.base) },
    { match: '/api/profiles/router/base', body: view },
    { match: '/api/sources', body: [] },
    { match: '/api/routings', body: [] },
    { match: '/api/rulesets/pending', body: { items: [] } },
    ...extra,
  ])
}
