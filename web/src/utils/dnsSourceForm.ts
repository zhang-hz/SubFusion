import type { DNSSource } from '../api/types'
import {
  DNS_PROTOCOL_SPECS,
  buildDnsServer,
  emptyDnsParams,
  hasControlChars,
  parseDnsServer,
  validateDnsServer,
  validateEcsParam,
  validateNameCertVerifyParam,
  validateProxyParam,
  validateServerHost,
  validateServerPath,
  validateServerPort,
  type DnsCommonParams,
  type DnsFragmentPart,
  type DnsProtocol,
  type DnsServerDraft,
} from './dnsModel'

export interface SourceEditorState {
  name: string
  mode: 'structured' | 'raw'
  protocol: DnsProtocol
  host: string
  port: string
  path: string
  params: DnsCommonParams
  raw: string
  /** 原始 server 无法结构化时的原因；显示在 raw 模式提示中。 */
  rawNote: string
  /** 结构化模式的片段顺序（参数占位 + 未知片段原样保留）。 */
  parts: DnsFragmentPart[]
}

export interface SourceFieldErrors {
  name?: string
  host?: string
  port?: string
  path?: string
  ecs?: string
  nameCertVerify?: string
  proxy?: string
  raw?: string
  general?: string
}

export function initialSourceEditorState(source: DNSSource | null): SourceEditorState {
  if (!source) {
    return {
      name: '',
      mode: 'structured',
      protocol: 'https',
      host: '',
      port: '',
      path: '/dns-query',
      params: emptyDnsParams(),
      raw: '',
      rawNote: '',
      parts: [],
    }
  }
  const parsed = parseDnsServer(source.server)
  if (parsed.mode === 'structured' && parsed.draft) {
    return {
      name: source.name,
      mode: 'structured',
      protocol: parsed.draft.protocol,
      host: parsed.draft.host,
      port: parsed.draft.port,
      path: parsed.draft.path,
      params: parsed.draft.params,
      raw: '',
      rawNote: '',
      parts: parsed.draft.parts,
    }
  }
  return {
    name: source.name,
    mode: 'raw',
    protocol: 'https',
    host: '',
    port: '',
    path: '',
    params: emptyDnsParams(),
    raw: source.server,
    rawNote: parsed.reason ?? '',
    parts: [],
  }
}

export function draftFromServerEditorState(state: SourceEditorState): DnsServerDraft {
  return {
    protocol: state.protocol,
    host: state.host,
    port: state.port,
    path: state.path,
    params: state.params,
    parts: state.parts,
  }
}

export function validateSourceEditorState(
  state: SourceEditorState,
  id: string,
  allSources: readonly DNSSource[],
): { errors: SourceFieldErrors; server: string; valid: boolean } {
  const errors: SourceFieldErrors = {}
  const name = state.name.trim()
  if (!name) {
    errors.name = '请输入源名称'
  } else if (hasControlChars(name)) {
    errors.name = '源名称不能包含控制字符'
  } else if (
    allSources.some((candidate) => candidate.id !== id && candidate.name.trim() === name)
  ) {
    errors.name = `已存在同名 DNS 源「${name}」，请换一个名称`
  }

  if (state.mode === 'raw') {
    const raw = state.raw.trim()
    if (!raw) {
      errors.raw = '请输入原始 server 字符串'
      return { errors, server: raw, valid: false }
    }
    const rawError = validateDnsServer(raw)
    if (rawError) {
      errors.raw = rawError
    }
    return { errors, server: raw, valid: Object.keys(errors).length === 0 }
  }

  const draft = draftFromServerEditorState(state)
  const spec = DNS_PROTOCOL_SPECS[state.protocol]
  const hostError = validateServerHost(state.protocol, state.host)
  if (hostError) {
    errors.host = hostError
  }
  const portError = validateServerPort(state.protocol, state.port)
  if (portError) {
    errors.port = portError
  }
  const pathError = validateServerPath(state.protocol, state.path)
  if (pathError) {
    errors.path = pathError
  }
  if (spec.params.includes('ecs')) {
    const ecsError = validateEcsParam(state.params.ecs)
    if (ecsError) {
      errors.ecs = ecsError
    }
  }
  if (spec.params.includes('name-cert-verify')) {
    const certError = validateNameCertVerifyParam(state.params['name-cert-verify'])
    if (certError) {
      errors.nameCertVerify = certError
    }
  }
  if (spec.params.includes('proxy')) {
    const proxyError = validateProxyParam(state.params.proxy)
    if (proxyError) {
      errors.proxy = proxyError
    }
  }
  const server = buildDnsServer(draft)
  const serverError = validateDnsServer(server)
  if (serverError) {
    errors.general = serverError
  }
  return { errors, server, valid: Object.keys(errors).length === 0 }
}

