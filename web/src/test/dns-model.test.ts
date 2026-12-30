import { describe, expect, it } from 'vitest'
import type { DNSGroup, DNSView } from '../api/types'
import {
  buildDnsUpdate,
  defaultNameserverProblems,
  draftFromView,
  groupReferences,
  nextDnsGroupId,
  nextDnsSourceId,
  serializeDnsDraft,
  sourceGroups,
  validateDnsDraft,
} from '../utils/dnsDraft'
import {
  buildDnsServer,
  createDnsServerDraft,
  describeDnsServer,
  dnsRuleDedupeKey,
  findDuplicateDnsRule,
  findDuplicateDnsRuleGroups,
  hiddenSetParams,
  isValidDefaultNameserverEntry,
  isValidDnsHost,
  isValidDnsListen,
  parseCidr,
  parseDnsServer,
  validateDnsRuleValue,
  validateDnsServer,
  validateServerHost,
  validateServerPath,
  validateServerPort,
  type DnsServerDraft,
} from '../utils/dnsModel'

const SAMPLE_VIEW: DNSView = {
  profile_id: 'router',
  source: 'model',
  derived: false,
  model: {
    version: 1,
    sources: [
      { id: 's1', name: 'AliDNS', server: 'https://dns.alidns.com/dns-query#h3=true' },
      { id: 's2', name: 'Pure IP', server: '223.5.5.5' },
    ],
    groups: [
      { id: 'default', name: 'Default', sources: ['s1'] },
      { id: 'pure', name: 'Pure IP', sources: ['s2'] },
    ],
    policy: {
      nameserver_group: 'default',
      fallback_group: '',
      default_nameserver_group: 'pure',
      direct_nameserver_group: '',
      rules: [{ kind: 'suffix_plus', value: 'example.test', group: 'default' }],
    },
  },
  advanced: {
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
    'fake-ip-filter': ['+.lan'],
    'fake-ip-filter-mode': 'blacklist',
    'fake-ip-ttl': 1,
    'cache-algorithm': '',
    'cache-max-size': 4096,
    'direct-nameserver-follow-policy': false,
  },
  managed: {
    keys: ['dns.proxy-server-nameserver', 'dns.proxy-server-nameserver-policy'],
    ignored: [],
  },
  warnings: [],
}

describe('DNS server 结构化解析与构建', () => {
  it('https 源解析协议、主机、端口、DoH path 与常用参数', () => {
    const parsed = parseDnsServer(
      'https://dns.example.com:8443/dns-query?x=1#h3=true&skip-cert-verify=true&name-cert-verify=cert.example.com&ecs=1.2.3.4/24&Proxy',
    )
    expect(parsed.mode).toBe('structured')
    expect(parsed.draft).toMatchObject({
      protocol: 'https',
      host: 'dns.example.com',
      port: '8443',
      path: '/dns-query?x=1',
      params: {
        h3: 'true',
        'skip-cert-verify': 'true',
        'name-cert-verify': 'cert.example.com',
        ecs: '1.2.3.4/24',
        proxy: 'Proxy',
      },
    })
    if (!parsed.draft) {
      throw new Error('expected structured draft')
    }
    expect(buildDnsServer(parsed.draft)).toBe(
      'https://dns.example.com:8443/dns-query?x=1#h3=true&skip-cert-verify=true&name-cert-verify=cert.example.com&ecs=1.2.3.4/24&Proxy',
    )
  })

  it('结构化字段构建常见协议 server 字符串', () => {
    const draft = createDnsServerDraft('https')
    draft.host = 'dns.alidns.com'
    expect(buildDnsServer(draft)).toBe('https://dns.alidns.com/dns-query')
    draft.port = '8443'
    draft.path = '/dns-query'
    draft.params.h3 = 'true'
    draft.params.ecs = '1.2.3.4'
    draft.params.proxy = 'Proxy'
    expect(buildDnsServer(draft)).toBe(
      'https://dns.alidns.com:8443/dns-query#h3=true&ecs=1.2.3.4&Proxy',
    )

    const tls = createDnsServerDraft('tls')
    tls.host = 'dns.example.com'
    tls.port = '853'
    tls.params['skip-cert-verify'] = 'true'
    expect(buildDnsServer(tls)).toBe('tls://dns.example.com:853#skip-cert-verify=true')

    const plain = createDnsServerDraft('plain')
    plain.host = '2400:3200::1'
    plain.port = '53'
    plain.params.proxy = 'RULES'
    expect(buildDnsServer(plain)).toBe('[2400:3200::1]:53#RULES')

    const system = createDnsServerDraft('system')
    expect(buildDnsServer(system)).toBe('system')

    const dhcp = createDnsServerDraft('dhcp')
    dhcp.host = 'en0'
    expect(buildDnsServer(dhcp)).toBe('dhcp://en0')

    const rcode = createDnsServerDraft('rcode')
    rcode.host = 'refused'
    expect(buildDnsServer(rcode)).toBe('rcode://refused')

    const ts = createDnsServerDraft('ts')
    ts.host = 'tailscale-node'
    ts.params.proxy = 'Proxy'
    expect(buildDnsServer(ts)).toBe('ts://tailscale-node#Proxy')
  })

  it('未知参数与裸片段原样保留且顺序稳定', () => {
    const raw = 'https://dns.example.com/dns-query#RULES&foo=bar&h3=true&baz'
    const parsed = parseDnsServer(raw)
    expect(parsed.mode).toBe('structured')
    expect(parsed.draft?.params.h3).toBe('true')
    expect(parsed.draft?.params.proxy).toBe('RULES')
    const extras = parsed.draft?.parts.filter((part) => part.kind === 'extra')
    expect(extras).toEqual([
      { kind: 'extra', token: 'foo=bar' },
      { kind: 'extra', token: 'baz' },
    ])
    // 编辑 h3 与主机后，未知参数与裸片段仍在（顺序保留）。
    const draft = { ...(parsed.draft as DnsServerDraft), host: 'dns.changed.example.com' }
    draft.params = { ...draft.params, h3: 'false' }
    expect(buildDnsServer(draft)).toBe(
      'https://dns.changed.example.com/dns-query#RULES&foo=bar&h3=false&baz',
    )
  })

  it('未知协议与无法结构化的形态回退 raw，不丢原始字符串', () => {
    const unknown = parseDnsServer('ftp://1.1.1.1/custom#foo=bar')
    expect(unknown.mode).toBe('raw')
    expect(unknown.draft).toBeNull()
    expect(unknown.reason).toContain('ftp')
    expect(validateDnsServer('ftp://1.1.1.1/custom#foo=bar')).toBeNull()

    const userinfo = parseDnsServer('https://user:pass@dns.example.com/dns-query')
    expect(userinfo.mode).toBe('raw')
    expect(userinfo.reason).toContain('用户名/密码')

    const h3 = parseDnsServer('h3://dns.google/dns-query')
    expect(h3.mode).toBe('raw')
    expect(h3.reason).toContain('h3')
  })

  it('切换协议时隐藏参数仍会原样保留', () => {
    const parsed = parseDnsServer('https://dns.example.com/dns-query#h3=true&ecs=1.2.3.4')
    const draft = parsed.draft as DnsServerDraft
    const switched: DnsServerDraft = { ...draft, protocol: 'udp', port: '53' }
    expect(hiddenSetParams(switched)).toEqual([
      { key: 'h3', token: 'h3=true' },
    ])
    expect(buildDnsServer(switched)).toBe('udp://dns.example.com:53#h3=true&ecs=1.2.3.4')
  })

  it('describeDnsServer 输出协议、地址与参数摘要', () => {
    expect(
      describeDnsServer('https://dns.example.com:8443/dns-query#h3=true&RULES'),
    ).toMatchObject({
      protocolLabel: 'https（DoH）',
      address: 'dns.example.com:8443/dns-query',
      parameterSummary: ['h3=true', 'RULES'],
      structured: true,
    })
    expect(describeDnsServer('223.5.5.5')).toMatchObject({
      protocolLabel: '纯 IP（无协议）',
      address: '223.5.5.5',
      structured: true,
    })
    expect(describeDnsServer('ftp://1.1.1.1/x#a=1')).toMatchObject({
      protocolLabel: 'ftp',
      address: '1.1.1.1/x',
      parameterSummary: ['a=1'],
      structured: false,
    })
  })

  it('结构化字段校验覆盖主机、端口与 DoH 路径', () => {
    expect(validateServerHost('https', 'dns.example.com')).toBeNull()
    expect(validateServerHost('https', '[2400:3200::1]')).toBeNull()
    expect(validateServerHost('https', 'bad host')).toContain('空白')
    expect(validateServerHost('https', 'bad/host')).toContain('不合法')
    expect(validateServerHost('plain', 'dns.example.com')).toContain('纯 IP')
    expect(validateServerHost('plain', '[2400:3200::1]')).toBeNull()
    expect(validateServerHost('dhcp', 'en0')).toBeNull()
    expect(validateServerHost('dhcp', 'en/0')).toContain('/')
    expect(validateServerHost('rcode', 'success')).toBeNull()
    expect(validateServerHost('rcode', 'nope')).toContain('rcode')
    expect(validateServerPort('https', '')).toBeNull()
    expect(validateServerPort('https', '8443')).toBeNull()
    expect(validateServerPort('https', '0')).toContain('1-65535')
    expect(validateServerPort('https', 'abc')).toContain('1-65535')
    expect(validateServerPath('https', '')).toBeNull()
    expect(validateServerPath('https', '/dns-query')).toBeNull()
    expect(validateServerPath('https', 'dns-query')).toContain('以 / 开头')
    expect(validateServerPath('https', '/dns query')).toContain('空白')
    expect(validateServerPath('tls', 'anything')).toBeNull()
  })
})

describe('validateDnsServer 与后端 ValidDNSModelServer 对齐', () => {
  it.each([
    '223.5.5.5',
    '223.5.5.5:53',
    '[2001:4860:4860::8888]:53',
    '2001:4860:4860::8888',
    'system',
    'system://',
    'udp://1.1.1.1:53',
    'tcp://1.1.1.1:53',
    'tls://dns.example.com:853',
    'http://dns.example.com/dns-query',
    'https://dns.alidns.com/dns-query',
    'https://dns.alidns.com:8443/dns-query?x=1',
    'https://dns.alidns.com/dns-query#h3=true',
    'https://1.1.1.1/dns-query#Proxy',
    'quic://dns.adguard.com:784',
    'h3://dns.google/dns-query',
    'dhcp://en0',
    'rcode://success',
    'ts://tailscale-node',
    'et://easytier-node',
    'ftp://1.1.1.1',
  ])('接受合法 server：%s', (server) => {
    expect(validateDnsServer(server)).toBeNull()
  })

  it.each([
    '',
    '   ',
    'not a server',
    'dns.example.com',
    'https://',
    'https:///dns-query',
    'udp://',
    'udp://1.1.1.1:0',
    'udp://1.1.1.1:70000',
    'tls://dns.example.com:abc',
    'tls://dns.example.com/path',
    'udp://1.1.1.1?x=1',
    'https://bad host/dns-query',
    'https://dns.example.com:99999/dns-query',
    '1.1.1.1/path',
    '1.1.1.1:0',
    '://1.1.1.1',
  ])('拒绝非法 server：%s', (server) => {
    expect(validateDnsServer(server)).not.toBeNull()
  })

  it('isValidDnsHost 与 isValidDnsListen 覆盖边界', () => {
    expect(isValidDnsHost('dns.example.com')).toBe(true)
    expect(isValidDnsHost('_dns.example.com')).toBe(true)
    expect(isValidDnsHost('-bad.example.com')).toBe(false)
    expect(isValidDnsHost('bad-.example.com')).toBe(false)
    expect(isValidDnsHost('中文.example.com')).toBe(false)
    // 与后端 validModelHost 一致：非法 IPv4 形态按主机名标签校验。
    expect(isValidDnsHost('1.1.1.01')).toBe(true)
    expect(isValidDnsHost('[2001:db8::1]')).toBe(true)

    expect(isValidDnsListen('')).toBe(true)
    expect(isValidDnsListen('0.0.0.0:7874')).toBe(true)
    expect(isValidDnsListen(':7874')).toBe(true)
    expect(isValidDnsListen('[::]:7874')).toBe(true)
    expect(isValidDnsListen('7874')).toBe(false)
    expect(isValidDnsListen('0.0.0.0:0')).toBe(false)
    expect(isValidDnsListen('::1:7874')).toBe(false)
    expect(isValidDnsListen('bad host:7874')).toBe(false)
  })

  it('parseCidr 区分 IPv4/IPv6 前缀', () => {
    expect(parseCidr('198.18.0.1/16')).toMatchObject({ family: 4, bits: 16 })
    expect(parseCidr('2400:3200::/32')).toMatchObject({ family: 6, bits: 32 })
    expect(parseCidr('1.2.3.4')).toBeNull()
    expect(parseCidr('1.2.3.4/33')).toBeNull()
    expect(parseCidr('2001:db8::/129')).toBeNull()
  })
})

describe('default-nameserver 条目校验', () => {
  it.each([
    '223.5.5.5',
    'system',
    'tls://223.5.5.5:853',
    'https://223.5.5.5/dns-query',
    'udp://[2001:4860:4860::8888]:53',
  ])('接受 %s', (entry) => {
    expect(isValidDefaultNameserverEntry(entry)).toBe(true)
  })

  it.each([
    '',
    'dns.example.com',
    'dhcp://en0',
    'https://dns.example.com/dns-query',
    'not a server',
    'system://',
  ])('拒绝 %s', (entry) => {
    expect(isValidDefaultNameserverEntry(entry)).toBe(false)
  })
})

describe('nameserver-policy 规则', () => {
  it('校验规则值并给出 GeoIP 语义提示', () => {
    expect(validateDnsRuleValue('domain', 'example.com')).toBeNull()
    expect(validateDnsRuleValue('domain', 'Example.COM.')).toBeNull()
    expect(validateDnsRuleValue('domain', '+.example.com')).toContain('裸域名')
    expect(validateDnsRuleValue('suffix_plus', '.example.com')).toContain('裸域名')
    expect(validateDnsRuleValue('domain', '1.1.1.1')).toContain('不能是 IP')
    expect(validateDnsRuleValue('domain', 'bad domain')).toContain('不合法')
    expect(validateDnsRuleValue('domain', 'geoip:cn')).toContain('GeoIP 不是')
    expect(validateDnsRuleValue('geosite', 'geosite:cn')).toContain('不含 geosite:')
    expect(validateDnsRuleValue('geosite', 'cn')).toBeNull()
    expect(validateDnsRuleValue('geosite', 'bad code')).toContain('GeoSite code')
    expect(validateDnsRuleValue('rule_set', 'rule-set:foo')).toContain('不含 rule-set:')
    expect(validateDnsRuleValue('rule_set', 'my-provider')).toBeNull()
  })

  it('按后端语义生成去重 key 并检测重复', () => {
    expect(dnsRuleDedupeKey('domain', 'Example.com.')).toBe('example.com')
    expect(dnsRuleDedupeKey('suffix_plus', 'Example.com')).toBe('+.example.com')
    expect(dnsRuleDedupeKey('suffix_dot', 'Example.com')).toBe('.example.com')
    expect(dnsRuleDedupeKey('geosite', 'CN')).toBe('geosite:cn')
    expect(dnsRuleDedupeKey('rule_set', 'MySet')).toBe('rule-set:MySet')

    const rules = [
      { kind: 'domain' as const, value: 'example.com' },
      { kind: 'suffix_plus' as const, value: 'example.com' },
      { kind: 'geosite' as const, value: 'cn' },
    ]
    expect(findDuplicateDnsRule(rules, { kind: 'domain', value: 'EXAMPLE.COM.' })).toMatchObject({
      key: 'EXAMPLE.COM.',
      firstIndex: 0,
    })
    expect(findDuplicateDnsRule(rules, { kind: 'geosite', value: 'CN' })).toMatchObject({
      key: 'geosite:CN',
      firstIndex: 2,
    })
    expect(findDuplicateDnsRule(rules, { kind: 'domain', value: 'other.com' })).toBeNull()
    expect(findDuplicateDnsRule(rules, { kind: 'geosite', value: 'cn' }, 2)).toBeNull()

    expect(
      findDuplicateDnsRuleGroups([
        { kind: 'suffix_plus', value: 'a.test' },
        { kind: 'geosite', value: 'cn' },
        { kind: 'suffix_plus', value: 'A.test.' },
        { kind: 'geosite', value: 'CN' },
      ]),
    ).toEqual([
      { key: '+.a.test', indices: [0, 2] },
      { key: 'geosite:cn', indices: [1, 3] },
    ])
  })
})

describe('DNS 草稿转换、保存载荷与保存前校验', () => {
  it('draftFromView 保留模型、高级字段与未知字段 key', () => {
    const view: DNSView = {
      ...SAMPLE_VIEW,
      advanced: { ...SAMPLE_VIEW.advanced, 'custom-dns-field': { a: 1 } },
    }
    const draft = draftFromView(view)
    expect(draft.sources).toEqual(view.model.sources)
    expect(draft.groups).toEqual(view.model.groups)
    expect(draft.policy.rules).toEqual(view.model.policy.rules)
    expect(draft.advanced['fallback-filter']).toEqual(view.advanced['fallback-filter'])
    expect(draft.unknownAdvancedKeys).toEqual(['custom-dns-field'])
    expect(validateDnsDraft(draft)).toEqual([])
  })

  it('buildDnsUpdate 提交完整 model 与全部已知 advanced，跳过未知字段', () => {
    const draft = draftFromView({
      ...SAMPLE_VIEW,
      advanced: { ...SAMPLE_VIEW.advanced, 'custom-dns-field': { a: 1 } },
    })
    draft.sources[0]!.name = ' AliDNS '
    draft.policy.rules.push({ kind: 'geosite', value: ' cn ', group: 'default' })
    draft.advanced['fallback-filter'].geosite = [' gfw ', '']
    draft.advanced.listen = ' 0.0.0.0:7874 '
    const payload = buildDnsUpdate(draft)
    expect(payload.model).toEqual({
      version: 1,
      sources: [
        { id: 's1', name: 'AliDNS', server: 'https://dns.alidns.com/dns-query#h3=true' },
        { id: 's2', name: 'Pure IP', server: '223.5.5.5' },
      ],
      groups: [
        { id: 'default', name: 'Default', sources: ['s1'] },
        { id: 'pure', name: 'Pure IP', sources: ['s2'] },
      ],
      policy: {
        nameserver_group: 'default',
        fallback_group: '',
        default_nameserver_group: 'pure',
        direct_nameserver_group: '',
        rules: [
          { kind: 'suffix_plus', value: 'example.test', group: 'default' },
          { kind: 'geosite', value: 'cn', group: 'default' },
        ],
      },
    })
    expect(payload.advanced).toMatchObject({
      enable: true,
      'prefer-h3': false,
      listen: '0.0.0.0:7874',
      'fallback-filter': {
        geoip: true,
        'geoip-code': 'CN',
        geosite: ['gfw'],
        ipcidr: [],
        domain: [],
      },
    })
    expect(payload.advanced).not.toHaveProperty('custom-dns-field')
    // 完整 advanced 字段数（20 个已知字段）。
    expect(Object.keys(payload.advanced ?? {})).toHaveLength(20)
  })

  it('保存前校验覆盖空源、角色、default-nameserver、规则与高级字段', () => {
    const empty = draftFromView({ ...SAMPLE_VIEW, model: { ...SAMPLE_VIEW.model, sources: [], groups: [], policy: { nameserver_group: '', fallback_group: '', default_nameserver_group: '', direct_nameserver_group: '', rules: [] } } })
    const messages = validateDnsDraft(empty).map((issue) => issue.message)
    expect(messages.some((message) => message.includes('至少需要一个 DNS 源'))).toBe(true)
    expect(messages.some((message) => message.includes('nameserver 组必须选择一个分组'))).toBe(true)

    const draft = draftFromView(SAMPLE_VIEW)
    draft.policy.default_nameserver_group = 'default'
    draft.policy.rules.push({ kind: 'domain', value: 'example.test', group: 'default' })
    draft.policy.rules.push({ kind: 'suffix_plus', value: 'EXAMPLE.TEST.', group: 'default' })
    draft.policy.rules.push({ kind: 'geosite', value: 'geosite:bad', group: 'default' })
    draft.advanced['fallback-filter'].ipcidr = ['not-a-cidr']
    draft.advanced['fallback-filter'].domain = ['bad domain']
    draft.advanced['fake-ip-range'] = 'not-a-cidr'
    draft.advanced.listen = '7874'
    draft.advanced['ipv6-timeout'] = -1
    const issues = validateDnsDraft(draft)
    const bySection = (section: string) =>
      issues.filter((issue) => issue.section === section).map((issue) => issue.message)
    expect(bySection('policy')).toEqual(
      expect.arrayContaining([
        expect.stringContaining('default-nameserver 组「Default」包含不能用作默认解析器的源'),
        expect.stringContaining('规则 #4'),
        expect.stringContaining('重复的 nameserver-policy key「+.example.test」'),
        expect.stringContaining('ipcidr'),
        expect.stringContaining('domain'),
      ]),
    )
    expect(bySection('advanced')).toEqual(
      expect.arrayContaining([
        expect.stringContaining('ipv6-timeout'),
        expect.stringContaining('listen'),
        expect.stringContaining('fake-ip-range'),
      ]),
    )
  })

  it('fallback-filter.geoip-code 仅在 geoip 开启时要求非空，关闭时允许空值并保持载荷字段', () => {
    const draft = draftFromView(SAMPLE_VIEW)
    draft.advanced['fallback-filter']['geoip-code'] = '  '
    const invalidIssues = validateDnsDraft(draft)
    expect(
      invalidIssues.some(
        (issue) => issue.section === 'policy' && issue.message.includes('geoip-code 不能为空'),
      ),
    ).toBe(true)

    draft.advanced['fallback-filter'].geoip = false
    expect(validateDnsDraft(draft).some((issue) => issue.message.includes('geoip-code'))).toBe(false)
    const payload = buildDnsUpdate(draft)
    expect(payload.advanced?.['fallback-filter']).toEqual({
      geoip: false,
      'geoip-code': '',
      geosite: [],
      ipcidr: [],
      domain: [],
    })
  })

  it('源/组复用与引用关系辅助函数', () => {
    const draft = draftFromView(SAMPLE_VIEW)
    expect(sourceGroups(draft.groups, 's1').map((group) => group.id)).toEqual(['default'])
    expect(sourceGroups(draft.groups, 'missing')).toEqual([])
    const group: DNSGroup = draft.groups[0]!
    expect(groupReferences(draft.policy, group.id)).toMatchObject({
      ruleCount: 1,
      roles: [{ key: 'nameserver' }],
    })
    expect(defaultNameserverProblems(draft.groups[1], draft.sources)).toEqual([])
    expect(defaultNameserverProblems(group, draft.sources).map((source) => source.id)).toEqual([
      's1',
    ])
    expect(nextDnsSourceId(draft.sources)).toBe('s3')
    expect(nextDnsGroupId(draft.groups)).toBe('g1')
    expect(nextDnsSourceId([{ id: 's2', name: 'x', server: '1.1.1.1' }])).toBe('s3')
  })

  it('serializeDnsDraft 对同内容稳定，便于判断未保存修改', () => {
    const left = draftFromView(SAMPLE_VIEW)
    const right = draftFromView(SAMPLE_VIEW)
    expect(serializeDnsDraft(left)).toBe(serializeDnsDraft(right))
    right.sources[0]!.name = 'Changed'
    expect(serializeDnsDraft(right)).not.toBe(serializeDnsDraft(left))
  })
})
