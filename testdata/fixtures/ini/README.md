# INI 导入 fixtures

ACL4SSR/subconverter 形态的 INI 合成 fixture，供 `internal/legacyini` 的 Lexer、ImportResolver、Converter 与合并语义测试离线使用。全部 URL、域名、节点、凭证均为虚构值，不得作为真实路由配置；这里没有可用的订阅地址或节点。

## 目录布局

```text
acl4ssr.ini                    入口文件（testdata/fixtures/acl4ssr.ini）
ini/fragments/base.ini         整文件 import 目标：完整 INI 文档
ini/snippets/groups.txt        条目级 !!import: 目标：custom_proxy_group 裸条目片段
ini/snippets/groups-extra.txt  groups.txt 内嵌 !!import: 目标
ini/snippets/rulesets.txt      条目级 !!import: 目标：ruleset 裸条目片段
ini/layers/10-groups.ini       较早 layer
ini/layers/20-override.ini     较晚 layer
```

引用路径均相对包含文件解析：入口文件引用 `./ini/fragments/base.ini`、`./ini/snippets/groups.txt`、`./ini/snippets/rulesets.txt`；片段 `groups.txt` 以同目录文件名引用 `groups-extra.txt`。

## 输入形态

| 形态 | 本 fixture 的表达 |
|---|---|
| 单文件 | `acl4ssr.ini` 作为 `Entry` |
| 条目级 `!!import:` | `custom_proxy_group=!!import:./ini/snippets/groups.txt`、`ruleset=!!import:./ini/snippets/rulesets.txt`；`groups.txt` 内再以裸行 `!!import:groups-extra.txt` 嵌套一层 |
| 整文件 import | `acl4ssr.ini` 的 `import=./ini/fragments/base.ini`；`base.ini` 是带 `[custom]` section 的完整 INI |
| 多 layer | `ImportRequest.Layers = [ini/layers/10-groups.ini, ini/layers/20-override.ini]`，再加 `Entry = acl4ssr.ini`；layer 按数组顺序合并，20 覆盖 10 的同名组 |
| zip | 不提交二进制 zip：把 `acl4ssr.ini` 与 `ini/` 目录一起打包，`acl4ssr.ini` 位于 bundle 根，entrypoint 指向它；zip 内的相对引用与文件系统内一致。测试用 `archive/zip` 在临时目录现场构造即可 |
| 原生 YAML imports | 本目录的 INI 可被 routing `imports:` 链作为 `.ini` 引用；该形态由 routing YAML 层承载，不在 INI 文件内表达 |

## 覆盖的转换内容

- 组：`select`、`url-test`、`fallback`；成员含 `[]NAME`、`.*`、正则与 `!!GROUPID` / `!!INSERT` / `!!GROUP` / `!!TYPE` / `!!PORT` / `!!SERVER`（见 `fragments/base.ini` 的 `🔧 高级匹配`）。
- 规则集：远程 URL（`https://rules.example.test/direct.list` 等，假 URL，导入期只存元数据）、`clash-domain:` 前缀、`[]GEOSITE`、`[]GEOIP`、`[]FINAL`。
- 节点操作：`rename`（去倍率后缀、HK 归一）、`emoji` + `add_emoji` / `remove_old_emoji`、`include_remarks`、`exclude_remarks`。
- 编译开关：`enable_rule_generator`、`overwrite_original_rules`。

## 合并预期

- `10-groups.ini` 的 `🚀 节点选择` 被 `20-override.ini` 同名覆盖，保留首次出现位置，类型与成员以后者为准。
- `fragments/base.ini` 的 `🇭🇰 香港节点` 被入口文件同名覆盖（整文件 import 是更早层，当前文件条目在其后）。
- 规则集 `(🎯 全球直连, https://rules.example.test/direct.list)` 同时出现在 `10-groups.ini` 与 `base.ini`，按 `(group, 规范化 target)` 去重保留首次位置。
- `overwrite_original_rules` 与 `enable_rule_generator` 标量由最后定义者生效。
- `node_ops` 按层顺序追加；emoji 与 filter 规则顺序应用，机场前缀最后追加。
- `[]FINAL` 仅在入口文件出现一次，转换为唯一且最后的 `MATCH,🚀 节点选择`。

## 配套数据

- INI 中的组匹配与节点过滤预期作用于 `../vpn1.yaml`、`../vpn2.yaml` 的合成节点；两个源在测试 profile 中命名为 `VPN1`、`VPN2`，与 `!!GROUP=VPN1` 成员对应。
- 组名中的区域 emoji（🇭🇰 等）、区域名与 URL 都是假值；规则集 URL 在生成期由 fake fetcher 或已确认快照提供内容，不访问公网。
