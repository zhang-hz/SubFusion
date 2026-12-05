# 合成 fixtures

SubFusion 的离线合成测试数据。所有域名、URL、地址、节点名与凭证均为虚构值，只用于解析、融合、导入、DNS 推导与 `mihomo -t` 校验；**不得作为真实 mihomo 配置、订阅或代理源使用**。

## 边界

- 不提交真实订阅、token、机场节点域名、真实密码或真实配置片段。
- 现有仓库根 `fixtures/VPN1.yaml`、`fixtures/VPN2.yaml` 是脱敏后的历史真实配置，脱敏导致 `hosts` key 重复（同一 key 多次出现），不是有效 YAML 语义输入，**不能作为验收输入**；验收一律使用本目录的合成源。
- 源解析只取 `proxies`、`dns`、`hosts`；两个源里的 `sniffer`、`proxy-groups`、`rules` 用于验证机场运行参数被忽略（记为 ignored），不进入最终配置。
- 文件只描述稳态结构，不含日期、进度或真实环境信息。

## 文件

| 文件 | 形态 | 用途 |
|---|---|---|
| `vpn1.yaml` | 完整 mihomo 源配置 | 源解析、节点管线（前缀/重名/rename/伪节点/引用）、自身监听 DNS 推导、`mihomo -t` |
| `vpn2.yaml` | 完整 mihomo 源配置 | 源解析、节点管线、DoH `nameserver` 回退推导、`mihomo -t` |
| `native-routing.yaml` | SubFusion 原生 routing | schema 解析、组展开（all/match/ref/group_id/insert_group_id）、规则集内联、规则生成；不是 mihomo 配置 |
| `acl4ssr.ini` + `ini/` | INI 导入输入 | 单文件、条目级 `!!import:`（含片段嵌套）、整文件 import、多 layer、zip 源目录；说明见 [ini/README.md](ini/README.md) |
| `../expected/inline.yaml` | mihomo 配置 | inline 输出最小期望骨架，固定生成段形状；不是最终 golden 结果 |

## 假域名与凭证矩阵

| 来源 | 节点 server 域名 | 凭证（假） | 端口 |
|---|---|---|---|
| VPN1 | `vpn1-node-01.example.test`、`vpn1-node-02.example.test`、`vpn1-node-03.example.test` | `vpn1-fake-password-01/02/03` | 35101–35103 |
| VPN1 伪节点 | `192.0.2.99`（IP，非域名） | `vpn1-fake-pseudo-password` | 9 |
| VPN2 | `vpn2-node-01.example.test`、`vpn2-node-02.example.test`、`vpn2-node-03.example.test` | `vpn2-fake-password-01/02/03` | 35201–35203 |

其余假值：

- 解析器与 DoH：`doh-node.vpn1-resolver.example.test`、`doh-default.vpn1-resolver.example.test`、`doh.vpn2-resolver.example.test`，路径均为 `/dns-query`。
- 合成域全部使用保留 TLD `.test` 与保留二级域 `.example`（形如 `*.example.test`）；URL 规则集与连通性检查使用 `rules.example.test`、`cp.example.test`。
- `default-nameserver` 使用文档保留地址 `192.0.2.53`、`198.51.100.53`；IP 节点与规则使用 `192.0.2.0/24`、`192.0.2.99`、`198.51.100.0/24`。

`vpn1.yaml` 与 `vpn2.yaml` 各含一个 `🇭🇰 香港 01`，用于验证机场前缀与重名处理；`vpn1.yaml` 的 `🇭🇰 香港 02 [0.5X]`、`vpn2.yaml` 的 `🇺🇸 美国 01 [0.3X]` 用于验证 rename 去倍率后缀。`vpn1.yaml` 的伪节点「剩余流量：100GB」用于验证伪节点过滤，IP server 用于验证 IP 节点不生成 DNS policy。

## DNS 结构

### vpn1.yaml：自身监听解引用

```text
dns.enable: true
dns.listen: 0.0.0.0:7874
proxy-server-nameserver: [udp://127.0.0.1:7874]   # 指向自身监听
nameserver-policy: 覆盖全部节点域名与 hosts 别名目标
nameserver: https://doh-default.vpn1-resolver.example.test/dns-query
```

- `proxy-server-nameserver` 的 `udp://127.0.0.1:7874` 是回环地址且端口等于 `dns.listen` 端口，属于自身监听；推导时解引用到 `nameserver-policy` 命中的值（`doh-node.vpn1-resolver.example.test`），自身监听地址不进入输出。
- `nameserver-policy` 精确覆盖 `vpn1-node-01/02/03.example.test`、`vpn1-pool-a.example.test`、`vpn1-edge.example.test`。
- `hosts` 提供域名别名链：`vpn1-node-01.example.test → vpn1-pool-a.example.test`、`vpn1-edge.example.test → vpn1-node-03.example.test`；节点域名经 hosts 链可达的 `vpn1-pool-a.example.test` 同样加入 policy 候选。
- 有效解析器：`vpn1-node-01.example.test`、`vpn1-pool-a.example.test`、`vpn1-node-02.example.test`、`vpn1-node-03.example.test` → `https://doh-node.vpn1-resolver.example.test/dns-query`（自身监听解引用 + policy 命中）。

### vpn2.yaml：DoH nameserver 回退

```text
dns.enable: true
无 dns.listen
无 proxy-server-nameserver
无 nameserver-policy
nameserver: [https://doh.vpn2-resolver.example.test/dns-query]
```

- 推导按 `proxy-server-nameserver → nameserver-policy → nameserver` 落到 `nameserver` 的 DoH。
- `hosts`：`vpn2-edge.example.test → vpn2-node-02.example.test`、`vpn2-node-03.example.test → vpn2-pool-b.example.test`；节点域名可达候选为 `vpn2-node-01/02/03.example.test`、`vpn2-pool-b.example.test`。
- 有效解析器：上述节点域名 → `https://doh.vpn2-resolver.example.test/dns-query`。

两个源的节点域名互不重叠，因此 DNS 矩阵无跨源冲突；`sniffer` 段两边内容不同，用于确认最终 sniffer 只来自 Base。

## native-routing.yaml

- `groups` 覆盖 `select`（节点选择/全球直连/广告拦截/ChatGPT）、`url-test`（自动选择、香港/新加坡/美国节点）、`fallback`（日本节点）。
- 成员覆盖 `all`、`match`、`ref`、`group_id`（`0-1`，按 profile 源顺序）、`insert_group_id`；`ref` 目标、规则集目标与规则目标自洽。
- `rulesets` 覆盖 `[]GEOSITE`、`[]GEOIP` 与 URL 形式；`[]FINAL` 由唯一且最后的 `MATCH,🚀 节点选择` 表达。
- 本文件是原生 routing 模型，不经 `mihomo -t`；由 routing/fusion 测试按 routing 编译器消费。

## 校验命令与结果

geodata 使用外部预置目录（本仓库不提交地理库二进制）：

```bash
/tmp/mihomo -t -d /tmp/mihomo-home -f testdata/fixtures/vpn1.yaml        # exit 0
/tmp/mihomo -t -d /tmp/mihomo-home -f testdata/fixtures/vpn2.yaml        # exit 0
/tmp/mihomo -t -d /tmp/mihomo-home -f testdata/expected/inline.yaml      # exit 0
```

- 校验二进制为 mihomo v1.19.34；三条命令均输出 `test is successful` 并退出 0。
- 上述三个 mihomo 文件不含 `GEOSITE`/`GEOIP` 规则，不依赖 geodata 内容；含规则集内联 GEO 规则的生成结果由 fusion 校验时使用预置 geodata。
- `native-routing.yaml`、INI 文件不是 mihomo 配置，不参与该命令；INI 导入结果经 routing schema 校验后再进入生成链路。

### golden 约定

- `testdata/expected/inline.yaml` 由 fusion 测试维护：默认只读，更新必须显式设置 `UPDATE_GOLDEN=1` 并审查 diff，覆盖顶层顺序、节点前缀、组展开、规则内联与 DNS policy 矩阵。
- provider 模式的期望文件（主配置 + 每源 provider 内容）与 INI 导入的期望 routing 分别由 fusion、legacyini 测试放在 `testdata/expected/`。
- golden 不得引入真实域名、token 或订阅地址；fixture 自身的假值保持不变。
