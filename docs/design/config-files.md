# 配置文件规范

## 文件类型

| 文件 | 用途 | 解析严格度 |
|---|---|---|
| 启动配置 | 监听地址、数据目录、静态目录 | 严格；未知字段报错 |
| 设置 | UI/API 可修改的运行参数 | 严格；字段受 schema 约束 |
| 源定义 | 源 URL/内容、请求头、前缀、过滤 | 严格；未知字段报错 |
| Routing | SubFusion 原生中间模型 | 严格；未知字段报错 |
| Profile | 源子集、routing、base、输出模式 | 严格；未知字段报错 |
| Bundle | CLI `build` 的完整输入 | 严格；未知字段报错 |
| Base 配置 | mihomo 主配置（完整/部分） | mihomo 语义；未知字段透传 |
| 源内容 | 机场完整 mihomo YAML 或链接列表 | mihomo/链接语义；未知字段保留或记录 |

所有 YAML 使用单文档；重复 key 报错；`version` 为整数且必须受支持。

## 启动配置

默认路径 `/etc/subfusion/subfusion.yaml`，可通过 `--config` 覆盖。

```yaml
version: 1
listen: 127.0.0.1:8080
data_dir: /data
web_dir: ./web
```

| 字段 | 类型 | 默认 | 说明 |
|---|---|---|---|
| `version` | int | 1 | 配置版本 |
| `listen` | string | `127.0.0.1:8080` | HTTP 监听地址 |
| `data_dir` | string | `/data` | SQLite、临时导入、校验临时目录的根 |
| `web_dir` | string | `./web` | 静态 SPA 目录；缺失时管理面不可用 |

优先级：CLI 参数 > 环境变量 > 配置文件 > 默认值。

| 环境变量 | 对应 |
|---|---|
| `SUBFUSION_CONFIG` | 配置文件路径 |
| `SUBFUSION_LISTEN` | `listen` |
| `SUBFUSION_DATA_DIR` | `data_dir` |
| `SUBFUSION_WEB_DIR` | `web_dir` |
| `SUBFUSION_ADMIN_PASSWORD` | 首次启动的管理员初始密码 |

管理员初始密码只用于首次创建管理员；之后由 UI/CLI 修改。密码不写入启动配置文件。

## 设置

设置保存在 SQLite `settings`，由管理 API 修改。启动配置不重复这些字段。

| 键 | 类型 | 默认 | 约束 |
|---|---|---|---|
| `public_base_url` | string | 空 | provider 模式必填；订阅/provider URL 的前缀 |
| `default_user_agent` | string | `clash-verge/v2.6.0` | 抓取默认 UA |
| `default_headers` | object | `{}` | 抓取默认请求头；值必须为字符串 |
| `fetch_timeout_ms` | int | `20000` | > 0 |
| `fetch_max_body_bytes` | int | `10485760` | > 0 |
| `fetch_concurrency` | int | `4` | 1..16 |
| `allow_private_sources` | bool | `false` | 是否允许私网/回环源与导入 URL |
| `github_mirror_prefix` | string | 空 | GitHub 文件镜像前缀；绝对 http(s) URL，不允许 query/fragment，保存时自动补全结尾 `/` |
| `github_mirror_targets` | string[] | 内置 6 个 GitHub 文件 host | 镜像替换范围：host 列表；缺省字段按内置默认，显式空数组表示全部不替换 |
| `mihomo_binary` | string | `/app/mihomo` | 校验二进制路径；与发布镜像中的路径一致 |
| `mihomo_timeout_ms` | int | `10000` | > 0 |
| `geodata_dir` | string | `/app/geodata` | `mihomo -d` 使用；部署提供 |
| `session_ttl_seconds` | int | `86400` | 管理员会话有效期 |
| `subscription_token` | string | 启动时生成 | 实例级单 token；通过轮换接口更新 |

设置 API 更改后立即生效；进行中的生成使用各自开始时的只读快照。

`github_mirror_prefix` 与 `github_mirror_targets` 共同决定镜像替换，且只改变文件下载的传输目标，不改变文件身份。host 精确匹配原始 URL 的 host（小写、无 scheme/路径/端口/query/fragment/通配符），不做后缀匹配，因此 `github.com.evil.test` 不会被当作 `github.com`。内置默认范围是 `raw.githubusercontent.com`、`gist.githubusercontent.com`、`objects.githubusercontent.com`、`codeload.github.com`、`media.githubusercontent.com`、`github.com`；`github.com` 只匹配 `/owner/repo/(raw|blob)/ref/file` 文件路径，仓库、tree、release 页面永不匹配；`api.github.com` 不在内置范围，默认不匹配，只有在显式加入范围后才会按自定义 host 匹配全部路径。其他 host（内置或自定义）匹配该 host 的全部路径。命中时实际请求为「前缀 + 原始 URL」；非 GitHub 文件地址（机场订阅、非 GitHub 规则集、任意 URL）完全不变。

两个设置的关闭语义不同：`github_mirror_prefix` 为空时整个镜像功能关闭（无论范围如何）；前缀非空而 `github_mirror_targets` 显式为空数组时，所有地址都不替换。字段缺失（旧版本写入的数据）按内置默认处理，显式空数组保持为空。prefix 只作为传输层，抓取缓存的键、条件请求校验器与诊断目标仍是原始 URL；镜像请求失败返回真实错误，不静默回退直连。该设置不影响 provider URL 与 `public_base_url`。

## 源定义

源有两种互斥的位置：订阅链接（`url`）或固定内容（`content`）。固定内容源不需要网络、没有刷新与缓存语义，测试/预览/订阅直接解析保存的正文。

订阅链接源：

```yaml
version: 1
id: vpn1
name: VPN1
url: https://example.com/sub
format: auto
headers:
  User-Agent: clash-verge/v2.6.0
prefix: "[VPN1] "
include: ""
exclude: ""
pseudo_filter: []
disable_pseudo_filter: false
hosts: merge
enabled: true
timeout_ms: 6000
```

固定内容源（无 `url`，正文内联保存）：

```yaml
version: 1
id: fixed
name: 固定内容
content: |
  proxies: []
format: yaml
prefix: "[固定内容] "
hosts: merge
enabled: true
timeout_ms: 6000
```

| 字段 | 类型 | 约束 |
|---|---|---|
| `version` | int | 必须为 1 |
| `id` | string | `[a-z0-9][a-z0-9-]{0,31}`；不可变 |
| `name` | string | 非空；显示名 |
| `url` | string | 与 `content` 二选一且互斥；http/https |
| `content` | string | 与 `url` 二选一且互斥；内联正文，上限 `fetch_max_body_bytes` |
| `format` | enum | `auto` / `yaml` / `links`；默认 `auto` |
| `headers` | object | 每源请求头；覆盖默认头；仅 URL 源使用 |
| `prefix` | string | 默认 `[{name}] ` |
| `include` / `exclude` | string | RE2 正则；空表示不限制 |
| `pseudo_filter` | []string | 追加伪节点正则；RE2 |
| `disable_pseudo_filter` | bool | 关闭内置伪节点规则 |
| `hosts` | enum | `merge` / `ignore` |
| `enabled` | bool | 默认 true |
| `timeout_ms` | int | > 0；默认取设置；仅 URL 源使用 |

源内容本身是机场 mihomo YAML 或链接列表，不按源定义 schema 解析；只取其 `proxies`、`dns`、`hosts`。

## Routing YAML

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
rulesets:
  - {group: "🎯 Direct", url: "https://example.com/direct.list", format: auto}
  - {group: "🧬 ChatGPT", geosite: openai}
  - {group: "🎯 Direct", geoip: CN}
rules:
  - "DOMAIN-SUFFIX,push.apple.com,🚀 大流量"
  - "MATCH,🚀 大流量"
```

### 顶层

| 字段 | 类型 | 约束 |
|---|---|---|
| `version` | int | 1 |
| `node_ops` | object | 可选；缺省为空 |
| `compile_options` | object | 可选；默认两开关为 true |
| `groups` | []Group | 可选；组名唯一 |
| `rulesets` | []Ruleset | 可选 |
| `rules` | []string | 可选；显式 mihomo 规则 |

未知字段报错。

### node_ops

| 字段 | 类型 | 语义 |
|---|---|---|
| `include` | []string | RE2 正则；空表示不过滤 |
| `exclude` | []string | RE2 正则 |
| `rename` | []{match, replace} | 顺序应用；RE2 搜索替换 |
| `emoji.add` | bool | 是否添加 emoji |
| `emoji.remove_old` | bool | 是否移除旧 emoji |
| `emoji.rules` | []{match, emoji} | 顺序应用；首个命中生效 |

节点操作全局作用于 profile 选中的全部源；机场前缀最后追加。

### compile_options

| 字段 | 默认 | 语义 |
|---|---|---|
| `enable_rules` | true | false 时不输出 rulesets/rules，MATCH 不再必需 |
| `overwrite_base_rules` | true | true 时忽略 base 的 rules；false 时 base rules 插入在 routing 非 MATCH 规则之后、MATCH 之前 |

### Group

| 字段 | 类型 | 约束 |
|---|---|---|
| `name` | string | 非空；唯一 |
| `type` | enum | `select` / `url-test` / `fallback` / `load-balance` |
| `members` | []Member | 非空；顺序保留 |
| `url` | string | url-test/fallback/load-balance 必填 |
| `interval` | int | 秒；默认 300；> 0 |
| `timeout` | int | 秒；可选 |
| `tolerance` | int | 毫秒；url-test 可选 |
| `strategy` | enum | `consistent-hashing` / `round-robin` / `sticky-sessions`；仅 load-balance |
| `hash_key` | string | 仅 consistent-hashing / sticky-sessions |

`select` 不接受 url/interval/timeout/tolerance/strategy/hash_key。

### Member

每个成员是恰好一个键的对象：

| 键 | 值 | 语义 |
|---|---|---|
| `all` | bool | 节点池全部 |
| `match` | string | 对最终节点名做 RE2 搜索匹配 |
| `ref` | string | 组或 `DIRECT`/`REJECT`/`PASS` |
| `literal` | string | 内置代理 |
| `group_id` | string | 组号/区间；按 profile 源顺序，base 为 `-1` |
| `insert_group_id` | string | `!!INSERT` 的组号/区间；编译器按负向语义处理 |
| `source_group` | string | 源名称 |
| `node_type` | string | 节点类型 |
| `port` | string | 端口或区间 |
| `server` | string | 节点 server 匹配 |

### Ruleset

| 字段 | 类型 | 约束 |
|---|---|---|
| `group` | string | 必须存在 |
| `url` | string | 与 geosite/geoip/inline 四选一 |
| `geosite` | string | GEOSITE code |
| `geoip` | string | GEOIP code |
| `inline` | []string | 内联规则 |
| `format` | enum | `auto` / `classical` / `domain` / `ipcidr`；仅 url |
| `interval` | int | 秒；仅元数据，不参与调度 |

规则集内容最终全部内联到 `rules`；不生成 rule-providers。

### 规则

- 字符串数组；类型与目标由 mihomo 语法决定。
- `enable_rules=true` 时，最终输出必须有且仅有一个 `MATCH`，且位于最后。
- 目标组必须存在；不支持的类型在生成期失败。

## Profile

```yaml
version: 1
id: router
name: 路由器
source_ids: [vpn1, vpn2]
routing_id: acl4ssr
base: |
  mixed-port: 7890
  dns:
    enable: true
    fallback-filter:
      geosite: [gfw]
dns:
  version: 1
  sources:
    - {id: ali, name: AliDNS, server: "https://dns.alidns.com/dns-query"}
    - {id: ip, name: IP, server: "223.5.5.5"}
  groups:
    - {id: default, name: Default, sources: [ali]}
    - {id: pure, name: Pure IP, sources: [ip]}
  policy:
    nameserver_group: default
    default_nameserver_group: pure
    rules:
      - {kind: suffix_plus, value: example.test, group: default}
output:
  mode: inline
  provider:
    interval: 3600
    health_check: false
enabled: true
```

| 字段 | 类型 | 约束 |
|---|---|---|
| `version` | int | 1 |
| `id` | string | 不可变；创建时可省略由服务生成 |
| `name` | string | 非空 |
| `source_ids` | []string | 非空；唯一；按顺序决定节点/DNS/组号 |
| `routing_id` | string | 必须存在 |
| `base` | string | 可选；mihomo YAML 片段；不得包含 `dns.proxy-server-nameserver` / `dns.proxy-server-nameserver-policy`（422 `BASE_MANAGED_DNS`）；提供 `dns` 时不得包含 `nameserver` / `fallback` / `default-nameserver` / `direct-nameserver` / `nameserver-policy` |
| `dns` | object | 可选；结构化 DNS 模型（`DNSProfile`，见 [领域模型](../architecture/domain-model.md#dnsprofile)）；无 `dns` 时为旧 Profile，由 Base 派生；首次保存模型会从 Base 移除五个模型-owned 字段 |
| `output.mode` | enum | `inline` / `providers` |
| `output.provider.interval` | int | 秒；默认 3600；仅 provider |
| `output.provider.health_check` | bool | 默认 false；仅 provider |
| `enabled` | bool | 默认 true；停用后 preview/refresh 与订阅/provider 拒绝生成，读取与编辑不受影响 |

`output.mode=providers` 需要设置 `public_base_url` 非空。

DNS 所有权：Profile 的 DNS 模型接管 `nameserver`、`fallback`、`default-nameserver`、`direct-nameserver`、`nameserver-policy`；其余 DNS 字段（`enable`、`fallback-filter`、`fake-ip-*`、`cache-*` 等高级字段）仍在 `base` 中。`proxy-server-nameserver` / `proxy-server-nameserver-policy` 始终由 dnsfusion 按源生成，Base 与模型均不可配置。旧 Profile（无模型）保持旧 Base 行为；模型存在时 Raw/Base 写入模型-owned 字段返回 422 `BASE_DNS_MODEL_MANAGED`。

Profile Base 另可通过 `GET/PATCH /api/profiles/:id/base` 以结构化 DNS/GeoIP 视图读写；PATCH 只修改提供的字段，保留其他 Base 段与未知字段，具体契约见 [HTTP API](http-api.md#profile)。`GET/PUT /api/profiles/:id/dns` 读写 DNS 模型与高级 DNS 字段。

## Bundle

CLI `build` 的输入；包含源、routing 与 profile。

```yaml
version: 1
kind: bundle
sources:
  - version: 1
    id: vpn1
    name: VPN1
    url: https://example.com/sub
routings:
  - id: acl4ssr
    model: |
      version: 1
      groups: []
      rules: []
profile:
  version: 1
  id: build
  name: build
  source_ids: [vpn1]
  routing_id: acl4ssr
  output:
    mode: inline
```

- `sources`/`routings` 为完整定义；`profile` 引用其 ID。
- `routings[].model` 是 Routing YAML 字符串；也可提供 `file` 路径（CLI 解析时读取）。
- `profile.dns` 可携带完整 DNS 模型（字段同 `DNSProfile`）；`cli build` 将其交给与 HTTP 生成相同的 DNS 模型编译流程，不忽略模型。`profile.dns` 存在时 `profile.base` 不得含模型-owned DNS 字段；`rule_set` 规则要求 `base.rule-providers` 存在同名项，否则生成失败 `DNS_MODEL_INVALID`。
- Bundle 严格解析；不包含管理员凭据。

## Base 配置

Base 是标准 mihomo YAML，可为完整配置或部分片段。字段语义、默认值与 mihomo 解析行为见 [mihomo 配置文件解析](mihomo-config.md)。

- 内置默认模板提供可加载的 general/DNS/TUN/sniffer/profile 基线。
- Profile 的 `base` 与模板合并：mapping 递归合并，标量/数组由 profile 覆盖；`dns`、`tun`、`sniffer`、`hosts` 等 map 按 key 合并。
- 生成阶段再注入 `proxies`、`proxy-groups`、`rules`、`proxy-providers` 以及按源推导的 `dns.proxy-server-nameserver` 与 `dns.proxy-server-nameserver-policy`。
- Profile 有 DNS 模型时，Base 合并后先编译模型覆盖 `nameserver`、`fallback`、`default-nameserver`、`direct-nameserver`、`nameserver-policy`（空角色省略），其余高级 DNS 字段与 Base 段保留；Base 中残留的模型-owned 字段被忽略并产生 `CFG_MODEL_DNS_IGNORED` warning。模型保存时这些字段会从 Base 移除。
- `dns.proxy-server-nameserver` 与 `dns.proxy-server-nameserver-policy` 属于生成段，不是 Base 字段：Profile 创建/更新与 Raw 保存包含它们时返回 422 `BASE_MANAGED_DNS`；生成阶段遇到残留值会剥离并产生 `CFG_MANAGED_DNS_IGNORED` warning，自动生成结果优先。
- 结构化 Base 更新（DNS/GeoIP）使用 YAML 节点编辑保留其他段、注释与字段顺序，未知 DNS 字段和未知顶层段不丢失；`dns` 或 GeoIP 段中未编辑的未知字段同样保留；别名/合并键 Base 回退为解码后按 key 排序重编码。`PATCH /base` 支持编辑 `fallback-filter.geosite`（geosite code 列表）；Profile 已有 DNS 模型时模型-owned 字段的编辑被拒绝（422 `BASE_DNS_MODEL_MANAGED`）。
- GeoIP 字段 `geodata-mode`、`geodata-loader`、`geo-auto-update`、`geo-update-interval`、`geox-url`（`geoip`/`geosite`/`mmdb`/`asn`）由 Base 透传；删除 Base 覆盖后使用 mihomo 内核默认值。
- 机场源的 general/DNS/TUN/sniffer 等不进入 Base；机场只贡献节点、DNS 解析上下文与 hosts。
- Base 中的未知/Alpha 字段透传；YAML 重复 key 报错。

## 通用规则

- 标识符：`[a-z0-9][a-z0-9-]{0,31}`；profile/source/routing ID 不可变。
- 时间：文件/API 使用毫秒整数或 Go duration 字符串；DB 统一存毫秒/秒整数。
- 正则：Go RE2；不支持 PCRE 独有构造。
- 字符串列表中的空字符串视为无操作。
- 密钥/token/订阅 URL 凭证不写入示例、文档或日志。
- 严格 schema 文件拒绝未知字段；Base/源内容中的 mihomo 字段不做严格限制。
