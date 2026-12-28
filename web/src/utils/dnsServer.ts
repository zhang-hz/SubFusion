import {
  DNS_PROTOCOLS,
  DNS_PROTOCOL_SPECS,
  DNS_PARAM_KEYS,
  DNS_RCODE_VALUES,
  emptyDnsParams,
  type DnsCommonParams,
  type DnsFragmentPart,
  type DnsParamKey,
  type DnsProtocol,
  type DnsServerDraft,
  type DnsServerParse,
} from './dnsProtocols'

/**
 * mihomo DNS server 字符串的前端纯函数：协议/主机/端口/路径/常用参数的结构化解析、
 * 构建、语法校验、摘要与 default-nameserver 条目校验。与后端
 * internal/domain/dns_model.go 的 ValidDNSModelServer / ValidDefaultNameserverEntry
 * 对齐；最终仍以后端 422 诊断与 mihomo -t 为准。
 */

export function hasControlChars(value: string): boolean {
  for (let index = 0; index < value.length; index += 1) {
    const code = value.charCodeAt(index)
    if (code < 0x20 || code === 0x7f) {
      return true
    }
  }
  return false
}

function stripBrackets(value: string): string {
  const text = value.trim()
  if (text.startsWith('[') && text.endsWith(']')) {
    return text.slice(1, -1)
  }
  return text
}

/** 统一 host 形态：去首尾空白与 IPv6 方括号。 */
export function normalizeDnsHost(host: string): string {
  return stripBrackets(host)
}

export function isIPv4Literal(value: string): boolean {
  const parts = value.split('.')
  if (parts.length !== 4) {
    return false
  }
  return parts.every((part) => {
    if (!/^(0|[1-9]\d{0,2})$/.test(part)) {
      return false
    }
    return Number(part) <= 255
  })
}

export function isIPv6Literal(value: string): boolean {
  if (!value.includes(':') || value.includes('[') || value.includes(']') || /\s/.test(value)) {
    return false
  }
  try {
    // WHATWG URL 复用浏览器/Node 的 IPv6 解析；失败即非 IPv6 字面量。
    void new URL(`http://[${value}]/`)
    return true
  } catch {
    return false
  }
}

export function isIpLiteral(value: string): boolean {
  const bare = stripBrackets(value)
  return isIPv4Literal(bare) || isIPv6Literal(bare)
}

/** 与后端 validModelHost 一致：IP 字面量或 ASCII 主机名（允许 _ 与中间 -）。 */
export function isValidDnsHost(host: string): boolean {
  const bare = stripBrackets(host)
  if (!bare) {
    return false
  }
  if (isIpLiteral(bare)) {
    return true
  }
  const name = bare.toLowerCase().replace(/\.$/, '')
  if (!name || name.length > 253) {
    return false
  }
  return name.split('.').every((label) => {
    if (!label || label.length > 63) {
      return false
    }
    for (let index = 0; index < label.length; index += 1) {
      const char = label[index] ?? ''
      if (char === '-') {
        if (index === 0 || index === label.length - 1) {
          return false
        }
        continue
      }
      if (!/[a-z0-9_]/.test(char)) {
        return false
      }
    }
    return true
  })
}

export function isValidDnsPort(port: string): boolean {
  if (!/^\d{1,5}$/.test(port)) {
    return false
  }
  const value = Number(port)
  return value >= 1 && value <= 65535
}

export interface ParsedCidr {
  address: string
  bits: number
  family: 4 | 6
}

/** 解析 IP CIDR 前缀（netip.ParsePrefix 语义），失败返回 null。 */
export function parseCidr(value: string): ParsedCidr | null {
  const slash = value.indexOf('/')
  if (slash <= 0 || slash !== value.lastIndexOf('/')) {
    return null
  }
  const address = value.slice(0, slash)
  const bitsText = value.slice(slash + 1)
  if (!/^\d{1,3}$/.test(bitsText)) {
    return null
  }
  const bits = Number(bitsText)
  if (isIPv4Literal(address)) {
    return bits <= 32 ? { address, bits, family: 4 } : null
  }
  if (isIPv6Literal(address)) {
    return bits <= 128 ? { address, bits, family: 6 } : null
  }
  return null
}

/** ecs 参数允许 IP 或 CIDR；mihomo 会分别按 /32 或前缀处理。 */
export function isValidEcsValue(value: string): boolean {
  const text = value.trim()
  if (!text) {
    return false
  }
  if (text.includes('/')) {
    return parseCidr(text) !== null
  }
  return isIpLiteral(text)
}

function formatHostForAuthority(host: string): string {
  const bare = normalizeDnsHost(host)
  return bare.includes(':') ? `[${bare}]` : bare
}

/** 拆分 host[:port]；无方括号的多冒号视为裸 IPv6（无端口），由调用方决定是否允许。 */
function splitHostPort(value: string): { host: string; port: string } | null {
  const text = value.trim()
  if (!text) {
    return null
  }
  if (text.startsWith('[')) {
    const end = text.indexOf(']')
    if (end < 0) {
      return null
    }
    const host = text.slice(0, end + 1)
    const tail = text.slice(end + 1)
    if (tail === '') {
      return { host, port: '' }
    }
    if (tail.startsWith(':')) {
      return { host, port: tail.slice(1) }
    }
    return null
  }
  const colons = text.split(':').length - 1
  if (colons > 1) {
    return { host: text, port: '' }
  }
  if (colons === 1) {
    const index = text.indexOf(':')
    return { host: text.slice(0, index), port: text.slice(index + 1) }
  }
  return { host: text, port: '' }
}

/** URL authority 的 host[:port]；未加方括号的 IPv6 与非法结构返回 null。 */
function splitAuthorityHostPort(authority: string): { host: string; port: string } | null {
  const at = authority.lastIndexOf('@')
  const hostPort = at >= 0 ? authority.slice(at + 1) : authority
  if (!hostPort) {
    return null
  }
  if (hostPort.startsWith('[')) {
    return splitHostPort(hostPort)
  }
  const colons = hostPort.split(':').length - 1
  if (colons > 1) {
    return null
  }
  return splitHostPort(hostPort)
}

interface UrlTargetParts {
  authority: string
  path: string
  /** 是否存在查询串；queryOnly 表示没有路径直接写 ?query。 */
  hasQuery: boolean
  queryOnly: boolean
}

function splitUrlTarget(rest: string): UrlTargetParts {
  const index = rest.search(/[/?]/)
  if (index < 0) {
    return { authority: rest, path: '', hasQuery: false, queryOnly: false }
  }
  const authority = rest.slice(0, index)
  const tail = rest.slice(index)
  if (tail.startsWith('?')) {
    return { authority, path: '', hasQuery: true, queryOnly: true }
  }
  return { authority, path: tail, hasQuery: tail.includes('?'), queryOnly: false }
}

function isValidPathText(path: string): boolean {
  return !/\s/.test(path) && !hasControlChars(path) && !path.includes('#')
}

function isValidKeyValueParam(key: Exclude<DnsParamKey, 'proxy'>, value: string): boolean {
  if (key === 'h3' || key === 'skip-cert-verify') {
    return value === 'true' || value === 'false'
  }
  return value !== '' && !hasControlChars(value)
}

function isKeyValueParamKey(key: string): key is Exclude<DnsParamKey, 'proxy'> {
  return key === 'h3' || key === 'skip-cert-verify' || key === 'name-cert-verify' || key === 'ecs'
}

function parseFragment(fragment: string): {
  params: DnsCommonParams
  parts: DnsFragmentPart[]
} {
  const params = emptyDnsParams()
  const parts: DnsFragmentPart[] = []
  const seen = new Set<DnsParamKey>()
  for (const token of fragment.split('&')) {
    if (token === '') {
      continue
    }
    const equals = token.indexOf('=')
    if (equals < 0) {
      if (!seen.has('proxy') && token.trim() !== '') {
        seen.add('proxy')
        params.proxy = token
        parts.push({ kind: 'param', key: 'proxy' })
      } else {
        parts.push({ kind: 'extra', token })
      }
      continue
    }
    const key = token.slice(0, equals)
    const value = token.slice(equals + 1)
    if (isKeyValueParamKey(key) && !seen.has(key) && isValidKeyValueParam(key, value)) {
      seen.add(key)
      if (key === 'h3' || key === 'skip-cert-verify') {
        params[key] = value === 'true' ? 'true' : 'false'
      } else {
        params[key] = value
      }
      parts.push({ kind: 'param', key })
      continue
    }
    parts.push({ kind: 'extra', token })
  }
  return { params, parts }
}

function rawOnly(reason: string): DnsServerParse {
  return { mode: 'raw', draft: null, reason }
}

function structured(draft: DnsServerDraft): DnsServerParse {
  return { mode: 'structured', draft }
}

/**
 * 解析 mihomo DNS server 字符串。常见协议与片段参数映射为结构化字段，未知参数与
 * 裸片段（proxy/组名/接口/RULES）按原顺序保留；未知协议或无法表示的形态返回 raw。
 */
export function parseDnsServer(raw: string): DnsServerParse {
  const trimmed = raw.trim()
  if (!trimmed) {
    return rawOnly('请输入 DNS server 字符串')
  }
  if (hasControlChars(trimmed)) {
    return rawOnly('server 字符串不能包含控制字符')
  }
  const hashIndex = trimmed.indexOf('#')
  const base = (hashIndex >= 0 ? trimmed.slice(0, hashIndex) : trimmed).trim()
  const fragment = hashIndex >= 0 ? trimmed.slice(hashIndex + 1) : ''
  const { params, parts } = parseFragment(fragment)
  if (!base) {
    return rawOnly('缺少 server 地址')
  }
  if (base.toLowerCase() === 'system') {
    return structured({ protocol: 'system', host: '', port: '', path: '', params, parts })
  }
  if (/\s/.test(base)) {
    return rawOnly('server 地址不能包含空白字符')
  }
  const schemeIndex = base.indexOf('://')
  if (schemeIndex < 0) {
    if (base.includes('/') || base.includes('?')) {
      return rawOnly('无协议的条目必须是纯 IP（可带端口）或 system，不能包含路径或查询')
    }
    const hostPort = splitHostPort(base)
    if (!hostPort || !isIpLiteral(hostPort.host)) {
      return rawOnly('无协议的条目必须是纯 IP（可带端口）或 system；主机名需要显式协议')
    }
    if (hostPort.port && !isValidDnsPort(hostPort.port)) {
      return rawOnly('端口必须是 1-65535 的数字')
    }
    return structured({
      protocol: 'plain',
      host: normalizeDnsHost(hostPort.host),
      port: hostPort.port,
      path: '',
      params,
      parts,
    })
  }
  if (schemeIndex === 0) {
    return rawOnly('缺少协议名')
  }
  const scheme = base.slice(0, schemeIndex).toLowerCase()
  if (!isDnsProtocol(scheme)) {
    return rawOnly(`未内置协议 ${scheme}，请使用原始 server 字符串编辑`)
  }
  const rest = base.slice(schemeIndex + 3)
  switch (scheme) {
    case 'system': {
      if (rest !== '' && rest !== '/') {
        return rawOnly('system 不接受主机、端口或路径')
      }
      return structured({ protocol: 'system', host: '', port: '', path: '', params, parts })
    }
    case 'dhcp': {
      if (!rest || /[/?]/.test(rest)) {
        return rawOnly('dhcp 需要网卡名（例如 dhcp://en0），且不能包含 / 或 ?')
      }
      return structured({ protocol: 'dhcp', host: rest, port: '', path: '', params, parts })
    }
    case 'rcode': {
      if (!(DNS_RCODE_VALUES as readonly string[]).includes(rest)) {
        return rawOnly(`rcode 仅支持 ${DNS_RCODE_VALUES.join(' / ')}`)
      }
      return structured({ protocol: 'rcode', host: rest, port: '', path: '', params, parts })
    }
    case 'http':
    case 'https': {
      const target = splitUrlTarget(rest)
      if (!target.authority) {
        return rawOnly('缺少主机地址')
      }
      if (target.authority.includes('@')) {
        return rawOnly('server 地址包含用户名/密码，请使用原始 server 字符串编辑')
      }
      if (target.queryOnly) {
        return rawOnly('DoH 地址缺少路径（?query 形式请使用原始 server 字符串编辑）')
      }
      const hostPort = splitAuthorityHostPort(target.authority)
      if (!hostPort || !isValidDnsHost(hostPort.host)) {
        return rawOnly('主机名或 IP 不合法（IPv6 需要方括号）')
      }
      if (hostPort.port && !isValidDnsPort(hostPort.port)) {
        return rawOnly('端口必须是 1-65535 的数字')
      }
      if (target.path !== '' && (!target.path.startsWith('/') || !isValidPathText(target.path))) {
        return rawOnly('DoH 路径必须以 / 开头且不能包含空白或 #')
      }
      return structured({
        protocol: scheme,
        host: normalizeDnsHost(hostPort.host),
        port: hostPort.port,
        path: target.path,
        params,
        parts,
      })
    }
    case 'udp':
    case 'tcp':
    case 'tls':
    case 'quic':
    case 'ts':
    case 'et': {
      if (rest.includes('/') || rest.includes('?')) {
        return rawOnly(`${scheme} 不支持路径或查询参数`)
      }
      const hostPort = splitHostPort(rest)
      if (!hostPort || !isValidDnsHost(hostPort.host)) {
        return rawOnly('主机名或 IP 不合法')
      }
      if (hostPort.port && !isValidDnsPort(hostPort.port)) {
        return rawOnly('端口必须是 1-65535 的数字')
      }
      return structured({
        protocol: scheme,
        host: normalizeDnsHost(hostPort.host),
        port: hostPort.port,
        path: '',
        params,
        parts,
      })
    }
    default:
      return rawOnly(`未内置协议 ${scheme}，请使用原始 server 字符串编辑`)
  }
}

function isDnsProtocol(value: string): value is DnsProtocol {
  return (DNS_PROTOCOLS as readonly string[]).includes(value)
}

/** 与后端 validModelScheme 一致。 */
function isValidSchemeSyntax(scheme: string): boolean {
  return /^[A-Za-z][A-Za-z0-9+.-]*$/.test(scheme)
}

/**
 * 校验完整 DNS server 字符串（与后端 ValidDNSModelServer 对齐）。通过返回 null，
 * 否则返回可操作的错误文案；未知协议只做 URL 形态检查并留给 mihomo 最终校验。
 */
export function validateDnsServer(raw: string): string | null {
  const trimmed = raw.trim()
  if (!trimmed) {
    return '请输入 DNS server 字符串'
  }
  if (hasControlChars(trimmed)) {
    return 'server 字符串不能包含控制字符'
  }
  const hashIndex = trimmed.indexOf('#')
  const base = (hashIndex >= 0 ? trimmed.slice(0, hashIndex) : trimmed).trim()
  if (!base) {
    return '缺少 server 地址'
  }
  if (/\s/.test(base)) {
    return 'server 地址不能包含空白字符'
  }
  if (base.toLowerCase() === 'system') {
    return null
  }
  const schemeIndex = base.indexOf('://')
  if (schemeIndex < 0) {
    if (base.includes('/') || base.includes('?')) {
      return '无协议的条目必须是纯 IP（可带端口）或 system，不能包含路径或查询'
    }
    const hostPort = splitHostPort(base)
    if (!hostPort || !isIpLiteral(hostPort.host)) {
      return '无协议的条目必须是纯 IP（可带端口）或 system；主机名需要显式协议（如 tls:// 或 https://）'
    }
    if (hostPort.port && !isValidDnsPort(hostPort.port)) {
      return '端口必须是 1-65535 的数字'
    }
    return null
  }
  if (schemeIndex === 0) {
    return '缺少协议名'
  }
  const scheme = base.slice(0, schemeIndex).toLowerCase()
  if (!isValidSchemeSyntax(scheme)) {
    return '协议名不合法'
  }
  const rest = base.slice(schemeIndex + 3)
  if (scheme === 'system') {
    return rest === '' || rest === '/' ? null : 'system 不接受主机、端口或路径'
  }
  if (scheme === 'dhcp' || scheme === 'rcode') {
    return rest !== '' && !/[/?]/.test(rest)
      ? null
      : `${scheme} 需要非空值且不能包含 / 或 ?`
  }
  if (scheme === 'http' || scheme === 'https' || !isDnsProtocol(scheme)) {
    const target = splitUrlTarget(rest)
    if (!target.authority) {
      return '缺少主机地址'
    }
    const hostPort = splitAuthorityHostPort(target.authority)
    if (!hostPort || !isValidDnsHost(hostPort.host)) {
      return '主机名或 IP 不合法（IPv6 需要方括号）'
    }
    if (hostPort.port && !isValidDnsPort(hostPort.port)) {
      return '端口必须是 1-65535 的数字'
    }
    return null
  }
  if (rest.includes('/') || rest.includes('?')) {
    return `${scheme} 不支持路径或查询参数`
  }
  const hostPort = splitHostPort(rest)
  if (!hostPort || !isValidDnsHost(hostPort.host)) {
    return '主机名或 IP 不合法'
  }
  if (hostPort.port && !isValidDnsPort(hostPort.port)) {
    return '端口必须是 1-65535 的数字'
  }
  return null
}

/** 按结构化草稿构建 server 字符串；未知/额外片段按原顺序保留。 */
export function buildDnsServer(draft: DnsServerDraft): string {
  const { protocol } = draft
  const host = normalizeDnsHost(draft.host)
  const port = draft.port.trim()
  const path = draft.path.trim()
  const tokens: string[] = []
  const emitted = new Set<DnsParamKey>()
  const emitParam = (key: DnsParamKey): void => {
    if (emitted.has(key)) {
      return
    }
    emitted.add(key)
    if (key === 'proxy') {
      const value = draft.params.proxy.trim()
      if (value) {
        tokens.push(value)
      }
      return
    }
    const value = key === 'ecs' || key === 'name-cert-verify' ? draft.params[key].trim() : draft.params[key]
    if (value) {
      tokens.push(`${key}=${value}`)
    }
  }
  for (const part of draft.parts) {
    if (part.kind === 'param') {
      emitParam(part.key)
    } else if (part.token !== '') {
      tokens.push(part.token)
    }
  }
  for (const key of DNS_PARAM_KEYS) {
    emitParam(key)
  }
  let base: string
  const authority = `${formatHostForAuthority(host)}${port ? `:${port}` : ''}`
  switch (protocol) {
    case 'plain':
      base = authority
      break
    case 'system':
      base = 'system'
      break
    case 'dhcp':
      base = `dhcp://${host}`
      break
    case 'rcode':
      base = `rcode://${host}`
      break
    case 'http':
    case 'https':
      base = `${protocol}://${authority}${path}`
      break
    default:
      base = `${protocol}://${authority}`
  }
  return tokens.length > 0 ? `${base}#${tokens.join('&')}` : base
}

export interface DnsServerSummary {
  protocolLabel: string
  address: string
  parameterSummary: string[]
  structured: boolean
  rawOnlyReason?: string
}

/** 表格摘要：协议、地址与片段参数；无法结构化时按原始 base 展示。 */
export function describeDnsServer(raw: string): DnsServerSummary {
  const parsed = parseDnsServer(raw)
  if (parsed.mode === 'structured' && parsed.draft) {
    const draft = parsed.draft
    const spec = DNS_PROTOCOL_SPECS[draft.protocol]
    const host = normalizeDnsHost(draft.host)
    const hostPort = `${formatHostForAuthority(host)}${draft.port ? `:${draft.port}` : ''}`
    let address: string
    switch (draft.protocol) {
      case 'system':
        address = 'system'
        break
      case 'dhcp':
        address = draft.host
        break
      case 'rcode':
        address = draft.host
        break
      case 'http':
      case 'https':
        address = `${hostPort}${draft.path}`
        break
      default:
        address = hostPort
    }
    const built = buildDnsServer(draft)
    const hash = built.indexOf('#')
    const fragment = hash >= 0 ? built.slice(hash + 1) : ''
    return {
      protocolLabel: spec.label,
      address,
      parameterSummary: fragment ? fragment.split('&').filter(Boolean) : [],
      structured: true,
    }
  }
  const trimmed = raw.trim()
  const hash = trimmed.indexOf('#')
  const base = hash >= 0 ? trimmed.slice(0, hash) : trimmed
  const fragment = hash >= 0 ? trimmed.slice(hash + 1) : ''
  const schemeIndex = base.indexOf('://')
  const scheme = schemeIndex > 0 ? base.slice(0, schemeIndex).toLowerCase() : ''
  return {
    protocolLabel: scheme || '原始',
    address:
      scheme && (isDnsProtocol(scheme) || base.length > scheme.length + 3)
        ? base.slice(schemeIndex + 3)
        : base,
    parameterSummary: fragment ? fragment.split('&').filter(Boolean) : [],
    structured: false,
    rawOnlyReason: parsed.reason,
  }
}

/* -------------------------------------------------------------------------- */
/* 结构化字段校验（源编辑器）                                                   */
/* -------------------------------------------------------------------------- */

export function validateServerHost(protocol: DnsProtocol, rawHost: string): string | null {
  const host = rawHost.trim()
  const spec = DNS_PROTOCOL_SPECS[protocol]
  if (spec.hostKind === 'none') {
    return null
  }
  if (!host) {
    if (spec.hostKind === 'rcode') {
      return '请选择 rcode 值'
    }
    if (spec.hostKind === 'dhcp') {
      return '请输入网卡名'
    }
    return '请输入主机名或 IP'
  }
  if (hasControlChars(host) || /\s/.test(host)) {
    return '主机名或 IP 不能包含空白或控制字符'
  }
  if (spec.hostKind === 'ip') {
    return isIpLiteral(host) ? null : '无协议条目必须是纯 IP 地址（IPv4 或 IPv6），例如 223.5.5.5'
  }
  if (spec.hostKind === 'dhcp') {
    return /[/?]/.test(host) ? '网卡名不能包含 / 或 ?' : null
  }
  if (spec.hostKind === 'rcode') {
    return (DNS_RCODE_VALUES as readonly string[]).includes(host) ? null : '请选择受支持的 rcode 值'
  }
  return isValidDnsHost(host) ? null : '主机名或 IP 不合法（IPv6 需要方括号；主机名仅支持字母、数字、-、_）'
}

export function validateServerPort(protocol: DnsProtocol, rawPort: string): string | null {
  const spec = DNS_PROTOCOL_SPECS[protocol]
  if (!spec.port) {
    return null
  }
  const port = rawPort.trim()
  if (!port) {
    return null
  }
  return isValidDnsPort(port) ? null : '端口必须是 1-65535 的数字'
}

export function validateServerPath(protocol: DnsProtocol, rawPath: string): string | null {
  const spec = DNS_PROTOCOL_SPECS[protocol]
  if (!spec.path) {
    return null
  }
  const path = rawPath.trim()
  if (!path) {
    return null
  }
  if (!path.startsWith('/')) {
    return 'DoH 路径必须以 / 开头，例如 /dns-query'
  }
  if (!isValidPathText(path)) {
    return 'DoH 路径不能包含空白、控制字符或 #'
  }
  return null
}

export function validateEcsParam(raw: string): string | null {
  const value = raw.trim()
  if (!value) {
    return null
  }
  return isValidEcsValue(value)
    ? null
    : 'ecs 必须是 IP 或 CIDR，例如 1.2.3.4、1.2.3.4/24 或 2001:db8::/32'
}

export function validateNameCertVerifyParam(raw: string): string | null {
  const value = raw.trim()
  if (!value) {
    return null
  }
  if (/\s/.test(value) || !isValidDnsHost(value)) {
    return 'name-cert-verify 应为证书校验使用的 DNS 名称，例如 dns.example.com'
  }
  return null
}

export function validateProxyParam(raw: string): string | null {
  const value = raw.trim()
  if (!value) {
    return null
  }
  if (hasControlChars(value)) {
    return 'proxy 不能包含控制字符'
  }
  if (/[&=]/.test(value)) {
    return 'proxy 写入裸片段（如 #Proxy、#RULES、#en0），不能包含 & 或 ='
  }
  return null
}

/** 表格与校验展示用：草稿当前已设置的片段，按实际输出顺序。 */
export function draftFragmentTokens(draft: DnsServerDraft): string[] {
  const built = buildDnsServer(draft)
  const hash = built.indexOf('#')
  return hash >= 0 ? built.slice(hash + 1).split('&').filter(Boolean) : []
}

/** 当前协议不在表单中展示但仍会原样保留的参数（切换协议后不丢）。 */
export function hiddenSetParams(
  draft: DnsServerDraft,
): Array<{ key: DnsParamKey; token: string }> {
  const visible = new Set(DNS_PROTOCOL_SPECS[draft.protocol].params)
  const result: Array<{ key: DnsParamKey; token: string }> = []
  for (const key of DNS_PARAM_KEYS) {
    if (visible.has(key)) {
      continue
    }
    if (key === 'proxy') {
      if (draft.params.proxy.trim()) {
        result.push({ key, token: draft.params.proxy.trim() })
      }
      continue
    }
    const value = draft.params[key]
    if (value) {
      result.push({ key, token: `${key}=${value}` })
    }
  }
  return result
}

const KNOWN_DNS_SCHEMES = new Set([
  'udp',
  'tcp',
  'tls',
  'http',
  'https',
  'quic',
  'h3',
  'dhcp',
  'system',
  'rcode',
  'ts',
  'et',
])

function isPureIpHost(host: string): boolean {
  return isIpLiteral(stripBrackets(host))
}

/**
 * 与后端 ValidDefaultNameserverEntry 一致：仅纯 IP（可带受支持 scheme/端口，或
 * https://IP/path）或 system；主机名、dhcp:// 等不可用于 default-nameserver。
 */
export function isValidDefaultNameserverEntry(entry: string): boolean {
  const trimmed = entry.trim()
  if (!trimmed) {
    return false
  }
  const hash = trimmed.indexOf('#')
  let base = (hash >= 0 ? trimmed.slice(0, hash) : trimmed).trim()
  if (!base) {
    return false
  }
  if (base.toLowerCase() === 'system') {
    return true
  }
  const schemeIndex = base.indexOf('://')
  if (schemeIndex > 0) {
    const scheme = base.slice(0, schemeIndex).toLowerCase()
    if (!KNOWN_DNS_SCHEMES.has(scheme)) {
      return false
    }
    if (scheme === 'https' || scheme === 'h3' || scheme === 'http') {
      // Go url.Parse + Hostname() 必须是 IP 字面量。
      let rest = base.slice(schemeIndex + 3)
      const slash = rest.search(/[/?#]/)
      if (slash >= 0) {
        rest = rest.slice(0, slash)
      }
      const at = rest.lastIndexOf('@')
      const hostPort = at >= 0 ? rest.slice(at + 1) : rest
      const split = splitAuthorityHostPort(hostPort)
      return split !== null && isPureIpHost(split.host)
    }
    base = base.slice(schemeIndex + 3)
  } else if (schemeIndex === 0) {
    return false
  }
  const hostPort = splitHostPort(base)
  return hostPort !== null && isPureIpHost(hostPort.host)
}
