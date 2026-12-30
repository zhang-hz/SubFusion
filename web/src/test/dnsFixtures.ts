import type { DNSAdvanced, DNSProfile, DNSView } from '../api/types'
import { emptyDnsAdvanced } from '../utils/dnsDraft'

export const DNS_ADVANCED_DEFAULTS: DNSAdvanced = {
  ...emptyDnsAdvanced(),
  'fake-ip-filter': ['+.lan', '*.local'],
}

export function dnsModel(): DNSProfile {
  return {
    version: 1,
    sources: [
      { id: 's1', name: 'AliDNS', server: 'https://dns.alidns.com/dns-query#h3=true' },
      { id: 's2', name: 'Pure IP', server: '223.5.5.5' },
      { id: 's3', name: 'Extra DoH', server: 'https://dns.extra.test/dns-query#RULES&foo=bar' },
    ],
    groups: [
      { id: 'default', name: 'Default', sources: ['s1', 's3'] },
      { id: 'pure', name: 'Pure IP', sources: ['s2'] },
      { id: 'extra', name: 'Unused', sources: ['s3'] },
    ],
    policy: {
      nameserver_group: 'default',
      fallback_group: '',
      default_nameserver_group: 'pure',
      direct_nameserver_group: '',
      rules: [
        { kind: 'domain', value: 'example.test', group: 'default' },
        { kind: 'geosite', value: 'cn', group: 'default' },
      ],
    },
  }
}

export interface DnsViewOverrides {
  profileId?: string
  model?: Partial<DNSProfile>
  advanced?: Partial<DNSAdvanced>
  source?: 'model' | 'legacy'
  derived?: boolean
  warnings?: DNSView['warnings']
}

export function dnsView(overrides: DnsViewOverrides = {}): DNSView {
  const baseAdvanced = DNS_ADVANCED_DEFAULTS
  const advanced: DNSAdvanced = {
    ...baseAdvanced,
    ...overrides.advanced,
    'fallback-filter': {
      ...(baseAdvanced['fallback-filter'] ?? {
        geoip: true,
        'geoip-code': 'CN',
        geosite: [],
        ipcidr: [],
        domain: [],
      }),
      ...(overrides.advanced?.['fallback-filter'] ?? {}),
    },
  }
  return {
    profile_id: overrides.profileId ?? 'router',
    source: overrides.source ?? 'model',
    derived: overrides.derived ?? false,
    model: { ...dnsModel(), ...(overrides.model ?? {}) },
    advanced,
    managed: {
      keys: ['dns.proxy-server-nameserver', 'dns.proxy-server-nameserver-policy'],
      ignored: [],
    },
    warnings: overrides.warnings ?? [],
  }
}

export function legacyDnsView(overrides: DnsViewOverrides = {}): DNSView {
  return dnsView({
    source: 'legacy',
    derived: true,
    warnings: overrides.warnings ?? [
      {
        severity: 'warning',
        code: 'DNS_MODEL_POLICY_KEY_SKIPPED',
        scope: 'dns',
        message:
          'legacy nameserver-policy key "*.wild.test" cannot be represented by the DNS model and was skipped',
        hint:
          'only exact domains, +.suffix, .suffix, geosite: and rule-set: keys can be represented by the DNS model; edit the derived model to replace this key',
      },
    ],
    ...overrides,
  })
}
