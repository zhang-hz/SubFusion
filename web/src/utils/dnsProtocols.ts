/**
 * DNS 源协议规格：内置协议、参数 key、结构化草稿类型与常用参数空白值。
 * 解析/构建/校验在 ./dnsServer；策略与高级约束在 ./dnsPolicy。
 */

/** 结构化编辑器内置的 server 协议；未列出的协议走原始 server 字符串。 */
export const DNS_PROTOCOLS = [
  'https',
  'http',
  'tls',
  'quic',
  'udp',
  'tcp',
  'plain',
  'system',
  'dhcp',
  'rcode',
  'ts',
  'et',
] as const

export type DnsProtocol = (typeof DNS_PROTOCOLS)[number]

/** 结构化编辑器可识别的片段参数；proxy 以裸片段（#组名 / #RULES / #网卡）写入。 */
export const DNS_PARAM_KEYS = [
  'h3',
  'skip-cert-verify',
  'name-cert-verify',
  'ecs',
  'proxy',
] as const

export type DnsParamKey = (typeof DNS_PARAM_KEYS)[number]

export const DNS_PARAM_LABELS: Record<DnsParamKey, string> = {
  h3: 'h3',
  'skip-cert-verify': 'skip-cert-verify',
  'name-cert-verify': 'name-cert-verify',
  ecs: 'ecs',
  proxy: 'proxy',
}

export const DNS_RCODE_VALUES = [
  'success',
  'format_error',
  'server_failure',
  'name_error',
  'not_implemented',
  'refused',
] as const

export type DnsRcodeValue = (typeof DNS_RCODE_VALUES)[number]

export interface DnsCommonParams {
  h3: '' | 'true' | 'false'
  'skip-cert-verify': '' | 'true' | 'false'
  'name-cert-verify': string
  ecs: string
  proxy: string
}

export type DnsFragmentPart =
  | { kind: 'param'; key: DnsParamKey }
  | { kind: 'extra'; token: string }

/** 可结构化编辑的 DNS server 草稿；parts 记录片段原顺序，避免编辑时丢未知参数。 */
export interface DnsServerDraft {
  protocol: DnsProtocol
  host: string
  port: string
  path: string
  params: DnsCommonParams
  parts: DnsFragmentPart[]
}

export interface DnsServerParse {
  mode: 'structured' | 'raw'
  draft: DnsServerDraft | null
  /** 无法结构化时的原因；raw 模式下展示为提示。 */
  reason?: string
}

interface DnsProtocolSpec {
  label: string
  hostKind: 'ip' | 'host' | 'dhcp' | 'rcode' | 'none'
  hostLabel: string
  hostPlaceholder: string
  port: boolean
  portPlaceholder: string
  path: boolean
  pathPlaceholder: string
  params: readonly DnsParamKey[]
}

const CERT_PARAMS: readonly DnsParamKey[] = ['skip-cert-verify', 'name-cert-verify']

export const DNS_PROTOCOL_SPECS: Record<DnsProtocol, DnsProtocolSpec> = {
  https: {
    label: 'https（DoH）',
    hostKind: 'host',
    hostLabel: '主机名或 IP',
    hostPlaceholder: '例如 dns.alidns.com',
    port: true,
    portPlaceholder: '443',
    path: true,
    pathPlaceholder: '/dns-query',
    params: ['h3', ...CERT_PARAMS, 'ecs', 'proxy'],
  },
  http: {
    label: 'http（明文 DoH）',
    hostKind: 'host',
    hostLabel: '主机名或 IP',
    hostPlaceholder: '例如 dns.example.com',
    port: true,
    portPlaceholder: '80',
    path: true,
    pathPlaceholder: '/dns-query',
    params: [...CERT_PARAMS, 'ecs', 'proxy'],
  },
  tls: {
    label: 'tls（DoT）',
    hostKind: 'host',
    hostLabel: '主机名或 IP',
    hostPlaceholder: '例如 dns.example.com',
    port: true,
    portPlaceholder: '853',
    path: false,
    pathPlaceholder: '',
    params: [...CERT_PARAMS, 'ecs', 'proxy'],
  },
  quic: {
    label: 'quic（DoQ）',
    hostKind: 'host',
    hostLabel: '主机名或 IP',
    hostPlaceholder: '例如 dns.adguard.com',
    port: true,
    portPlaceholder: '853',
    path: false,
    pathPlaceholder: '',
    params: [...CERT_PARAMS, 'ecs', 'proxy'],
  },
  udp: {
    label: 'udp',
    hostKind: 'host',
    hostLabel: '主机名或 IP',
    hostPlaceholder: '例如 1.1.1.1',
    port: true,
    portPlaceholder: '53',
    path: false,
    pathPlaceholder: '',
    params: ['ecs', 'proxy'],
  },
  tcp: {
    label: 'tcp',
    hostKind: 'host',
    hostLabel: '主机名或 IP',
    hostPlaceholder: '例如 1.1.1.1',
    port: true,
    portPlaceholder: '53',
    path: false,
    pathPlaceholder: '',
    params: ['ecs', 'proxy'],
  },
  plain: {
    label: '纯 IP（无协议）',
    hostKind: 'ip',
    hostLabel: 'IP 地址',
    hostPlaceholder: '例如 223.5.5.5 或 2400:3200::1',
    port: true,
    portPlaceholder: '53',
    path: false,
    pathPlaceholder: '',
    params: ['ecs', 'proxy'],
  },
  system: {
    label: 'system（系统 DNS）',
    hostKind: 'none',
    hostLabel: '',
    hostPlaceholder: '',
    port: false,
    portPlaceholder: '',
    path: false,
    pathPlaceholder: '',
    params: [],
  },
  dhcp: {
    label: 'dhcp（DHCP 接口）',
    hostKind: 'dhcp',
    hostLabel: '网卡名',
    hostPlaceholder: '例如 en0',
    port: false,
    portPlaceholder: '',
    path: false,
    pathPlaceholder: '',
    params: [],
  },
  rcode: {
    label: 'rcode（固定响应）',
    hostKind: 'rcode',
    hostLabel: 'rcode 值',
    hostPlaceholder: 'success',
    port: false,
    portPlaceholder: '',
    path: false,
    pathPlaceholder: '',
    params: [],
  },
  ts: {
    label: 'ts（Tailscale）',
    hostKind: 'host',
    hostLabel: 'Tailscale 节点 / 名称',
    hostPlaceholder: '例如 tailscale-node',
    port: true,
    portPlaceholder: '留空',
    path: false,
    pathPlaceholder: '',
    params: ['proxy'],
  },
  et: {
    label: 'et（EasyTier）',
    hostKind: 'host',
    hostLabel: 'EasyTier 节点 / 名称',
    hostPlaceholder: '例如 easytier-node',
    port: true,
    portPlaceholder: '留空',
    path: false,
    pathPlaceholder: '',
    params: ['proxy'],
  },
}

export const DNS_PROTOCOL_OPTIONS = DNS_PROTOCOLS.map((value) => ({
  value,
  label: DNS_PROTOCOL_SPECS[value].label,
}))

export function emptyDnsParams(): DnsCommonParams {
  return {
    h3: '',
    'skip-cert-verify': '',
    'name-cert-verify': '',
    ecs: '',
    proxy: '',
  }
}

export function createDnsServerDraft(protocol: DnsProtocol = 'https'): DnsServerDraft {
  return {
    protocol,
    host: '',
    port: '',
    path: protocol === 'http' || protocol === 'https' ? '/dns-query' : '',
    params: emptyDnsParams(),
    parts: [],
  }
}
