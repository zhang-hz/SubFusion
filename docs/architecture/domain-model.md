# 领域模型

## 模型总览

```text
Source ──┐
         ├──(有序子集)──> Profile ──> CurrentConfig ──> Generation
Routing ─┘                  │                              │
                            ├──> BaseConfig                └──> ProviderCurrent
                            └──> RulesetSnapshot (approved / pending)
```

- **全局实体**：Source、Routing、RulesetSnapshot、Settings、Admin、SubscriptionToken。
- **组合实体**：Profile 选择有序源子集与一个 routing，合并自己的 base。
- **运行态实体**：CurrentConfig、Generation、ProviderCurrent、FetchCache。
- **诊断实体**：Diagnostic、ImportTree。

## Source

一个 Source 表示一个机场配置或链接订阅。

| 维度 | 含义 |
|---|---|
| 身份 | 不可变 ID；显示名可修改 |
| 类型 | 完整 mihomo YAML 或链接订阅；运行时按内容识别 |
| 位置 | URL 或粘贴内容 |
| 请求 | 每源 headers/cookies、超时、是否忽略证书错误 |
| 节点处理 | 前缀、include/exclude、伪节点规则 |
| hosts 策略 | merge / ignore |
| DNS 上下文 | 源级 `dns` 段，仅用于推导节点域名解析器 |
| 状态 | 启用/停用；拉取状态与错误 |

Source 的内容所有权属于本系统；上游配置的变化不会直接改写当前配置，只有经过拉取、解析、生成与校验后才可能进入当前 generation。

Source 只贡献三类内容：`proxies`、`dns`、`hosts`。其余顶层段（`proxy-groups`、`rules`、`tun`、`sniffer`、`experimental`、`listeners` 等）被记录为 ignored，不参与最终配置。

## Node

Node 是 Source `proxies` 序列中的一项，保留原始 mapping。

| 属性 | 含义 |
|---|---|
| Raw | 原始 YAML mapping；字段原样保留 |
| Source | 来源 Source 与源内顺序 |
| FinalName | 经过过滤、rename/emoji、机场前缀后的最终名称 |
| Fingerprint | 排除 `name` 后的规范化内容指纹，用于去重 |
| Domains | 需要解析的节点域名集合，含 `server`、`ech-opts.query-server-name`、hosts 别名目标 |
| References | `dialer-proxy` 等需要重写的引用 |

节点池顺序由 profile 中源的选择顺序与源内顺序决定；base 静态节点位于节点池独立区段。`!!GROUPID` 以 profile 的源选择顺序编号，base 静态节点为 `-1`。

不变量：

- 最终名称在节点池内唯一；冲突时追加序号。
- 原始字段不得因命名、分组或输出模式被丢弃。
- 需要解析的域名必须进入对应源的 ResolverScope。
- 引用重写后必须指向已存在的节点或组；否则生成失败。

## Routing

Routing 是 SubFusion 原生 YAML 中间模型，不是 mihomo YAML，也不是 INI。

```text
Routing
├── node_ops         include / exclude / rename / emoji
├── compile_options  enable_rules / overwrite_base_rules
├── groups           组定义与成员
├── rulesets         URL / geosite / geoip / inline
└── rules            显式 mihomo 规则
```

不变量：

- 顶层规则全部内联；不生成 rule-providers。
- 组类型只允许 `select`、`url-test`、`fallback`、`load-balance`。
- 组名唯一；成员引用必须可解析；组依赖无环。
- `MATCH` 唯一且位于规则末尾。
- 规则目标必须是已存在的组、内置代理或子规则。
- 导入来源只作为元数据保存；运行时只读原生模型。URL 来源可在导入后按当前设置重新拉取同步；上传/zip/粘贴/本地路径来源是快照，不可刷新并记录原因。

示例：

```yaml
version: 1
node_ops:
  include: []
  exclude: []
  rename:
    - {match: "剩余流量|到期时间", replace: ""}
  emoji:
    add: true
    remove_old: true
    rules:
      - {match: "(港|HK)", emoji: "🇭🇰"}
compile_options:
  enable_rules: true
  overwrite_base_rules: true
groups:
  - name: "🚀 大流量"
    type: select
    members:
      - {all: true}
  - name: "🇭🇰 香港节点"
    type: url-test
    members:
      - {match: "(港|HK|Hong Kong)"}
    url: "https://cp.cloudflare.com/generate_204"
    interval: 300
    tolerance: 50
  - name: "🎯 Direct"
    type: select
    members:
      - {ref: "DIRECT"}
rulesets:
  - {group: "🎯 Direct", url: "https://example.com/direct.list"}
  - {group: "🧬 ChatGPT", geosite: openai}
  - {group: "🎯 Direct", geoip: CN}
rules:
  - "DOMAIN-SUFFIX,push.apple.com,🚀 大流量"
  - "MATCH,🚀 大流量"
```

## Profile

Profile 定义一次输出的完整上下文。

| 字段 | 含义 |
|---|---|
| ID | 不可变短 ID；订阅 URL 使用它 |
| Name | 显示名；可修改，不影响 URL |
| SourceIDs | 有序源子集；顺序决定节点、DNS policy 与 `!!GROUPID` |
| RoutingID | 引用的全局 Routing |
| BaseYAML | 该 profile 的主配置覆盖；与内置模板合并 |
| DNSConfig | 该 profile 的结构化 DNS 模型（JSON，领域类型 `DNSProfile`）；空表示旧 profile，由 Base DNS 派生 |
| OutputMode | `inline` 或 `providers` |
| ProviderOptions | interval、health-check 等；仅 provider 模式 |
| Enabled | 停用后订阅与生成不可用 |

Profile 不复制 Source 或 Routing；它只引用全局实体并定义顺序与覆盖。源配置的 prefix/filter/DNS 由全局 Source 决定，不做 profile 级覆盖。

## BaseConfig

BaseConfig 是最终配置中"非机场贡献段"的来源：

- 内置默认模板提供可加载的 modern mihomo 基线。
- Profile 的 `BaseYAML` 覆盖内置模板。
- 高级 DNS 字段、GeoIP 字段（`geodata-mode`、`geodata-loader`、`geo-auto-update`、`geo-update-interval`、`geox-url`）、TUN、sniffer、ntp、tls、experimental、profile、listeners、tunnels、sub-rules、hosts 由 BaseConfig 提供。
- 常规 DNS 列表与策略（`nameserver`、`fallback`、`default-nameserver`、`direct-nameserver`、`nameserver-policy`）在 Profile 拥有 DNS 模型后由模型接管：首次保存模型时从 Base 移除这些字段，之后 Raw/Base 写入这些字段会被 422 `BASE_DNS_MODEL_MANAGED` 拒绝。没有模型的旧 Profile 仍从 Base 的这五个字段派生模型。
- `dns.proxy-server-nameserver` 与 `dns.proxy-server-nameserver-policy` 始终由 `dnsfusion` 按源自动生成，不属于 BaseConfig 或 DNS 模型；Base/模型高级字段中出现时 API 以 422 `BASE_MANAGED_DNS` 拒绝，生成阶段剥离并告警。
- 机场配置只贡献节点、DNS 解析上下文与 hosts；机场的常规 DNS、TUN、sniffer 等不进入最终配置。

合并优先级固定为 `Profile > Base 内置/覆盖 > 机场源`；逐段规则由 [配置融合流水线](fusion-pipeline.md) 定义。

## DNSProfile

DNSProfile 是每个 Profile 独立的 DNS 模型，用于把常规 DNS 服务器、分组与分流策略表达为结构化数据；不存在全局 DNS 库。

```text
DNSProfile
├── version=1
├── sources[]   {id, name, server}          server 为 mihomo 原始字符串
├── groups[]    {id, name, sources[]}       有序 source id；可跨组复用；不嵌套、无权重
└── policy      {nameserver_group, fallback_group, default_nameserver_group,
                 direct_nameserver_group, rules[]}
    rules[]     {kind, value, group}
```

- 所有权：模型拥有 `nameserver`、`fallback`、`default-nameserver`、`direct-nameserver`、`nameserver-policy`；其余 DNS 字段（`enable`、`prefer-h3`、`ipv6`、`ipv6-timeout`、`use-hosts`、`use-system-hosts`、`respect-rules`、`fallback-filter`、`fallback-lazy-query`、`listen`、`listen-routing-mark`、`enhanced-mode`、`fake-ip-range`、`fake-ip-range6`、`fake-ip-filter`、`fake-ip-filter-mode`、`fake-ip-ttl`、`cache-algorithm`、`cache-max-size`、`direct-nameserver-follow-policy` 及未知字段）继续由 Base 存储。
- 角色：`nameserver_group` 必填并映射为 `nameserver`；`fallback_group`、`default_nameserver_group`、`direct_nameserver_group` 可空，为空时编译省略对应字段。`default_nameserver_group` 展开的条目必须是纯 IP 或 `system`。
- 规则：`kind` 仅支持 `domain`（精确域名）、`suffix_plus`（`+.value`）、`suffix_dot`（`.value`）、`geosite`（`geosite:value`）、`rule_set`（`rule-set:value`）；`rule_set` 要求 Base `rule-providers` 存在同名项。规则按声明顺序编译为有序 `nameserver-policy`，重复 key 拒绝。
- GeoIP 不是 mihomo `nameserver-policy` 的合法 key。按 GeoIP/GeoSite 区分 DNS 必须使用高级 `fallback-filter`（`geoip`/`geosite`）与 `fallback` 组；模型仍可用 `geosite` 规则表达 GeoSite 的命名空间分流。
- 校验：`version=1`；source/group 的 id 与 name 非空唯一；group 至少引用一个已存在 source 且组内去重；角色与规则引用已存在 group；rule value 按 kind 校验并去重；source server 校验 mihomo 语法（scheme/host/port/path/params；未知协议留给最终 mihomo 校验）。
- 旧 Profile（`DNSConfig` 为空）：读取时从有效 Base DNS（模板默认叠加 Base 覆盖）派生只读模型——五个列表各成角色组，`nameserver-policy` 每个 key 成规则与组，source 按 server 去重且 ID 稳定。首次保存模型时落库并移除 Base 中五个模型-owned 字段，之后两者不再并存。
- 生成：Base 合并后先编译模型覆盖五个模型-owned 字段，再进入 DNS 作用域规划；`proxy-server-nameserver` 与 `proxy-server-nameserver-policy` 继续只由 `dnsfusion` 生成，模型规则不写入该 policy。

模型校验错误统一为 `DNS_MODEL_INVALID`（`location.field` 指向 `model.*`），Base/高级字段冲突使用 `BASE_*` 系列错误；编译仅由 [`internal/domain`](../../internal/domain/dns_model.go) 的类型校验与 [`internal/dnsfusion`](../../internal/dnsfusion/model.go) 的编译/展开实现。

## CurrentConfig 与 Generation

每个 Profile 至多有一份 CurrentConfig。

| 概念 | 含义 |
|---|---|
| CurrentConfig | 已通过内部校验与 `mihomo -t` 的 mihomo YAML，以及校验结果、诊断与生成元数据 |
| Generation | 当前配置与 provider 内容的不可变标识；provider URL 携带它 |
| ProviderCurrent | 当前 generation 的每个 source 的 provider 内容 |

状态迁移：

```text
Absent ──生成+校验通过──> Current
Current ──新配置校验通过──> Current（原子替换，generation 更新）
Current ──生成/校验失败──> Current（保持不变）
Absent ──生成/校验失败──> Absent（订阅返回 503）
```

系统不保存历史 generation。换 generation 后旧 provider URL 失效；主配置与 provider 内容始终属于同一 generation。

## RulesetSnapshot

RulesetSnapshot 按规则集 URL 标识，保存两份内容：

| 内容 | 用途 |
|---|---|
| Approved | 生成时唯一可用的规则集内容 |
| Pending | 拉取到且与 Approved 不同的内容 |

状态迁移：

```text
无快照 ──首次拉取成功──> Approved（自动确认）
Approved ──拉取到新 hash──> Approved + Pending
Approved + Pending ──批准──> 新 Approved（Pending 清除）
Approved + Pending ──拒绝──> 原 Approved（Pending 清除）
```

生成只读 Approved；Pending 不阻塞源更新，也不进入当前配置。规则集拉取失败时继续使用 Approved；无 Approved 时生成失败。

## ResolverScope

ResolverScope 是"源 → 节点域名 → 解析器"的推导结果。

| 字段 | 含义 |
|---|---|
| SourceID | 所属源 |
| Domains | 需要专用解析的节点域名 |
| Servers | 该源的有效 DNS 服务器集合 |
| Origin | 推导来源：proxy-server-nameserver / 自身监听解引用 / nameserver-policy / nameserver |
| Warnings | 无法推导、hosts 链异常、自引用等 |

ResolverScope 只在生成期存在，写入最终 `proxy-server-nameserver-policy` 与 DNS 矩阵；不作为用户可编辑配置保存。生成的 policy 只由源解析器推导产生；Base 不能提供或覆盖 `proxy-server-nameserver` / policy。DNS 冲突是跨源关系，冲突时整次生成失败。

## 组、规则集与规则

**Group**：

```text
Group
├── name
├── type        select / url-test / fallback / load-balance
├── members     all / match / ref / literal / group_id / insert_group_id / source_group / node_type / port / server
└── options     url / interval / timeout / tolerance / strategy / hash-key
```

**Ruleset**：

```text
Ruleset
├── group      目标组
├── url        远程规则集
├── geosite    GEOSITE 伪规则
├── geoip      GEOIP 伪规则
└── inline     显式规则
```

**Rule**：最终 mihomo 规则字符串；目标由编译阶段校验。

## 导入相关实体

| 实体 | 含义 |
|---|---|
| ImportLayer | 一次导入中的一层：文件、URL、zip member 或原生 routing |
| ImportTree | 层、片段、展开条目的层级关系；含来源位置与 hash |
| ImportReport | 计数、重复组/ruleset、unsupported keys、目标缺失、诊断 |

INI 只作为导入来源存在；不会成为运行时实体。

## 诊断

Diagnostic 是跨越导入、生成、校验的统一错误/警告模型。

```text
Diagnostic
├── severity   error / warning
├── code       稳定错误码
├── scope      source / routing / profile / ruleset / dns / render
├── location   file / URL / line / section / node / rule index
├── message    可读说明
└── hint       修复建议
```

错误阻断发布；警告进入当前配置的元数据并在 UI/预览中展示。

## 全局与安全实体

| 实体 | 含义 |
|---|---|
| Admin | 单管理员；密码哈希存储 |
| Session | 管理员会话；CSRF 凭据绑定 |
| SubscriptionToken | 实例级单 token；轮换使所有订阅/provider URL 失效 |
| FetchCache | 源与规则集的抓取内容、ETag/Last-Modified 与抓取时间 |

## 类型锚点

实现以以下核心类型为契约锚点；字段细节由各子系统文档约束。

| 类型 | 所属子系统 |
|---|---|
| `Source`, `Node` | `internal/domain`, `internal/source`, `internal/nodes` |
| `Routing`, `Group`, `Member`, `Ruleset`, `Rule` | `internal/domain`, `internal/routing` |
| `Profile`, `CurrentConfig`, `Generation` | `internal/domain`, `internal/store` |
| `RulesetSnapshot` | `internal/domain`, `internal/store` |
| `DNSProfile`, `DNSSource`, `DNSGroup`, `DNSPolicy`, `DNSRule` | `internal/domain` |
| `ResolverScope`, `Diagnostic` | `internal/domain`, `internal/dnsfusion`, `internal/validate` |
| `ImportTree`, `ImportReport` | `internal/domain`, `internal/legacyini` |
