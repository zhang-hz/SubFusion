// 路由中间模型的展示标签。导入预览向导和路由编辑器的结构化 Tabs 共用同一套
// 映射，避免两处对 kind/type 的标签不一致。

export const groupTypeLabels: Record<string, string> = {
  select: '手动选择',
  'url-test': '自动测速',
  fallback: '故障转移',
  'load-balance': '负载均衡',
}

export const memberKindLabels: Record<string, string> = {
  all: '全部节点',
  match: '匹配',
  ref: '引用',
  literal: '内置代理',
  group_id: '源序号',
  insert_group_id: '插入组',
  source_group: '源分组',
  node_type: '节点类型',
  port: '端口',
  server: '服务器',
}

export const rulesetKindLabels: Record<string, string> = {
  url: 'URL 规则集',
  geosite: 'GEOSITE',
  geoip: 'GEOIP',
  inline: '内联规则',
}

export const rulesetKindColors: Record<string, string> = {
  url: 'blue',
  geosite: 'purple',
  geoip: 'cyan',
  inline: 'green',
}

export const rulesetFormatLabels: Record<string, string> = {
  auto: '自动识别',
  classical: 'classical',
  domain: 'domain',
  ipcidr: 'ipcidr',
}

/** RulesetSourceLike 是规则集“标识”列需要的来源字段；导入预览与详情共用。 */
export interface RulesetSourceLike {
  kind?: string
  url?: string
  geosite?: string
  geoip?: string
  inline?: string[]
  items?: number
}
