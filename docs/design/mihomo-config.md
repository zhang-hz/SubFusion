# mihomo 配置文件解析

## 范围与角色

SubFusion 处理三类 mihomo 文件：

| 文件 | 角色 | 解析方式 |
|---|---|---|
| 机场源配置 | 提供节点、源 DNS 上下文、hosts | 部分解析：只取 `proxies`/`dns`/`hosts`，其余记录为 ignored |
| Base 配置 | 提供常规 DNS/TUN/sniffer/general 等运行参数 | 完整 mihomo 语义；未知字段透传；与内置模板合并 |
| 生成输出 | 最终 mihomo YAML | 由融合器序列化，必须通过 `mihomo -t` |

解析原则：

- YAML 语法严格：单文档、拒绝重复 key、拒绝非法别名循环。
- mihomo 语义优先：字段默认值、类型、引用与约束由 mihomo v1.19.34 定义。
- 未知/Alpha 字段透传；不因 SubFusion 不认识而丢弃。
- 最终配置只以 `mihomo -t` 的可加载性为发布门。

## 加载与语法

mihomo 使用 Go YAML v3 解析（`go.yaml.in/yaml/v3`）：

- 单文档；多文档只取第一份或报错由调用方决定。SubFusion 要求单文档。
- 重复 mapping key 报错；不静默覆盖。
- YAML 锚点/别名按值解析；输出不承诺保留注释、锚点或原始样式。
- 顶层必须是 mapping；未知顶层字段被 mihomo 的 struct 解析忽略，但 SubFusion 在 Base 中透传。
- 字符串/数字/布尔按 YAML 类型解析；节点、provider、listener 的 map 由 mihomo 的弱类型解码器读取，SubFusion 不做值转换。
- age 加密配置与 `-config` base64 是 mihomo CLI 能力；SubFusion 的源/Base 输入必须是明文 YAML。

加载顺序（mihomo）：

```text
DefaultRawConfig()
  → yaml.Unmarshal(buf, rawCfg)      # 省略字段保留默认值
  → ParseRawConfig(rawCfg)           # 语义解析与校验
```

含义：字段省略时使用 mihomo 默认值；显式写 `0`/`false` 会覆盖默认值。SubFusion 推导源 DNS 时只读取源中**显式出现**的字段，不替源补 mihomo 默认值。

## 顶层字段清单

| 字段 | 类型 | 默认/语义 | SubFusion 行为 |
|---|---|---|---|
| `port` | int | 0；HTTP(S) 入站 | Base 保留 |
| `socks-port` | int | 0；SOCKS 入站 | Base 保留 |
| `redir-port` | int | 0；Linux/macOS redir | Base 保留 |
| `tproxy-port` | int | 0；Linux TProxy | Base 保留 |
| `mixed-port` | int | 0；混合入站 | Base 保留 |
| `ss-config` | string | 空；Shadowsocks 入站配置 | Base 保留 |
| `vmess-config` | string | 空；VMess 入站配置 | Base 保留 |
| `inbound-tfo` | bool | false | Base 保留 |
| `inbound-mptcp` | bool | false | Base 保留 |
| `authentication` | []string | 空；`user:pass` | Base 保留 |
| `skip-auth-prefixes` | []CIDR | 空 | Base 保留 |
| `lan-allowed-ips` | []CIDR | `0.0.0.0/0`、`::/0` | Base 保留 |
| `lan-disallowed-ips` | []CIDR | 空 | Base 保留 |
| `allow-lan` | bool | false | Base 保留 |
| `bind-address` | string | `*` | Base 保留 |
| `mode` | enum | `rule`；`rule`/`global`/`direct`/`script` | Base 保留；生成时校验 |
| `unified-delay` | bool | false | Base 保留 |
| `log-level` | enum | `info`；`silent`/`error`/`warning`/`info`/`debug` | Base 保留 |
| `ipv6` | bool | true；总开关 | Base 保留 |
| `external-controller` | string | 空 | Base 保留 |
| `external-controller-tls` | string | 空 | Base 保留 |
| `external-controller-unix` | string | 空 | Base 保留 |
| `external-controller-pipe` | string | 空 | Base 保留 |
| `external-controller-routing-mark` | int | 0 | Base 保留 |
| `external-controller-cors` | map | `allow-origins: ["*"]`、`allow-private-network: true` | Base 保留 |
| `external-ui` | string | 空 | Base 保留 |
| `external-ui-url` | string | 默认下载地址 | Base 保留 |
| `external-ui-name` | string | 空 | Base 保留 |
| `external-doh-server` | string | 空 | Base 保留 |
| `secret` | string | 空 | Base 保留 |
| `interface-name` | string | 空；出站网卡 | Base 保留 |
| `routing-mark` | int | 0 | Base 保留 |
| `tunnels` | []string/object | 空 | Base 保留；校验引用 |
| `geo-auto-update` | bool | false | Base 保留 |
| `geo-update-interval` | int | 24 小时 | Base 保留 |
| `geodata-mode` | bool | 由内核构建决定；标准构建为 `false` | Base 保留 |
| `geodata-loader` | string | `memconservative`；可选 `standard`，`memc` 是 `memconservative` 别名 | Base 保留 |
| `geosite-matcher` | string | `succinct` | Base 保留 |
| `tcp-concurrent` | bool | false | Base 保留 |
| `find-process-mode` | enum | `strict`；`always`/`strict`/`off` | Base 保留 |
| `global-client-fingerprint` | string | 空 | Base 保留 |
| `global-ua` | string | `clash.meta/<version>` | Base 保留 |
| `etag-support` | bool | true | Base 保留 |
| `keep-alive-idle` | int | 0 | Base 保留 |
| `keep-alive-interval` | int | 0 | Base 保留 |
| `disable-keep-alive` | bool | false | Base 保留 |
| `proxy-providers` | map | 空 | Base 保留；provider 模式追加生成项 |
| `rule-providers` | map | 空 | Base 保留；路由规则不生成 |
| `proxies` | []map | 空 | 源节点 + Base 静态节点；生成覆盖 |
| `proxy-groups` | []map | 空 | Base 额外组 + routing 编译组；生成覆盖 |
| `rules` | []string | 空 | Base 兜底规则 + routing 编译规则 |
| `sub-rules` | map | 空 | Base 保留 |
| `listeners` | []map | 空 | Base 保留 |
| `hosts` | map | 空 | Base 优先 + 源 hosts 合并 |
| `dns` | map | 见下 | Base 常规 DNS + 生成 policy/nameserver |
| `ntp` | map | 见下 | Base 保留 |
| `tun` | map | 见下 | Base 保留 |
| `tuic-server` | map | 见下 | Base 保留 |
| `iptables` | map | 见下 | Base 保留 |
| `experimental` | map | 见下 | Base 保留 |
| `profile` | map | 见下 | Base 保留 |
| `geox-url` | map | 见下 | Base 保留 |
| `sniffer` | map | 见下 | Base 保留 |
| `tls` | map | 见下 | Base 保留 |
| `clash-for-android` | map | 见下 | Base 保留 |

旧式大写键 `Proxy`、`Proxy Group`、`Rule` 不被 mihomo 现代字段识别；SubFusion 在 Base/生成阶段拒绝，避免生成空路由。

## DNS

### 字段

| 字段 | 类型 | 默认/语义 |
|---|---|---|
| `enable` | bool | false |
| `prefer-h3` | bool | false；DoH 并发尝试 HTTP/3 |
| `ipv6` | bool | false |
| `ipv6-timeout` | uint | 100ms；双栈 AAAA 等待 |
| `use-hosts` | bool | true |
| `use-system-hosts` | bool | true |
| `respect-rules` | bool | false；DNS 服务器连接遵守规则 |
| `nameserver` | []string | 默认国内 DoH/DoT；模型-owned（见下） |
| `fallback` | []string | 空；模型-owned（见下） |
| `fallback-filter` | map | `geoip: true`、`geoip-code: CN`；`geosite` 为 geosite code 列表，`ipcidr`/`domain` 为条件列表 |
| `fallback-lazy-query` | bool | false |
| `listen` | string | 空；DNS 服务监听地址 |
| `listen-routing-mark` | int | 0 |
| `enhanced-mode` | enum | `redir-host` / `fake-ip` |
| `fake-ip-range` | CIDR | `198.18.0.1/16` |
| `fake-ip-range6` | CIDR | 空 |
| `fake-ip-filter` | []string | 默认三条 |
| `fake-ip-filter-mode` | enum | `blacklist` / `whitelist` / `rule` |
| `fake-ip-ttl` | int | 1 |
| `default-nameserver` | []string | 默认 4 个纯 IP；模型-owned（见下） |
| `cache-algorithm` | string | 空（LRU）/ `arc` |
| `cache-max-size` | int | 4096 |
| `nameserver-policy` | ordered map | 空；模型-owned（见下） |
| `proxy-server-nameserver` | []string | 空；节点域名专用；由 `dnsfusion` 按源自动生成，Base 不可配置 |
| `proxy-server-nameserver-policy` | ordered map | 空；由 `dnsfusion` 按源自动生成，Base 不可配置 |
| `direct-nameserver` | []string | 空；模型-owned（见下） |
| `direct-nameserver-follow-policy` | bool | false |

字段归属：

- 模型-owned：`nameserver`、`fallback`、`default-nameserver`、`direct-nameserver`、`nameserver-policy`。Profile 保存 DNS 模型后由模型编译生成；Base 中这五个字段被移除，Raw/Base 再写入返回 422 `BASE_DNS_MODEL_MANAGED`。没有模型的旧 Profile 仍从 Base 读取这五个字段。
- 生成段：`proxy-server-nameserver`、`proxy-server-nameserver-policy` 由 `dnsfusion` 按源生成；Base、模型或高级字段出现时 API 返回 422 `BASE_MANAGED_DNS`，生成阶段剥离并告警。
- 高级字段：其余 DNS 字段由 Base 存储并通过 `advanced` 编辑；模型保存不会移除它们。

### 服务器语法

`nameserver` 等条目支持：

```text
114.114.114.114
udp://1.1.1.1:53
tcp://1.1.1.1:53
tls://dns.example.com:853
http://dns.example.com/dns-query
https://dns.example.com/dns-query
quic://dns.example.com:784
system
dhcp://en0
rcode://success
ts://tailscale-node
et://easytier-node
```

- `default-nameserver` 条目只接受纯 IP（可带 scheme/端口，如 `tls://223.5.5.5:853`）或 `system`；主机名、`dhcp://` 会被 mihomo 拒绝。
- DNS 模型 source 额外校验 URL 形态：scheme、host、端口范围、path/query 与 fragment；已知 mihomo 协议按各自形态校验，未知协议保持语法合法并留给最终 mihomo 校验。模型保存后由生成期内部校验与 `mihomo -t` 复核。

fragment/参数：

- `#组名`：该 DNS 连接走指定 proxy/group。
- `#RULES`：该条目遵守 rules（类似 `respect-rules`）。
- `#h3=true`：DoH 强制 HTTP/3。
- `#en0` 等：指定出口网卡。
- 其他 `key=value` 参数保留。

### policy

- key 支持精确域名、`.suffix`、`+.suffix`、`geosite:code`、`rule-set:name`；逗号分隔多个 key。
- GeoIP 不是 mihomo `nameserver-policy` 的合法 key；按 GeoIP/GeoSite 区分 DNS 使用 `fallback-filter`（`geoip`/`geosite`）与 `fallback` 组。
- `fallback-filter` 仅在选中 `fallback` 组时生效：`geoip=true` 时，主 DNS 返回的 IP 不属于 `geoip-code` 地区（LAN/私有地址除外）或命中 `ipcidr` 时改用 `fallback` 组；`geosite`/`domain` 在查询前命中时只查询 `fallback` 组。`geoip=false` 时忽略 `geoip-code`，允许其值为空。
- 域名策略按 trie 最长匹配；geosite/rule-set 策略按出现顺序。
- `proxy-server-nameserver-policy` 只在 `proxy-server-nameserver` 非空时生效。
- `proxy-server-nameserver` 与 `proxy-server-nameserver-policy` 由系统按源自动生成，属于生成段而不是 Base 字段：Profile Base 保存时若包含它们会返回 422 `BASE_MANAGED_DNS`；生成阶段遇到历史 Base 中残留的这两个字段会剥离并产生 `CFG_MANAGED_DNS_IGNORED` warning，生成的 policy 始终优先。
- `respect-rules=true` 要求 `proxy-server-nameserver` 非空。
- `dns.enable=true` 时 `nameserver` 不能为空。
- `default-nameserver` 必须为纯 IP（`system` 等少数形式除外）。

### 解析与 SubFusion

- 源 `dns` 只用于推导节点域名解析器；源常规 DNS 不进入最终配置。
- 推导只读显式字段：`proxy-server-nameserver` → 自身监听解引用 → `nameserver-policy` → `nameserver`；不替源补默认值。
- 自身监听解引用：`proxy-server-nameserver` 条目指向源 `dns.listen` 的回环/通配地址时，改用源的 `nameserver-policy`/`nameserver`。
- `nameserver-policy` 的 `geosite:`/`rule-set:` 键无法在导入期求值；节点域名未命中可求值键时回落 `nameserver`，每个域名仍生成精确 `proxy-server-nameserver-policy` 条目；未命中按源与推导步骤聚合为一条 `DNS_POLICY_MISS` warning（源未配置 `nameserver-policy` 时静默回落）。
- Base 的高级 DNS（`enable`、`prefer-h3`、`ipv6`、`ipv6-timeout`、`use-hosts`、`use-system-hosts`、`respect-rules`、`fallback-filter`、`fallback-lazy-query`、`listen`、`listen-routing-mark`、`enhanced-mode`、`fake-ip-range`、`fake-ip-range6`、`fake-ip-filter`、`fake-ip-filter-mode`、`fake-ip-ttl`、`cache-algorithm`、`cache-max-size`、`direct-nameserver-follow-policy` 及未知字段）原样保留。
- Profile 的 DNS 模型接管 `nameserver`、`fallback`、`default-nameserver`、`direct-nameserver`、`nameserver-policy`：Base 合并后由模型编译结果覆盖（空角色省略），Base 或模板中这五个旧值被移除；Base 中残留的模型-owned 字段产生 `CFG_MODEL_DNS_IGNORED` warning。模型校验/编译失败返回 `DNS_MODEL_INVALID` 并阻断生成。
- 模型 `nameserver-policy` 规则按声明顺序编译为同名 policy，`domain` 原值、`+.suffix`、`.suffix`、`geosite:code`、`rule-set:name`；`rule-set` 需 Base `rule-providers` 存在同名项。
- `proxy-server-nameserver` 与 `proxy-server-nameserver-policy` 只由生成阶段按源写入；模型不生成也不覆盖它们。Base/模型高级字段中出现这两个字段会被 API 拒绝（422 `BASE_MANAGED_DNS`），生成阶段遇到残留值会忽略并告警。
- `respect-rules=true` 且没有源派生解析器时，生成的 `proxy-server-nameserver` 为空，前置条件失败；需要启用至少一个源的 DNS 或关闭 `respect-rules`。
- DNS 服务器 fragment 指向源内组时按引用重写；`#RULES`/`#h3=true`/网卡名保留。

## TUN

常用字段：

| 字段 | 类型 | 默认/语义 |
|---|---|---|
| `enable` | bool | false |
| `device` | string | 空；默认设备名 |
| `stack` | enum | `gvisor` / `system` / `mixed` 等 |
| `dns-mode` | string | 空 |
| `dns-hijack` | []string | `0.0.0.0:53` |
| `auto-route` | bool | true |
| `auto-detect-interface` | bool | true |
| `mtu` | uint32 | 0 |
| `gso` / `gso-max-size` | bool/uint32 | false/0 |
| `inet4-address` / `inet6-address` | []CIDR | inet6 默认 `fdfe:dcba:9876::1/126` |
| `strict-route` | bool | false |
| `route-address` / `route-exclude-address` | []CIDR | 空 |
| `route-address-set` / `route-exclude-address-set` | []string | 空 |
| `include-interface` / `exclude-interface` | []string | 空 |
| `include-uid` / `exclude-uid` / `*-range` | []uint32/[]string | 空 |
| `include-package` / `exclude-package` | []string | 空 |
| `include-mac-address` / `exclude-mac-address` | []string | 空 |
| `exclude-src-port` / `exclude-dst-port` / `*-range` | []uint16/[]string | 空 |
| `auto-redirect` / `auto-redirect-*` | bool/int | false/0 |
| `loopback-address` | []IP | 空 |
| `iproute2-table-index` / `iproute2-rule-index` | int | 0 |
| `endpoint-independent-nat` | bool | false |
| `udp-timeout` / `icmp-timeout` | int64 | 0 |
| `disable-icmp-forwarding` | bool | false |
| `congestion-controller` | string | 空 |
| `file-descriptor` | int | 0 |
| `inet4-route-address` / `inet6-route-address` / `*-exclude-address` | []CIDR | 空 |
| `recvmsgx` / `sendmsgx` | bool | true/false（darwin） |
| `processors-per-channel` | int | 1（gvisor，非公开） |

SubFusion 只透传 Base 的 TUN；机场 TUN 不参与合并。

## Sniffer

| 字段 | 类型 | 默认/语义 |
|---|---|---|
| `enable` | bool | false |
| `override-destination` | bool | true |
| `sniffing` | []string | 空；旧式协议列表 |
| `force-domain` | []string | 空 |
| `skip-src-address` / `skip-dst-address` | []string | 空 |
| `skip-domain` | []string | 空 |
| `port-whitelist` | []string | 空 |
| `force-dns-mapping` | bool | true |
| `parse-pure-ip` | bool | true |
| `sniff` | map | 新式：`protocol → {ports, override-destination}` |

`sniff` 与旧字段可同时存在；具体协议由 mihomo 解析。SubFusion 只透传 Base，机场 sniffer 忽略。

## Proxy Providers

| 字段 | 类型 | 语义 |
|---|---|---|
| `type` | enum | `http` / `file` / `inline` |
| `url` | string | http |
| `path` | string | 本地缓存路径；受 SAFE_PATHS |
| `proxy` | string | 下载走指定 proxy |
| `interval` | int | 秒 |
| `filter` / `exclude-filter` | string | regexp2 过滤节点名 |
| `exclude-type` | string | 排除节点类型 |
| `dialer-proxy` | string | provider 下载/节点连接 |
| `size-limit` | int64 | 响应大小限制 |
| `payload` | []map | inline 节点 |
| `age-secret-key` | string | age 解密 |
| `header` | map[string][]string | HTTP 头 |
| `health-check` | map | `enable/url/interval/timeout/lazy/expected-status` |
| `override` | map | `skip-cert-verify`/`udp`/`up`/`down`/`dialer-proxy`/`interface-name`/`routing-mark`/`ip-version`/`additional-prefix`/`additional-suffix`/`proxy-name`/`override-expr` |

SubFusion 保留 Base provider；provider 模式下追加生成的 http provider，内容只含 `proxies`。源配置中的 provider-only 文件不支持。

## Rule Providers

| 字段 | 类型 | 语义 |
|---|---|---|
| `type` | enum | `http` / `file` / `inline` |
| `behavior` | enum | `domain` / `ipcidr` / `classical` |
| `format` | enum | `yaml` / `text` / `mrs` |
| `url` / `path` | string | 来源/缓存 |
| `proxy` | string | 下载 proxy |
| `interval` | int | 秒 |
| `size-limit` | int64 | 响应限制 |
| `payload` | []string | inline |
| `header` | map | HTTP 头 |
| `path-in-bundle` | string | BundleMRS 路径 |

SubFusion 保留 Base rule-providers；路由规则全部内联，不生成新的 rule-provider。

## Proxy Groups

通用字段：

| 字段 | 类型 | 语义 |
|---|---|---|
| `name` / `type` | string | 必填 |
| `proxies` | []string | 显式成员 |
| `use` | []string | 引用 proxy-providers |
| `url` / `interval` / `timeout` | string/int | 健康检查 |
| `filter` / `exclude-filter` / `exclude-type` | string | 从 provider 过滤 |
| `include-all` / `include-all-proxies` / `include-all-providers` | bool | 全量成员 |
| `lazy` | bool | 懒测速 |
| `expected-status` | string | 期望状态码/范围 |
| `max-failed-times` | int | 失败次数 |
| `empty-fallback` | string | 空组回退 proxy（不能是组） |
| `hidden` | bool | UI 隐藏 |
| `icon` | string | UI 图标 |
| `disable-udp` | bool | 禁用 UDP |
| `default-selected` | string | select 默认项 |
| `strategy` / `hash-key` | string | load-balance |
| `tolerance` | int | url-test |

类型：`select`、`url-test`、`fallback`、`load-balance`。`relay` 已移除；未知类型报错。

## Listeners 与 Tunnels

`listeners` 是 map 列表，按 `type` 分派：

```text
socks, http, mixed, redir, tproxy, tun, tunnel,
shadowsocks, snell, vmess, vless, trojan,
hysteria2, hysteria2-realm, tuic, shadowquic,
anytls, mieru, sudoku, trusttunnel
```

常见字段：`name`、`type`、`port`/`ports`、`listen`、`proxy`、`rule`、`udp`、`users`、`authentication`、`routing-mark`。具体类型的额外字段由对应 listener struct 定义。

`tunnels` 支持两种形式：

```yaml
tunnels:
  - "tcp,0.0.0.0:8080,example.com:80,Proxy"
  - {network: [tcp, udp], address: "0.0.0.0:8080", target: "example.com:80", proxy: Proxy}
```

SubFusion 只保留 Base 的 listeners/tunnels；机场配置中的这两段 ignored。生成后校验 `proxy`/`rule` 引用。

## Rules 与 Sub-rules

规则类型（按 mihomo v1.19.34）：

```text
DOMAIN, DOMAIN-SUFFIX, DOMAIN-KEYWORD, DOMAIN-REGEX, DOMAIN-WILDCARD,
GEOSITE, GEOIP, SRC-GEOIP, IP-CIDR, IP-CIDR6, IP-SUFFIX,
SRC-IP-CIDR, SRC-IP-SUFFIX, IP-ASN, SRC-IP-ASN,
DST-PORT, SRC-PORT, NETWORK, DSCP, UID,
PROCESS-NAME, PROCESS-NAME-REGEX, PROCESS-NAME-WILDCARD,
PROCESS-PATH, PROCESS-PATH-REGEX, PROCESS-PATH-WILDCARD,
IN-NAME, IN-TYPE, IN-USER, IN-PORT,
RULE-SET, SUB-RULE, AND, OR, NOT, MATCH, REMATCH-NAME
```

- 目标必须存在于 proxies/groups/sub-rules 中；`SUB-RULE` 目标为 sub-rule 名。
- `AND/OR/NOT` 的 payload 使用嵌套括号；解析器按 mihomo 语法处理。
- `RULE-SET` 引用 rule-provider；SubFusion 不生成，但 Base 可带。
- `MATCH` 必须唯一且最后；生成阶段校验。
- `sub-rules` 为 map；引用循环由 mihomo 校验。

## Hosts

`hosts` 值支持：

```yaml
hosts:
  'example.com': 1.2.3.4
  '*.example.com': [1.2.3.4, 5.6.7.8]
  'alias.example.com': 'target.example.com'
  'home.lan': 'lan'
```

- IP 字符串/列表、域名别名、`lan` 特殊值。
- 域名别名链由 mihomo 解析；循环报错。
- SubFusion 合并 Base 与源 hosts；Base 优先，冲突失败。

## 其他段

### NTP

`enable`、`server`（默认 `time.apple.com`）、`port`（123）、`interval`（30）、`dialer-proxy`、`write-to-system`。

### TLS

`certificate`、`private-key`、`client-auth-type`、`client-auth-cert`、`ech-key`、`custom-certifactes`（mihomo 兼容拼写）等。Base 保留。

### Experimental

`fingerprints`、`quic-go-disable-gso`、`quic-go-disable-ecn`（默认 true）、`dialer-ip4p-convert`。

### Profile

`store-selected`（默认 true）、`store-fake-ip`。

### GeoX URL

`geoip`、`mmdb`、`asn`、`geosite` 四个 URL；SubFusion 只写配置，不管理下载。未覆盖时使用 mihomo v1.19.34 默认值：

| 字段 | 内核默认 |
|---|---|
| `geox-url.geoip` | `https://github.com/MetaCubeX/meta-rules-dat/releases/download/latest/geoip.dat` |
| `geox-url.geosite` | `https://github.com/MetaCubeX/meta-rules-dat/releases/download/latest/geosite.dat` |
| `geox-url.mmdb` | `https://github.com/MetaCubeX/meta-rules-dat/releases/download/latest/geoip.metadb` |
| `geox-url.asn` | `https://github.com/MetaCubeX/meta-rules-dat/releases/download/latest/GeoLite2-ASN.mmdb` |

`geodata-mode`、`geodata-loader`、`geo-auto-update`、`geo-update-interval`、`geox-url` 由 Base 透传；结构化 Base API 与 Profile Base 页只把显式覆盖写入 Base，留空字段由内核默认值生效。

### IPTables

`enable`、`inbound-interface`（默认 `lo`）、`bypass`、`dns-redirect`（默认 true）。

### TUIC Server

`enable`、`listen`、`token`、`users`、`certificate`、`private-key`、`congestion-controller`、`max-idle-time`、`authentication-timeout`、`alpn`、`max-udp-relay-packet-size`、`cwnd`。Base 保留。

### Clash for Android

`append-system-dns`、`ui-subtitle-pattern`。Base 保留。

## 源配置解析

源内容必须是明文 mihomo YAML 或链接列表。YAML 源的处理：

1. 解析单文档 mapping；拒绝重复 key。
2. 读取 `proxies` 序列；每项必须是 mapping；保留原始字段/值。
3. 读取 `dns` mapping 用于解析器推导；不把源常规 DNS 写入输出。
4. 读取 `hosts` mapping；按 Base 优先规则合并。
5. 记录其余顶层段为 ignored（`proxy-groups`、`rules`、`tun`、`sniffer`、`listeners` 等）。

边界：

- `proxies` 缺失或为空：`SRC_NO_PROXIES`。
- 只有 `proxy-providers` 没有内联 `proxies`：`SRC_PROVIDER_ONLY`（v1 不支持）。
- 节点无 `server/port` 的合法类型（如 tailscale/zerotier）允许；其他类型由 `mihomo -t` 最终判定。
- 节点 `name` 重复允许在解析期存在，由节点管线处理最终命名。
- 节点字段原样保留；不做类型转换，不丢弃未知字段。
- 源 `dns` 缺省或关闭时无专用解析器；节点域名回落到 Base 解析器并告警。
- 源 `dns` 的 `nameserver-policy` 按精确域名键与 `+./.` 后缀键匹配；geosite/rule-set 键不求值。
- 源 `hosts` 可配置 `hosts: ignore` 不贡献。
- 机场源的 `proxy-groups`/`rules` 等不合并；只在测试摘要中显示 ignored。

## Base 配置解析与合并

- Base 可为完整 mihomo 配置或部分片段；必须是明文 YAML。
- 与内置模板合并：mapping 递归合并；标量/数组由 Base 覆盖模板；未知字段透传。
- 生成阶段覆盖/注入：`proxies`、`proxy-groups`、`rules`、`proxy-providers`（provider 模式）、`dns.proxy-server-nameserver`、`dns.proxy-server-nameserver-policy`、`hosts` 合并结果。`dns.proxy-server-nameserver` 与 `dns.proxy-server-nameserver-policy` 只由生成阶段拥有；Base 中不允许配置，残留值在生成时剥离并告警。
- Profile 有 DNS 模型时，Base 合并后先用模型编译的 `nameserver`、`fallback`、`default-nameserver`、`direct-nameserver`、`nameserver-policy` 覆盖这五个字段，再进入 DNS 作用域规划；Base 中残留的模型-owned 字段被忽略并产生 `CFG_MODEL_DNS_IGNORED` warning。
- Base 的 `proxy-groups` 作为额外组保留；routing 同名组优先，冲突失败。
- Base 的 `rules` 在 routing 非 MATCH 规则之后、MATCH 之前插入；`overwrite_original_rules=true` 时忽略。
- Base 的 `listeners`/`tunnels`/`sub-rules` 保留；生成后校验引用。
- Base 的 `rule-providers` 保留；SubFusion 不为路由规则生成新 provider。
- Base 的 `proxy-providers` 保留；provider 模式追加生成项；同名冲突失败。
- Base 的旧式大写键拒绝；`sniffer`/`tun`/`dns` 等按 mihomo 语义解析。
- 机场配置的 general/DNS/TUN/sniffer/listeners 等不合并；只贡献节点、DNS 上下文、hosts。

## 生成输出

- 顶层顺序稳定：general/inbound → controller → dns → proxies → proxy-providers → proxy-groups → rule-providers → rules → sub-rules → listeners → tunnels → hosts → tun → sniffer → ntp → tls → experimental → profile → geox-url → 其他透传段。
- YAML 使用 block style；字符串按需引号；数字型密码/端口保持原始标量类型；不输出注释/锚点。
- 不输出旧式 `Proxy`/`Proxy Group`/`Rule`。
- 生成后必须通过内部校验与 `mihomo -t`；否则不发布。

## mihomo 校验行为

`mihomo -t` 触发 mihomo 的完整配置解析：

- 代理名称重复、组名重复、监听器名重复报错。
- 组 DAG 环、规则目标缺失、sub-rule 环、rule-provider 缺失、tunnel 目标缺失报错。
- DNS 前置条件、policy 合法性、fake-ip 范围、hosts 循环报错。
- provider/listener 字段类型与必填项由 mihomo structure decoder 校验。
- geodata 缺失时可能尝试下载；运行镜像预置 geodata，避免运行期网络依赖。
- `mihomo -t` 的解析顺序与副作用不进入 SubFusion 的语义；SubFusion 只消费成功/失败与 stderr 诊断。

## 解析错误示例

| 场景 | 结果 |
|---|---|
| 重复顶层 key | YAML 解析失败 |
| `proxies` 不是序列 | 源解析失败 `SRC_STRUCT` |
| 只有 `proxy-providers` | `SRC_PROVIDER_ONLY` |
| DNS policy 非空但 proxy-server-nameserver 为空 | mihomo -t 失败 `MIMO_EXIT` / 内部 `DNS_POLICY_PRECOND` |
| 组引用不存在 | mihomo -t 失败 `REF_GROUP` |
| 规则目标不存在 | mihomo -t 失败 `REF_RULE_TARGET` |
| listener 类型未知 | mihomo -t 失败 `MIMO_EXIT` |
| 旧式 `Proxy:` 键 | SubFusion 拒绝 `CFG_LEGACY_KEY` |
| Base 含 `dns.proxy-server-nameserver` / policy | 保存返回 422 `BASE_MANAGED_DNS`；生成阶段忽略并告警 `CFG_MANAGED_DNS_IGNORED` |
| 模型存在时 Base/Raw 写 `nameserver` 等模型-owned 字段 | 返回 422 `BASE_DNS_MODEL_MANAGED`；生成阶段忽略并告警 `CFG_MODEL_DNS_IGNORED` |
| DNS 模型 rule-set 缺少 Base rule-provider、角色引用缺失或重复 policy key | `DNS_MODEL_INVALID` 诊断（`location.field` 指向 `model.*`）；保存/生成失败 |

## 类型锚点

mihomo v1.19.34 的对应符号：

| 范围 | 符号 |
|---|---|
| 顶层 | `config.RawConfig` |
| DNS | `config.RawDNS`、`config.DNS`、`dns.Policy` |
| TUN | `config.RawTun`、`LC.Tun` |
| Sniffer | `config.RawSniffer`、`config.RawSniffingConfig` |
| Providers | `adapter/provider.proxyProviderSchema`、`rules/provider.ruleProviderSchema` |
| Groups | `adapter/outboundgroup.GroupCommonOption` |
| Listeners | `listener.ParseListener` 与各 `IN.*Option` |
| Tunnels | `LC.Tunnel` |
| Rules | `rules/parser.go` 与 `RC.ParseRulePayload` |
| 默认值 | `config.DefaultRawConfig` |
| 校验流程 | `config.ParseRawConfig` |
