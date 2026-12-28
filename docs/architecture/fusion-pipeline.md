# 配置融合流水线

## 流水线与保证

```text
Profile (有序源子集 + routing + base)
  │
  ├─ 1. 拉取/解析 Source 内容
  ├─ 2. 节点管线（过滤 → rename/emoji → 前缀 → 去重 → 引用重写）
  ├─ 3. Base 合并（profile > base > 机场源）；有 DNS 模型时编译模型覆盖五个模型-owned DNS 字段
  ├─ 4. DNS 作用域（节点域名 → 源解析器 → proxy-server policy）
  ├─ 5. 路由编译（组展开 → 规则集内联 → 规则合并）
  ├─ 6. 内部校验 + mihomo -t
  └─ 7. 原子替换当前配置 / 生成 provider 内容
```

流水线保证：

- 只有通过内部校验与 `mihomo -t` 的配置才替换当前配置。
- 每个源节点域名的解析器可追溯到该源的有效 DNS 上下文；冲突导致生成失败。
- Profile 的 DNS 模型在 Base 合并后编译，模型-owned 字段优先级高于 Base/模板；`proxy-server-*` 仍由源规划生成。
- 顶层策略组与规则只来自 routing；机场组/规则不混入。
- 节点原始字段保留；仅执行命名、过滤、去重与引用重写。
- 输出顺序稳定：源顺序、节点顺序、域名顺序、组顺序、规则顺序由输入与路由决定，不依赖 map 遍历顺序。

## 源获取

### 输入形态

Source 支持两类内容：

1. **完整 mihomo YAML**：顶层 mapping；必须有 `proxies` 序列；可选 `dns`、`hosts`。其余顶层段记录为 ignored。
2. **链接订阅**：base64 或纯文本分享链接列表；逐条解析为原始 node mapping。

内容类型由解析器按结构识别，不依赖 URL 扩展名。多文档 YAML、重复 mapping key、非 mapping 顶层均拒绝。

### HTTP 行为

抓取直连，不使用代理。默认 HTTP 头对齐 Clash Verge Rev 稳定版：

```http
User-Agent: clash-verge/v2.6.0
Accept: */*
Accept-Encoding: gzip
```

- URL 带 userinfo 时加入 `Authorization: Basic ...`。
- 每源 headers/cookies 覆盖全局默认；覆盖按 header 名大小写不敏感。
- 只保证 header 集合与值，不承诺字节级顺序；不承诺 TLS/JA3/H2 指纹。
- 重定向上限 10；默认超时 20s；可选忽略证书错误。
- 配置 `github_mirror_prefix` 且 URL host 命中 `github_mirror_targets` 时，GitHub 文件地址的实际请求为「前缀 + 原始 URL」。范围默认内置 `raw.githubusercontent.com`、`gist.githubusercontent.com`、`objects.githubusercontent.com`、`codeload.github.com`、`media.githubusercontent.com`、`github.com`；`github.com` 只匹配 raw/blob 文件路径，其他 host（含自定义 host）匹配全部路径，host 精确匹配不做后缀匹配；显式空数组表示全部不替换，前缀为空时整个功能关闭。其他 URL 与 `api.github.com`（默认范围外）不变。镜像只是传输层：缓存键、条件请求与诊断目标仍是原始 URL，镜像失败按真实错误处理且不回退直连。
- 源内容与 ETag/Last-Modified 进入抓取缓存；订阅请求触发条件拉取。

源拉取失败时：有该源缓存则使用缓存并标记 stale；无缓存则无法生成新的完整配置，继续服务当前配置；没有当前配置时返回 503。

### 链接协议

| 协议 | 解析范围 |
|---|---|
| VLESS | REALITY、ECH、XHTTP、TCP/WS/gRPC/H2、TLS/flow/encryption 等常用字段 |
| AnyTLS | password、sni、alpn、fingerprint、udp 等常用字段 |
| VMess | 常用 JSON/URI 字段，含 ws/grpc/h2/tls 基础传输 |
| Trojan | 常用 URI 字段，含 ws/grpc/tls |
| Hysteria2 | auth、sni、obfs、alpn、端口/带宽等常用字段 |
| TUIC | uuid/password/token、congestion、alpn、udp-relay-mode 等常用字段 |
| SS | SIP002 基础；常用 cipher/plugin |
| SSR | subconverter 现有基础能力；常用 cipher/obfs/protocol |
| Tailscale / ZeroTier | 仅 YAML 节点；无通用分享链接 |

SS/SSR 不新增字段或传输能力；YAML 节点原样透传。链接解析结果是原始 node mapping，随后进入统一节点管线。

### 源内容边界

Source 只贡献：

- `proxies`：节点来源。
- `dns`：推导节点域名解析器；机场常规 DNS 不进入最终配置。
- `hosts`：节点域名别名；按 base 优先规则合并。

其余顶层段不参与最终配置，作为 ignored 在测试/预览中展示。该边界保证机场配置不会覆盖用户的 TUN、sniffer、常规 DNS、listeners 等运行参数。

## 节点管线

处理顺序固定：

1. **伪节点过滤**：按默认/自定义正则剔除流量、到期、重置、套餐、官网等信息节点。
2. **每源 include/exclude**：对原始节点名应用 Source 级正则。
3. **routing 全局 include/exclude**：来自 INI 导入或原生 routing 的节点操作。
4. **remove_old_emoji**：按 routing 配置移除旧 emoji 前缀。
5. **rename**：按规则顺序对原始名做正则替换。
6. **emoji**：按规则顺序添加 emoji。
7. **机场前缀**：最后追加 Source 前缀，保证全局唯一。
8. **重名与去重**：重名追加 ` #2`；规范化指纹（排除 name）相同的节点保留首个。
9. **引用重写**：基于最终名称表改写 `dialer-proxy`、DNS `#组名` 等引用。
10. **进入节点池**：按 profile 源顺序与源内顺序排列；base 静态节点独立排列。

不变量：

- 原始字段保留；除 name、引用字段外不做字段级改写。
- 最终名称在节点池内唯一。
- 节点域名进入其来源的 ResolverScope；IP 节点不生成 policy。
- 引用目标不存在时生成失败并列出引用清单，不做静默丢弃。
- 组匹配看到的是最终名称；`!!GROUPID` 按 profile 源选择顺序编号，base 静态节点为 `-1`。

## DNS 模型编译

Profile 存储了 DNS 模型（`DNSProfile`）时，该阶段在 Base 合并之后、DNS 作用域推导之前执行。模型与 Base 的所有权边界、校验与旧 Profile 迁移见 [领域模型](../architecture/domain-model.md#dnsprofile)。

- 模型拥有 `nameserver`、`fallback`、`default-nameserver`、`direct-nameserver`、`nameserver-policy`：编译先移除合并结果中这五个键（模板默认值与 Base 值均移除），再写入模型展开结果；空的可选角色与空规则不写入对应键。
- 组按 `sources` 声明顺序展开；角色组分别映射到四个角色字段；规则按声明顺序编译为 `nameserver-policy`，key 为 `domain` 原值、`+.value`、`.value`、`geosite:value`、`rule-set:value`。
- `default-nameserver` 角色展开后逐项校验纯 IP/`system`；`rule-set` 规则逐项校验 Base `rule-providers` 存在同名项；模型结构、引用、source 语法与重复 key 在编译前校验。
- 模型编译错误以 `DNS_MODEL_INVALID` 诊断返回（`location.field` 为 `model.*`），阻断生成；Base 中残留的模型-owned 字段在模型生效时被忽略并产生 `CFG_MODEL_DNS_IGNORED` warning。
- `direct-nameserver` 与 `nameserver-policy` 在 DNS 作用域规划读取 Base DNS 前已写入合并结果，因此 `enable`、`default-nameserver`、`respect-rules` 等前置条件基于模型编译后的有效值判断。
- 模型不写 `proxy-server-nameserver` / `proxy-server-nameserver-policy`；这两个字段继续由 `dnsfusion` 生成，即使同一域名同时出现在模型 `nameserver-policy` 中，两者也互不覆盖。
- 没有模型的旧 Profile 不进入该阶段，行为与旧 Base DNS 完全一致；模型规则 key 中的 GeoIP 由校验拒绝，GeoIP/GeoSite 过滤通过 Base 高级 `fallback-filter` + `fallback` 组表达。

## DNS 作用域

mihomo DNS 字段、服务器语法与 policy 的完整语义见 [mihomo 配置文件解析](../design/mihomo-config.md)。

### 约束与因果

mihomo 的节点解析器是全局单例：所有节点的域名解析共享一个 `ProxyServerHostResolver`。`proxy-server-nameserver` 是全局列表；只有 `proxy-server-nameserver-policy` 能按域名分流。

因此，多个源各自的节点域名解析器不能通过简单拼接保留。系统必须把"源节点域名 → 源有效解析器"写成 policy 条目，并保证 `proxy-server-nameserver` 非空。该 policy 的前置条件是：

- `dns.enable: true`。
- `proxy-server-nameserver` 非空。
- `default-nameserver` 非空且为纯 IP。
- `respect-rules: true` 时 `proxy-server-nameserver` 非空。

### 有效解析器推导

对每个源、每个节点域名：

1. 若源 `proxy-server-nameserver-policy` 命中该域名，使用其值；策略值中的自身监听条目同样解引用。
2. 否则若源 `proxy-server-nameserver` 非空：
   - 条目指向源自身 DNS 监听（主机为回环/通配，端口等于 `dns.listen` 端口）时，解引用到该源 `nameserver-policy` 的命中值；无命中则使用源 `nameserver`。自身监听地址不复制到输出。
   - 其他条目原样保留。
3. 否则若源 `nameserver-policy` 命中该域名，使用其值。
4. 否则使用源 `nameserver`。
5. 源 DNS 未启用或全部为空时，该源无专用解析器；节点域名不生成 policy 条目，解析回落到全局 `proxy-server-nameserver`（由其他源生成时）或常规解析器（没有源生成 `proxy-server-nameserver` 时），并记录 `DNS_NO_RESOLVER` 告警。

`proxy-server-nameserver-policy` 与 `nameserver-policy` 的 `geosite:` / `rule-set:` 键无法在导入期求值；这类键不参与按域名匹配。

源配置了 `nameserver-policy` 但节点域名未命中任何可求值键时，回落到源 `nameserver`，这属于文档规定的推导结果，不是 DNS 作用域失效：每个节点域名仍生成精确的 `proxy-server-nameserver-policy` 条目并指向源 `nameserver`。该未命中按源与推导步骤（自身监听解引用、`nameserver-policy` 直接回退）聚合为一条 `DNS_POLICY_MISS` warning，携带未命中域名数、至多 5 个样例域名、源 nameserver 目标（凭据与 URL 路径脱敏、超长截断），并明确说明"仍生成精确 policy 条目、使用源 nameserver、不是作用域失效"；hint 指向在源 `nameserver-policy` 增加精确或后缀键。源完全没有 `nameserver-policy` 时，回落到 `nameserver` 是正常推导，不产生该 warning。聚合只影响诊断：`DNS_POLICY_CONFLICT` 等错误语义与 DNS 矩阵每行的 Fallback 标记不变。

自身监听解引用消除了两类问题：输出不再依赖源配置的 fake-ip 过滤是否覆盖节点域名；节点解析也不会回流到融合后属于其他源的 DNS 管线。

### hosts 别名链

从节点域名出发，按源 `hosts` 的 domain → domain 关系做 BFS，直到 IP 或链结束。可达的域名全部加入该源的 policy 候选，避免 hosts 重写后落到其他源的解析器。

hosts 合并规则：base hosts 优先；源 hosts 逐条合并；同键不同值导致生成失败；Source 可配置 `hosts_policy: ignore` 不贡献 hosts。

### DNS 服务器标签

DNS 服务器条目的 fragment 可能包含 `#组名`、`#RULES`、`#h3=true`、网卡名等标签。标签指向源内组时，按引用重写规则映射到用户组；目标组不存在则生成失败。`#RULES`、`#h3=true`、网卡名等非组标签原样保留。policy 值中的服务器同样执行该处理。

### policy 生成

- 默认使用精确域名作为 policy key。
- 同一域名/后缀被不同源映射到不同解析器时，生成失败并输出冲突清单（源、域名、解析器）。
- 同一域名映射到相同解析器时去重合并。
- 生成 policy 只来自源推导结果，不存在 Base 优先条目：`dns.proxy-server-nameserver` 与 `dns.proxy-server-nameserver-policy` 属于生成段，Base 中不允许配置；生成前合并阶段会剥离历史 Base 中残留的这两个字段，并记录每个被忽略字段的 `CFG_MANAGED_DNS_IGNORED` warning。
- 新节点域名在每次生成时自动生成精确 policy，不需要人工确认。
- 没有源派生解析器时（例如唯一源未启用 DNS，或节点均为 IP），不生成 `proxy-server-nameserver` 与 policy；mihomo 通过常规 DNS 解析节点域名，Base 的常规 DNS 与前缀条件照常生效。

### 输出 DNS

- `proxy-server-nameserver`：所有 policy 引用解析器的有序并集；去重；存在源派生解析器时非空。
- `proxy-server-nameserver-policy`：源推导生成的精确域名 policy；保持域名与源顺序稳定。
- 常规 `nameserver`、`fallback`、`default-nameserver`、`direct-nameserver`、`nameserver-policy` 来自 Base；Profile 有 DNS 模型时由模型编译结果覆盖，无模型时保持 Base 值。机场常规 DNS 不输出。
- `fake-ip-*`、`cache-*`、`respect-rules`、`fallback-filter`、`prefer-h3` 等高级 DNS 字段始终来自 Base。
- 若 base 未启用 DNS 但存在源解析器，生成强制启用 DNS 并补齐必需项；若仍无法满足前置条件则失败。
- DNS 矩阵作为诊断输出：源、域名、解析器、origin、冲突与告警。

## 路由编译

### 组展开

- `all`：节点池全部（按稳定顺序）。
- `match`：对最终节点名做 RE2 搜索匹配。
- `ref`：其他组或 `DIRECT`/`REJECT`/`PASS`；目标不存在则失败。
- `literal`：内置代理。
- `group_id` / `insert_group_id` / `source_group` / `node_type` / `port` / `server`：按对应维度匹配；`!!GROUPID` / `!!INSERT` 的组号按 profile 源顺序。

展开后保序去重。空组回退 `DIRECT` 并记录告警。组类型、URL/interval/timeout/tolerance/strategy 等参数按 routing 模型校验。

### 内联与 provider 两种输出

- **inline**：节点写入 `proxies`；组使用显式 `proxies` 列表。
- **providers**：每个源生成一份 provider 内容；主配置写 `proxy-providers`；组使用 `include-all-providers: true` + `filter`（match）+ `proxies`（refs/literal）。

provider 模式要求配置 `public_base_url`；provider URL 携带当前 generation 与全局 token。

### 规则集与规则

- 按 routing 中 rulesets 顺序拉取；规则集内容按 URL 标识，使用已确认快照。
- 规则集 URL 与源 URL 共用抓取边界：同样的 SSRF 与 GitHub 镜像规则，缓存键仍是原始规则集 URL。
- 解析 `.list` 与 `payload:` YAML；支持 `TYPE,value[,no-resolve]`；忽略注释/空行；容忍 CRLF 与无尾换行。
- `[]GEOSITE` → `GEOSITE,code,group`；`[]GEOIP` → `GEOIP,code,group`；`[]FINAL` → `MATCH,group`。
- 显式 rules 追加；base rules 在 routing 非 MATCH 规则之后、MATCH 之前插入。
- 全量按规则文本去重保序；目标组必须存在；MATCH 唯一且在最后。
- 规则集 `interval` 只作为元数据展示；刷新由订阅请求驱动，不进入调度器。
- 不生成 rule-providers。

## 合并优先级

| 段 | 来源 | 规则 |
|---|---|---|
| general / ports / mode / 高级 DNS / GeoIP 字段（`geodata-mode`、`geodata-loader`、`geo-auto-update`、`geo-update-interval`、`geox-url`）/ TUN / sniffer / ntp / tls / experimental / profile / listeners / tunnels / sub-rules | 内置 base ← profile base | profile 覆盖；机场忽略 |
| `dns.nameserver` / `dns.fallback` / `dns.default-nameserver` / `dns.direct-nameserver` / `dns.nameserver-policy` | 有模型：Profile DNS 模型；无模型：内置 base ← profile base | 模型在 Base 合并后覆盖这五个键；API 在模型存在时拒绝 Base/Raw 写入模型-owned 字段（422 `BASE_DNS_MODEL_MANAGED`），Base 残留值被忽略并告警；旧 Profile 保持 Base 行为 |
| `dns.proxy-server-nameserver` / `dns.proxy-server-nameserver-policy` | 源推导（`dnsfusion`） | 只由生成阶段写入；Base/模型均不可配置（422 `BASE_MANAGED_DNS`），残留值在生成时剥离并告警，生成结果优先 |
| hosts | base ← 源 hosts | base 优先；冲突失败；可按源忽略 |
| proxies | base 静态节点 + 源节点 | 源节点前缀/过滤/去重；重名失败 |
| proxy-providers | base + 当前 generation 生成 | provider 模式 |
| proxy-groups | base 额外组 + routing 编译组 | routing 优先；同名失败 |
| rules | base rules + routing 编译 | routing 优先；base 在 MATCH 前兜底 |
| rule-providers | base | 保留；不为路由规则生成 |
| 未知/Alpha 字段 | base/profile | 原样透传 |

机场源只贡献 proxies、dns（解析器推导）、hosts；其余顶层段 ignored。该优先级保证用户的运行参数与路由不被机场配置覆盖。

## 校验

1. **内部语义校验**：YAML 结构、重复键、节点必要字段、名称唯一、组引用/环、规则目标、rule-set 引用、listener/tunnel 引用、DNS 前置条件、域名合法性、MATCH 位置、provider path/url。
2. **mihomo -t**：使用 v1.19.34 校验二进制；`-t -d <geodata> -f <temp>`；解析 stderr；超时 10s。
3. **provider 内容校验**：把 provider 节点合成为临时内联配置，再跑一次 `mihomo -t`。
4. 失败不替换当前配置；有当前配置继续服务；无当前配置返回 503 与诊断。

mihomo 二进制版本不低于 v1.19.20；Alpha 字段通过透传兼容，可替换校验二进制。geodata 由运行镜像预置，系统不管理其生命周期；自定义 GEOIP 分类由外部数据源负责。

## 发布与分发

- 每次订阅请求：拉取源（实时）→ 条件拉取规则集 → 需要时进入 pending → 生成 → 校验 → 成功则原子替换当前配置与 generation。
- 只有一份当前配置；不保存历史；不提供回滚。
- 生成失败时，当前配置继续服务；响应可标记 stale。
- provider 内容与主配置同一 generation；旧 generation 的 URL 返回 404。
- 订阅 URL：`/sub/{profileId}.yaml?token=...`；provider URL：`/p/{profileId}/{generationId}/{sourceId}.yaml?token=...`。
- 全局 token 轮换使所有订阅/provider URL 失效。

## 订阅请求时序

1. 校验 token 与 profile。
2. 读取 profile 的有序源子集、routing、base、输出模式。
3. 对源做条件拉取；失败源使用缓存，无缓存则无法生成新配置。
4. 对规则集做条件拉取；hash 变化写入 pending；已确认内容用于本次生成。
5. 节点管线 → Base 合并（含 DNS 模型编译）→ DNS 作用域 → 路由编译。
6. 内部校验 → `mihomo -t`。
7. 通过：生成新 generation，写当前配置与 provider 内容，原子替换。
8. 失败：保留当前配置；返回当前配置与 stale 标记，或 503。
9. 返回 YAML/JSON（订阅只返回 YAML）；provider 端点只读当前 generation。

## 失败矩阵

| 阶段 | 失败 | 结果 |
|---|---|---|
| 源拉取 | 超时/网络错误 | 缓存可用则继续；否则保留当前配置；无当前配置则 503 |
| 源解析 | YAML/链接非法 | 该源生成失败；保留当前配置 |
| 节点管线 | 引用目标缺失/重名不可解 | 生成失败；保留当前配置 |
| DNS 模型 | 结构/引用/rule-set/源非法 | 生成失败并输出 `DNS_MODEL_INVALID` |
| DNS | 同域不同解析器 | 生成失败并列冲突 |
| 路由编译 | 组/规则目标缺失、MATCH 异常 | 生成失败 |
| 规则集 | 无已确认内容且拉取失败 | 生成失败；保留当前配置 |
| 内部校验 | 语义错误 | 生成失败 |
| mihomo -t | 配置不可加载 | 生成失败 |
| 发布 | DB 写失败 | 不替换当前配置；返回错误 |

## 类型锚点

- `Source`, `Node`, `ResolverScope`, `PolicyEntry`：源与 DNS 作用域。
- `DNSProfile`, `DNSSource`, `DNSGroup`, `DNSPolicy`, `DNSRule`, `CompiledModel`：Profile DNS 模型与编译结果。
- `Routing`, `Group`, `Member`, `Ruleset`, `Rule`：路由模型。
- `CurrentConfig`, `Generation`, `RulesetSnapshot`：发布与规则集状态。
- `Diagnostic`：跨阶段错误/警告。

组件契约见 [组件与接口](../design/components.md)；校验阶段与诊断码见 [校验](../design/validation.md)。
