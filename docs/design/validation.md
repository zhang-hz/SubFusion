# 校验

## 目标

校验回答两个问题：

1. 生成内容在 SubFusion 的语义上是否自洽（引用、DNS、路由、provider）。
2. 生成内容是否能被目标 mihomo 加载（`mihomo -t`）。

两层都通过才允许替换当前配置；任何一层失败都不发布。

## 校验对象

```go
type Candidate struct {
    Config    []byte
    Providers []ProviderFile
    OutputMode OutputMode
}

type ProviderFile struct {
    SourceID string
    YAML     []byte
}
```

- `Config`：最终 mihomo YAML。
- `Providers`：provider 模式下每个源的内容；inline 模式为空。
- `OutputMode`：`inline` 或 `providers`。

## 校验阶段

```text
1. YAML 解析/重复键
2. 结构/字段校验
3. 引用与图校验
4. DNS 前置与作用域校验
5. provider 内容校验
6. mihomo -t
7. 汇总 Result
```

阶段 1–5 是内部校验；阶段 6 是外部二进制校验。阶段 1–4 失败时不运行阶段 6。

## 内部校验

### YAML 与结构

- 单文档；顶层 mapping；拒绝重复 key、非法别名循环、超深嵌套。
- 顶层段类型：`proxies`/`proxy-groups`/`rules`/`sub-rules`/`listeners`/`tunnels` 为序列；`dns`/`tun`/`sniffer`/`hosts` 等为 mapping；规则为字符串列表。
- 原生 routing 已在上游按严格 schema 校验；此处校验最终 mihomo YAML。

### 引用与图

- 节点名称唯一。
- 组名称唯一；组类型合法；组选项与类型匹配。
- 组 `proxies`/`use` 引用存在；组依赖无环。
- 规则目标存在（组、内置代理、子规则）；`MATCH` 唯一且在最后。
- `rule-providers` 引用存在；`sub-rules` 引用存在。
- `listeners`/`tunnels` 的 `proxy`/`rule` 引用存在。
- provider 名称唯一；`use` 引用的 provider 存在。

### DNS

- `dns.enable=true` 时 `nameserver` 非空。
- `default-nameserver` 非空且为纯 IP 或 `system` 允许形式。
- `proxy-server-nameserver` 非空，或不存在需要它的 policy/`respect-rules`。
- `proxy-server-nameserver-policy` 非空时 `proxy-server-nameserver` 非空。
- `proxy-server-nameserver` 与 `proxy-server-nameserver-policy` 属于生成段，不来自 Base；Base 中出现时保存阶段返回 422 `BASE_MANAGED_DNS`，生成阶段剥离并告警 `CFG_MANAGED_DNS_IGNORED`。
- policy key 为合法域名、`+.suffix`、`.suffix`、`geosite:`、`rule-set:`；域名可通过 trie 校验。GeoIP 不是 nameserver-policy key。
- policy 值可解析为 DNS 服务器；服务器 scheme 允许 `udp`/`tcp`/`tls`/`http`/`https`/`quic`/`h3`/`dhcp`/`system`/`rcode`/`ts`/`et`，模型 source 另做 host/port/path/params 语法校验。
- `fallback-filter.geosite` 为 geosite code 列表；`fallback-filter` 的 `geoip`/`geoip-code`/`ipcidr`/`domain` 类型按 mihomo 语义校验；`geoip-code` 仅在 `geoip=true` 时要求非空，`geoip=false` 时忽略其值并允许空字符串。
- Profile DNS 模型在保存与生成前校验 `DNSProfile`：版本、source/group/角色/规则引用、source server 语法、group 去重、`rule_set` 对应 Base `rule-providers`、`default-nameserver` 纯 IP；失败为 `DNS_MODEL_INVALID`（`location.field=model.*`）。
- `fallback-filter` 结构合法；`fake-ip-range` 为 IPv4 前缀；`fake-ip-range6` 为 IPv6 前缀。
- 同一域名/后缀映射到不同解析器的冲突由 DNS 规划阶段提前失败；校验阶段复核 policy 不存在重复冲突键。

### 节点

- 必须有 `name`、`type`。
- 除 Tailscale/ZeroTier 等无 server 类型外，`server`/`port` 必填且端口合法。
- 节点字段允许未知/Alpha 字段；不因未知字段失败。
- 节点名称中的控制字符拒绝；空名拒绝。

### Provider

- provider 模式要求每个选中源恰有一份 provider 内容；inline 模式忽略 provider 内容。
- provider YAML 顶层为 mapping 且含 `proxies` 序列；否则 `PROV_STRUCT`。
- provider 内容中的节点进入合成校验：把所有 provider 节点合并为一个内联临时候选，跑一次 `mihomo -t`。
- provider 内容哈希与 generation 记录一致；不一致视为内部错误。

### Base 与生成段

- Base 中的 general/DNS/TUN/sniffer 等按 mihomo 语义校验；未知字段透传。
- 生成段（proxies/groups/rules/providers）必须覆盖对应 base 段；不允许同时出现旧式 `Proxy`/`Proxy Group`/`Rule` 大写键。
- `dns.proxy-server-nameserver` 与 `dns.proxy-server-nameserver-policy` 不允许出现在 Base（Profile 创建/更新、Raw 保存、Base PATCH）或 DNS 模型 advanced 中；保存返回 422 `BASE_MANAGED_DNS`，生成阶段遇到残留值剥离并产生 warning，自动生成结果优先。
- Profile 已有 DNS 模型时，Raw Base 保存、预览草稿与 Base PATCH 不得写入模型-owned DNS 字段（`nameserver`/`fallback`/`default-nameserver`/`direct-nameserver`/`nameserver-policy`）；违者返回 422 `BASE_DNS_MODEL_MANAGED`，旧 Profile（无模型）保持原行为。生成阶段 Base 残留模型-owned 字段被模型覆盖并产生 `CFG_MODEL_DNS_IGNORED` warning。
- `mode` 必须为 `rule`/`global`/`direct` 之一；订阅配置固定使用 `rule` 或按 base 原值。
- provider 模式需要 `public_base_url` 非空；缺少时生成阶段已失败，校验复核。
- 结构化 Base API（`PATCH /api/profiles/:id/base`）在保存前校验 DNS/GeoIP 可编辑字段：`BASE_DNS_INVALID` / `BASE_GEOIP_INVALID` 诊断定位 `location.field`（如 `dns.enhanced-mode`、`geox-url.geoip`）；无效值返回 422 `BASE_INVALID`，不写入 Base。

## mihomo 校验

### 命令

```text
<binary> -t -d <geodata_dir> -f <temp_config>
```

- 使用 `exec.CommandContext`，不经过 shell。
- 临时配置文件权限 0600；每次校验后删除。
- 超时来自设置 `mihomo_timeout_ms`（默认 10s）。
- 环境变量最小化；不注入用户可控参数。
- 校验进程以非 root 运行；与主进程同一服务账户。

### 版本

- 首次使用前执行 `<binary> -v`，解析版本。
- 版本必须 ≥ v1.19.20；不满足返回 `MIMO_VERSION`。
- 版本探测结果缓存；二进制路径变化时重新探测。
- 允许替换为 Alpha 构建；Alpha 字段通过透传兼容。

### 输出解析

- 退出码 0 且输出包含成功标识：通过。
- 退出码非 0：失败；stderr 按行收集，转成 `MIMO_EXIT` 诊断。
- 超时：`MIMO_TIMEOUT`。
- 二进制不存在/不可执行：`MIMO_BINARY`。
- geodata 缺失且无法加载：`MIMO_GEODATA`。

### Provider 合成校验

```text
proxies = 所有 provider 的 proxies 合并
proxy-groups = [{name: VALIDATION, type: select, proxies: [所有节点名, DIRECT]}]
rules = [MATCH,VALIDATION]
```

- 该临时配置只用于节点语法校验；不包含真实路由。
- 合成失败或节点重名视为 provider 内容错误。
- 合成配置同样使用 `mihomo -t`；可与主配置校验共享一次二进制调用预算。

## Result

```go
type Result struct {
    OK      bool
    Diags   []Diagnostic
    Mihomo  MihomoResult
    CheckedAt time.Time
}

type MihomoResult struct {
    Version string
    ExitCode int
    Stderr  string
    TimedOut bool
}
```

- `OK=true` 当且仅当无 error 级诊断且 `mihomo -t` 成功。
- warning 不阻断发布；进入当前配置的 diagnostics。
- `CheckedAt` 只用于状态展示，不参与配置内容。

## 发布门

```text
if !result.OK:
    不写 current_configs
    保留旧 current_configs
    订阅继续服务旧配置（stale）
    无旧配置则 503
```

- 预览失败返回诊断，不发布。
- 刷新失败返回诊断；当前配置保持不变。
- 校验结果不缓存为"永久通过"；每次候选生成都重新校验。

## 诊断码

| 前缀 | 含义 | 示例 |
|---|---|---|
| `CFG_*` | 最终 YAML 结构与类型 | `CFG_YAML`、`CFG_DUP_KEY`、`CFG_TYPE` |
| `CFG_MANAGED_DNS_IGNORED` | 生成阶段忽略 Base 中残留的受管 DNS 字段（warning） | `CFG_MANAGED_DNS_IGNORED` |
| `CFG_MODEL_DNS_IGNORED` | 模型生效时忽略 Base 中残留的模型-owned DNS 字段（warning） | `CFG_MODEL_DNS_IGNORED` |
| `BASE_*` | Base 配置 API | `BASE_MANAGED_DNS`、`BASE_INVALID`、`BASE_DNS_INVALID`、`BASE_GEOIP_INVALID`、`BASE_DNS_MODEL_MANAGED` |
| `REF_*` | 引用/图 | `REF_PROXY`、`REF_GROUP`、`REF_RULE_TARGET`、`REF_CYCLE` |
| `DNS_*` | DNS 前置/策略/模型 | `DNS_NAMESERVER_EMPTY`、`DNS_DEFAULT_NS`、`DNS_POLICY_PRECOND`、`DNS_POLICY_CONFLICT`、`DNS_MODEL_INVALID`、`DNS_MODEL_BASE_IGNORED`、`DNS_MODEL_POLICY_KEY_SKIPPED`、`DNS_MODEL_RULE_SET_MISSING`、`DNS_MODEL_NAMESERVER_EMPTY`、`DNS_MODEL_COMPILE` |
| `NODE_*` | 节点字段 | `NODE_NAME`、`NODE_SERVER`、`NODE_PORT` |
| `PROV_*` | provider | `PROV_STRUCT`、`PROV_HASH`、`PROV_SYNTH` |
| `MIMO_*` | 外部校验 | `MIMO_BINARY`、`MIMO_VERSION`、`MIMO_EXIT`、`MIMO_TIMEOUT`、`MIMO_GEODATA` |
| `SRC_*` | 源获取/解析 | `SRC_FETCH`、`SRC_YAML`、`SRC_LINK` |
| `INI_*` | INI 导入 | 见 [INI 解析](ini-parser.md) |
| `RTE_*` | routing 编译 | `RTE_GROUP_TYPE`、`RTE_MATCH`、`RTE_MEMBER` |
| `PUB_*` | 发布 | `PUB_TX`、`PUB_STORE` |

诊断字段：

```json
{
  "severity": "error",
  "code": "REF_RULE_TARGET",
  "scope": "render",
  "location": {"rule_index": 42, "line": "DOMAIN,example.com,MissingGroup"},
  "message": "规则目标组不存在",
  "hint": "创建该组或修正规则目标"
}
```

## 安全

- 校验二进制路径由设置提供；不拼接 shell。
- 临时文件写入 `{data_dir}/tmp`；随机文件名；0600；校验后删除。
- 不把用户可控内容放进命令行参数。
- stderr 返回给管理员前截断长度；不返回环境变量或内部路径。
- 校验进程超时后杀死整个进程组，避免子进程残留。
- geodata 由镜像预置；系统不下载/同步。

## 不变量

- 只有内部校验与 `mihomo -t` 都通过才发布。
- 失败不替换当前配置；有当前配置继续服务，无则 503。
- 预览不写 current_configs。
- provider 内容与主配置一起校验、一起发布。
- 校验是纯函数式边界：相同候选与相同二进制/geodata 得到相同结论（时间与日志除外）。
