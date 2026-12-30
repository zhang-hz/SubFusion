import { useMemo, useState } from 'react'
import {
  Alert,
  Button,
  Card,
  Col,
  Flex,
  Form,
  Input,
  Modal,
  Row,
  Segmented,
  Select,
  Space,
  Tag,
  Typography,
} from 'antd'
import type { DNSSource } from '../../api/types'
import {
  DNS_PROTOCOL_OPTIONS,
  DNS_PROTOCOL_SPECS,
  DNS_PROTOCOLS,
  DNS_RCODE_VALUES,
  buildDnsServer,
  emptyDnsParams,
  hiddenSetParams,
  parseDnsServer,
  validateDnsServer,
  type DnsParamKey,
  type DnsProtocol,
} from '../../utils/dnsModel'
import { nextDnsSourceId } from '../../utils/dnsDraft'
import {
  draftFromServerEditorState,
  initialSourceEditorState,
  validateSourceEditorState,
  type SourceEditorState,
  type SourceFieldErrors,
} from '../../utils/dnsSourceForm'

interface DnsSourceEditorModalProps {
  /** 待编辑源；null 表示新建。父组件在打开时挂载本弹窗。 */
  source: DNSSource | null
  sources: readonly DNSSource[]
  onCancel: () => void
  onSubmit: (source: DNSSource) => void
}

function errorProps(message: string | undefined) {
  return message ? { validateStatus: 'error' as const, help: message } : {}
}

/**
 * DNS 源编辑器：居中 Modal。常见协议用结构化字段构建，常用参数写入 # 片段；
 * 未知参数与裸片段（proxy/组名/接口/RULES）原样保留；未知协议或特殊形态回退到
 * 原始 server 字符串，保存前做与服务端一致的语法校验。
 */
export function DnsSourceEditorModal({
  source,
  sources,
  onCancel,
  onSubmit,
}: DnsSourceEditorModalProps) {
  const [state, setState] = useState<SourceEditorState>(() => initialSourceEditorState(source))
  const [submitted, setSubmitted] = useState(false)
  const id = source?.id ?? nextDnsSourceId(sources)

  const updateState = (patch: Partial<SourceEditorState>): void => {
    setState((previous) => ({ ...previous, ...patch }))
  }

  const updateParam = (key: DnsParamKey, value: string): void => {
    setState((previous) => ({
      ...previous,
      params: { ...previous.params, [key]: value },
    }))
  }

  const draft = useMemo(() => draftFromServerEditorState(state), [state])
  const validation = useMemo(
    () => validateSourceEditorState(state, id, sources),
    [state, id, sources],
  )
  const shownErrors: SourceFieldErrors = submitted ? validation.errors : {}
  const spec = DNS_PROTOCOL_SPECS[state.protocol]
  const builtServer = state.mode === 'structured' ? validation.server : state.raw.trim()
  const extras = state.parts.filter(
    (part): part is { kind: 'extra'; token: string } => part.kind === 'extra',
  )
  const hiddenParams = state.mode === 'structured' ? hiddenSetParams(draft) : []
  const rawError = state.mode === 'raw' && state.raw.trim() ? validateDnsServer(state.raw) : null
  const rawScheme = /^([A-Za-z][A-Za-z0-9+.-]*):\/\//.exec(state.raw.trim())?.[1]?.toLowerCase() ?? ''
  const unknownRawScheme =
    state.mode === 'raw' && rawScheme && !(DNS_PROTOCOLS as readonly string[]).includes(rawScheme)
      ? rawScheme
      : ''

  const handleProtocolChange = (next: DnsProtocol): void => {
    setState((previous) => {
      let path = previous.path
      if ((next === 'http' || next === 'https') && !path.trim()) {
        path = '/dns-query'
      }
      let host = previous.host
      if (
        next === 'rcode' &&
        !(DNS_RCODE_VALUES as readonly string[]).includes(host)
      ) {
        host = 'success'
      }
      return { ...previous, protocol: next, path, host }
    })
  }

  const switchToRaw = (): void => {
    setState((previous) => ({
      ...previous,
      mode: 'raw',
      raw: buildDnsServer(draftFromServerEditorState(previous)),
      rawNote: '',
    }))
    setSubmitted(false)
  }

  const switchToStructured = (): void => {
    const parsed = parseDnsServer(state.raw)
    if (parsed.mode === 'structured' && parsed.draft) {
      setState((previous) => ({
        ...previous,
        mode: 'structured',
        protocol: parsed.draft?.protocol ?? previous.protocol,
        host: parsed.draft?.host ?? '',
        port: parsed.draft?.port ?? '',
        path: parsed.draft?.path ?? '',
        params: parsed.draft?.params ?? emptyDnsParams(),
        parts: parsed.draft?.parts ?? [],
        rawNote: '',
      }))
      setSubmitted(false)
      return
    }
    setState((previous) => ({
      ...previous,
      rawNote: parsed.reason ?? '无法把当前原始字符串解析为结构化字段',
    }))
    setSubmitted(false)
  }

  const handleSubmit = (): void => {
    setSubmitted(true)
    if (!validation.valid) {
      return
    }
    onSubmit({ id, name: state.name.trim(), server: validation.server })
  }

  const renderParams = () => {
    if (spec.params.length === 0) {
      return null
    }
    return (
      <Flex vertical gap="small">
        <Typography.Title level={5}>常用参数（写入 # 片段，可留空）</Typography.Title>
        <Row gutter={[16, 0]}>
          {spec.params.includes('h3') ? (
            <Col xs={24} md={8}>
              <Form.Item label="h3" tooltip="DoH 强制使用 HTTP/3（写入 h3=true）">
                <Select
                  aria-label="h3"
                  allowClear
                  placeholder="不设置"
                  value={state.params.h3 || undefined}
                  options={[
                    { value: 'true', label: 'true（启用）' },
                    { value: 'false', label: 'false（禁用）' },
                  ]}
                  onChange={(value: string | undefined) => {
                    updateParam('h3', value ?? '')
                  }}
                />
              </Form.Item>
            </Col>
          ) : null}
          {spec.params.includes('skip-cert-verify') ? (
            <Col xs={24} md={8}>
              <Form.Item label="skip-cert-verify" tooltip="跳过服务器证书校验（写入 skip-cert-verify=true）">
                <Select
                  aria-label="skip-cert-verify"
                  allowClear
                  placeholder="不设置"
                  value={state.params['skip-cert-verify'] || undefined}
                  options={[
                    { value: 'true', label: 'true（跳过校验）' },
                    { value: 'false', label: 'false（校验证书）' },
                  ]}
                  onChange={(value: string | undefined) => {
                    updateParam('skip-cert-verify', value ?? '')
                  }}
                />
              </Form.Item>
            </Col>
          ) : null}
          {spec.params.includes('name-cert-verify') ? (
            <Col xs={24} md={8}>
              <Form.Item
                label="name-cert-verify"
                tooltip="指定证书校验使用的 DNS 名称（mihomo name-cert-verify）"
                {...errorProps(shownErrors.nameCertVerify)}
              >
                <Input
                  aria-label="name-cert-verify"
                  value={state.params['name-cert-verify']}
                  placeholder="例如 dns.example.com"
                  onChange={(event) => {
                    updateParam('name-cert-verify', event.target.value)
                  }}
                />
              </Form.Item>
            </Col>
          ) : null}
          {spec.params.includes('ecs') ? (
            <Col xs={24} md={8}>
              <Form.Item label="ecs" tooltip="EDNS Client Subnet：IP 或 CIDR" {...errorProps(shownErrors.ecs)}>
                <Input
                  aria-label="ecs"
                  value={state.params.ecs}
                  placeholder="例如 1.2.3.4 或 1.2.3.4/24"
                  onChange={(event) => {
                    updateParam('ecs', event.target.value)
                  }}
                />
              </Form.Item>
            </Col>
          ) : null}
          {spec.params.includes('proxy') ? (
            <Col xs={24} md={8}>
              <Form.Item
                label="proxy（组名 / 接口 / RULES）"
                tooltip="写入裸片段：组名走指定代理，en0 等走指定网卡，RULES 表示遵守规则"
                extra="写入裸片段（例如 #Proxy、#en0、#RULES），不是 key=value 参数。"
                {...errorProps(shownErrors.proxy)}
              >
                <Input
                  aria-label="proxy"
                  value={state.params.proxy}
                  placeholder="例如 Proxy、en0 或 RULES"
                  onChange={(event) => {
                    updateParam('proxy', event.target.value)
                  }}
                />
              </Form.Item>
            </Col>
          ) : null}
        </Row>
      </Flex>
    )
  }

  const preservedTokens: string[] = [
    ...extras.map((part) => part.token),
    ...hiddenParams.map((param) => `#${param.token}`),
  ]

  return (
    <Modal
      title={source ? '编辑 DNS 源' : '新建 DNS 源'}
      open
      centered
      width={720}
      destroyOnHidden
      onCancel={onCancel}
      footer={
        <Space>
          <Button onClick={onCancel}>取消</Button>
          <Button type="primary" onClick={handleSubmit}>
            保存源
          </Button>
        </Space>
      }
    >
      <Flex vertical gap="middle">
        <Typography.Text type="secondary">
          源 ID：{id}（内部引用，自动生成且不可修改；分组通过 ID 引用源）
        </Typography.Text>
        <Form layout="vertical">
          <Form.Item label="名称" required {...errorProps(shownErrors.name)}>
            <Input
              aria-label="源名称"
              value={state.name}
              placeholder="例如 AliDNS"
              onChange={(event) => {
                updateState({ name: event.target.value })
              }}
            />
          </Form.Item>
          <Form.Item label="编辑方式">
            <Segmented
              value={state.mode}
              options={[
                { label: '结构化字段', value: 'structured' },
                { label: '原始 server 字符串', value: 'raw' },
              ]}
              onChange={(value) => {
                if (value === 'raw') {
                  switchToRaw()
                } else {
                  switchToStructured()
                }
              }}
            />
          </Form.Item>

          {state.mode === 'raw' ? (
            <Flex vertical gap="middle">
              {state.rawNote ? (
                <Alert
                  type="warning"
                  showIcon
                  closable
                  title="无法用结构化字段表示"
                  description={`${state.rawNote}。可继续用原始 server 字符串编辑；保存前会校验语法。`}
                />
              ) : null}
              <Form.Item label="原始 server 字符串" required {...errorProps(shownErrors.raw)}>
                <Input.TextArea
                  aria-label="原始 server 字符串"
                  value={state.raw}
                  autoSize={{ minRows: 3, maxRows: 6 }}
                  placeholder="例如 https://dns.alidns.com/dns-query#h3=true 或 tls://1.1.1.1:853"
                  onChange={(event) => {
                    updateState({ raw: event.target.value })
                  }}
                />
              </Form.Item>
              {state.raw.trim() ? (
                rawError ? (
                  <Alert
                    type="error"
                    showIcon
                    title="server 字符串语法校验未通过"
                    description={rawError}
                  />
                ) : (
                  <Alert
                    type="info"
                    showIcon
                    closable
                    title="server 字符串语法校验通过"
                    description={
                      unknownRawScheme
                        ? `未内置协议 ${unknownRawScheme}：已按 URL 形态通过语法校验；保存后由后端与 mihomo 最终校验。`
                        : '未知参数与裸片段会原样保存；保存后由后端与 mihomo 最终校验。'
                    }
                  />
                )
              ) : null}
            </Flex>
          ) : (
            <Flex vertical gap="small">
              <Form.Item label="协议" required>
                <Select
                  aria-label="协议"
                  showSearch
                  optionFilterProp="label"
                  value={state.protocol}
                  options={DNS_PROTOCOL_OPTIONS}
                  onChange={(value: DnsProtocol) => {
                    handleProtocolChange(value)
                  }}
                />
              </Form.Item>
              <Row gutter={[16, 0]}>
                {spec.hostKind === 'none' ? null : (
                  <Col xs={24} md={spec.port ? 14 : 24}>
                    <Form.Item
                      label={spec.hostLabel}
                      required
                      {...errorProps(shownErrors.host)}
                    >
                      {spec.hostKind === 'rcode' ? (
                        <Select
                          aria-label={spec.hostLabel}
                          value={state.host || undefined}
                          placeholder="选择 rcode"
                          options={DNS_RCODE_VALUES.map((value) => ({ value, label: value }))}
                          onChange={(value: string) => {
                            updateState({ host: value })
                          }}
                        />
                      ) : (
                        <Input
                          aria-label={
                            spec.hostKind === 'dhcp'
                              ? '网卡名'
                              : spec.hostKind === 'ip'
                                ? 'IP 地址'
                                : '主机 / 地址'
                          }
                          value={state.host}
                          placeholder={spec.hostPlaceholder}
                          onChange={(event) => {
                            updateState({ host: event.target.value })
                          }}
                        />
                      )}
                    </Form.Item>
                  </Col>
                )}
                {spec.port ? (
                  <Col xs={24} md={spec.hostKind === 'none' ? 24 : 10}>
                    <Form.Item
                      label="端口（可空）"
                      tooltip="留空使用该协议的默认端口"
                      {...errorProps(shownErrors.port)}
                    >
                      <Input
                        aria-label="端口"
                        value={state.port}
                        inputMode="numeric"
                        placeholder={spec.portPlaceholder}
                        onChange={(event) => {
                          updateState({ port: event.target.value })
                        }}
                      />
                    </Form.Item>
                  </Col>
                ) : null}
              </Row>
              {spec.path ? (
                <Form.Item
                  label="DoH 路径"
                  extra="通常为 /dns-query；可包含查询串（例如 /dns-query?x=1），留空则不带路径。"
                  {...errorProps(shownErrors.path)}
                >
                  <Input
                    aria-label="DoH 路径"
                    value={state.path}
                    placeholder="/dns-query"
                    onChange={(event) => {
                      updateState({ path: event.target.value })
                    }}
                  />
                </Form.Item>
              ) : null}
              {state.protocol === 'system' ? (
                <Alert
                  type="info"
                  showIcon
                  closable
                  title="system 使用系统 DNS"
                  description="无需主机、端口、路径或常用参数；片段仅在原始模式中编辑。"
                />
              ) : null}
              {renderParams()}
              {preservedTokens.length > 0 ? (
                <Alert
                  type="info"
                  showIcon
                  closable
                  title={`已保留的片段（${preservedTokens.length}）`}
                  description={
                    <Flex vertical gap="small">
                      <Space wrap>
                        {preservedTokens.map((token, index) => (
                          <Tag key={`${token}-${index}`}>{token}</Tag>
                        ))}
                      </Space>
                      <Typography.Text type="secondary">
                        未知参数、裸片段与当前协议未展示的参数会原样保留；如需修改或删除，请切换到“原始 server 字符串”。
                      </Typography.Text>
                    </Flex>
                  }
                />
              ) : null}
              {shownErrors.general ? (
                <Alert
                  type="error"
                  showIcon
                  title="server 字符串校验未通过"
                  description={shownErrors.general}
                />
              ) : null}
              <Card size="small" title="最终 server 字符串（保存前预览）">
                <Typography.Text code data-testid="dns-server-preview">
                  {builtServer || '—'}
                </Typography.Text>
              </Card>
            </Flex>
          )}
        </Form>
      </Flex>
    </Modal>
  )
}
