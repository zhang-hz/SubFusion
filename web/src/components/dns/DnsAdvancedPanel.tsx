import {
  Alert,
  Card,
  Col,
  Flex,
  Form,
  Input,
  InputNumber,
  Row,
  Select,
  Switch,
  Tag,
  Typography,
} from 'antd'
import type { DnsAdvancedFormValues, DnsDraft, DnsValidationIssue } from '../../utils/dnsDraft'
import { DnsIssuesAlert } from './DnsIssuesAlert'

interface DnsAdvancedPanelProps {
  draft: DnsDraft
  issues: readonly DnsValidationIssue[]
  disabled: boolean
  onChange: (draft: DnsDraft) => void
}

type IntField = 'ipv6-timeout' | 'listen-routing-mark' | 'fake-ip-ttl' | 'cache-max-size'

/** 高级子页各卡片统一使用相同栅格间距与顶部对齐。 */
const GRID_GUTTER: [number, number] = [16, 0]

/**
 * 高级子页：编辑模型之外、仍存 Base 的 DNS 字段（开关注释、监听与解析、
 * fake-ip、缓存等）。fallback-filter 与 fallback 组在「DNS 策略」页一起编辑。
 * 保存时提交全部已知高级字段；未在表单展示的未知 Base DNS 字段保持原样。
 */
export function DnsAdvancedPanel({ draft, issues, disabled, onChange }: DnsAdvancedPanelProps) {
  const advanced = draft.advanced

  const update = (patch: Partial<DnsAdvancedFormValues>): void => {
    onChange({ ...draft, advanced: { ...draft.advanced, ...patch } })
  }

  // 空 InputNumber 用 NaN 表示非法输入：校验会提示“必须是非负整数”并阻断保存，
  // 不会把空值静默当作 0 提交。
  const updateInt = (field: IntField, value: number | null): void => {
    update({ [field]: typeof value === 'number' ? value : Number.NaN })
  }

  const intValue = (value: number): number | null => (Number.isFinite(value) ? value : null)

  const switchItem = (
    field: keyof Pick<
      DnsAdvancedFormValues,
      | 'enable'
      | 'prefer-h3'
      | 'ipv6'
      | 'use-hosts'
      | 'use-system-hosts'
      | 'respect-rules'
      | 'fallback-lazy-query'
      | 'direct-nameserver-follow-policy'
    >,
    label: string,
    tooltip: string,
  ) => (
    <Col xs={24} sm={12} md={8}>
      <Form.Item label={label} tooltip={tooltip}>
        <Switch
          aria-label={field}
          checked={Boolean(advanced[field])}
          disabled={disabled}
          onChange={(checked) => {
            update({ [field]: checked })
          }}
        />
      </Form.Item>
    </Col>
  )

  return (
    <Flex vertical gap="middle">
      <DnsIssuesAlert title="高级 DNS 校验未通过" issues={issues} />

      <Card title="基础开关" size="small">
        <Form layout="vertical">
          <Row gutter={GRID_GUTTER} align="top">
            {switchItem('enable', 'enable（启用 DNS）', '关闭后不启用 DNS 模块；模型仍要求 nameserver 角色有效')}
            {switchItem('prefer-h3', 'prefer-h3', 'DoH 并发尝试 HTTP/3')}
            {switchItem('ipv6', 'ipv6', '启用 IPv6 解析与 AAAA 查询')}
            {switchItem('use-hosts', 'use-hosts', '使用 Base hosts 中的静态映射')}
            {switchItem('use-system-hosts', 'use-system-hosts', '使用系统 hosts')}
            {switchItem('respect-rules', 'respect-rules', 'DNS 服务器连接遵守规则；依赖源生成 proxy-server-nameserver')}
            {switchItem('fallback-lazy-query', 'fallback-lazy-query', '仅在需要时并发/惰性查询 fallback 组')}
            {switchItem(
              'direct-nameserver-follow-policy',
              'direct-nameserver-follow-policy',
              'direct-nameserver 是否跟随 nameserver-policy 规则',
            )}
          </Row>
        </Form>
      </Card>

      <Card title="监听与解析" size="small">
        <Form layout="vertical">
          <Row gutter={GRID_GUTTER} align="top">
            <Col xs={24} md={8}>
              <Form.Item
                label="listen"
                tooltip="留空不监听；格式 host:port，例如 0.0.0.0:7874"
              >
                <Input
                  aria-label="listen"
                  value={advanced.listen}
                  placeholder="留空不监听，例如 0.0.0.0:7874"
                  disabled={disabled}
                  onChange={(event) => {
                    update({ listen: event.target.value })
                  }}
                />
              </Form.Item>
            </Col>
            <Col xs={24} md={8}>
              <Form.Item
                label="listen-routing-mark"
                tooltip="监听套接字的路由标记（整数，0 表示不设置）"
              >
                <InputNumber
                  aria-label="listen-routing-mark"
                  min={0}
                  value={intValue(advanced['listen-routing-mark'])}
                  disabled={disabled}
                  onChange={(value) => {
                    updateInt('listen-routing-mark', value)
                  }}
                />
              </Form.Item>
            </Col>
            <Col xs={24} md={8}>
              <Form.Item label="ipv6-timeout" tooltip="AAAA 查询等待时间（毫秒）">
                <InputNumber
                  aria-label="ipv6-timeout"
                  min={0}
                  suffix="ms"
                  value={intValue(advanced['ipv6-timeout'])}
                  disabled={disabled}
                  onChange={(value) => {
                    updateInt('ipv6-timeout', value)
                  }}
                />
              </Form.Item>
            </Col>
          </Row>
        </Form>
      </Card>

      <Card title="fake-ip" size="small">
        <Form layout="vertical">
          <Row gutter={GRID_GUTTER} align="top">
            <Col xs={24} md={12}>
              <Form.Item
                label="enhanced-mode"
                tooltip="fake-ip 返回伪造 IP 并在连接时还原；redir-host 返回真实 IP"
              >
                <Select
                  aria-label="enhanced-mode"
                  value={advanced['enhanced-mode']}
                  disabled={disabled}
                  options={[
                    { value: 'fake-ip', label: 'fake-ip' },
                    { value: 'redir-host', label: 'redir-host' },
                  ]}
                  onChange={(value: 'fake-ip' | 'redir-host') => {
                    update({ 'enhanced-mode': value })
                  }}
                />
              </Form.Item>
            </Col>
            <Col xs={24} md={12}>
              <Form.Item label="fake-ip-range" tooltip="fake-ip 地址池（IPv4 CIDR）">
                <Input
                  aria-label="fake-ip-range"
                  value={advanced['fake-ip-range']}
                  placeholder="198.18.0.1/16"
                  disabled={disabled}
                  onChange={(event) => {
                    update({ 'fake-ip-range': event.target.value })
                  }}
                />
              </Form.Item>
            </Col>
          </Row>
          <Row gutter={GRID_GUTTER} align="top">
            <Col xs={24} md={12}>
              <Form.Item label="fake-ip-range6" tooltip="IPv6 fake-ip 地址池；留空不启用">
                <Input
                  aria-label="fake-ip-range6"
                  value={advanced['fake-ip-range6']}
                  placeholder="留空，或 IPv6 CIDR"
                  disabled={disabled}
                  onChange={(event) => {
                    update({ 'fake-ip-range6': event.target.value })
                  }}
                />
              </Form.Item>
            </Col>
            <Col xs={24} md={12}>
              <Form.Item label="fake-ip-ttl" tooltip="fake-ip 应答的 TTL（秒）">
                <InputNumber
                  aria-label="fake-ip-ttl"
                  min={0}
                  suffix="秒"
                  value={intValue(advanced['fake-ip-ttl'])}
                  disabled={disabled}
                  onChange={(value) => {
                    updateInt('fake-ip-ttl', value)
                  }}
                />
              </Form.Item>
            </Col>
          </Row>
          <Row gutter={GRID_GUTTER} align="top">
            <Col xs={24} md={12}>
              <Form.Item
                label="fake-ip-filter"
                tooltip="每项回车添加；mode=rule 时可直接写规则表达式（可含逗号）。"
              >
                <Select
                  aria-label="fake-ip-filter"
                  mode="tags"
                  value={advanced['fake-ip-filter']}
                  placeholder="例如 +.lan、*.local 或 DOMAIN-SUFFIX,local"
                  disabled={disabled}
                  onChange={(values: string[]) => {
                    update({ 'fake-ip-filter': values })
                  }}
                />
              </Form.Item>
            </Col>
            <Col xs={24} md={12}>
              <Form.Item
                label="fake-ip-filter-mode"
                tooltip="blacklist：列表内不返回 fake-ip；whitelist：仅列表内返回；rule：列表按规则表达式解释"
              >
                <Select
                  aria-label="fake-ip-filter-mode"
                  value={advanced['fake-ip-filter-mode']}
                  disabled={disabled}
                  options={[
                    { value: 'blacklist', label: 'blacklist（列表内不返回 fake-ip）' },
                    { value: 'whitelist', label: 'whitelist（仅列表内返回）' },
                    { value: 'rule', label: 'rule（规则表达式）' },
                  ]}
                  onChange={(value: 'blacklist' | 'whitelist' | 'rule') => {
                    update({ 'fake-ip-filter-mode': value })
                  }}
                />
              </Form.Item>
            </Col>
          </Row>
        </Form>
      </Card>

      <Card title="缓存" size="small">
        <Form layout="vertical">
          <Row gutter={GRID_GUTTER} align="top">
            <Col xs={24} md={12}>
              <Form.Item label="cache-algorithm" tooltip="空表示使用默认算法；可选 lru 或 arc">
                <Select
                  aria-label="cache-algorithm"
                  value={advanced['cache-algorithm']}
                  disabled={disabled}
                  options={[
                    { value: '', label: '默认（空）' },
                    { value: 'lru', label: 'lru' },
                    { value: 'arc', label: 'arc' },
                  ]}
                  onChange={(value: '' | 'lru' | 'arc') => {
                    update({ 'cache-algorithm': value })
                  }}
                />
              </Form.Item>
            </Col>
            <Col xs={24} md={12}>
              <Form.Item label="cache-max-size" tooltip="DNS 缓存最大条目数">
                <InputNumber
                  aria-label="cache-max-size"
                  min={0}
                  value={intValue(advanced['cache-max-size'])}
                  disabled={disabled}
                  onChange={(value) => {
                    updateInt('cache-max-size', value)
                  }}
                />
              </Form.Item>
            </Col>
          </Row>
        </Form>
      </Card>

      {draft.unknownAdvancedKeys.length > 0 ? (
        <Alert
          type="warning"
          showIcon
          closable
          title="Base 中保留了表单未展示的未知 DNS 字段"
          description={
            <Flex vertical gap={4}>
              <Flex wrap gap={4}>
                {draft.unknownAdvancedKeys.map((key) => (
                  <Tag key={key}>{key}</Tag>
                ))}
              </Flex>
              <Typography.Text type="secondary">
                这些字段不在表单中编辑；保存 DNS 时不会发送或删除它们，后端会原样保留在 Base 中。
              </Typography.Text>
            </Flex>
          }
        />
      ) : null}
    </Flex>
  )
}
