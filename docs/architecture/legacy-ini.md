# INI 导入与级联

## 定位与边界

INI 是 ACL4SSR/subconverter 路由配置的导入来源，不是运行时格式。

导入过程把 INI 转换为 SubFusion 原生 routing 模型；生成与订阅只读取原生模型。INI 文件、片段、zip 与远程 URL 只作为导入输入存在，不参与生成期解析。

导入能力覆盖：

- 路由核心：策略组、规则集、伪规则、规则生成开关。
- 节点操作：rename、emoji、include/exclude。
- 组内高级匹配：`!!GROUPID`、`!!INSERT`、`!!GROUP`、`!!TYPE`、`!!PORT`、`!!SERVER`。
- 外部配置与级联：条目级片段、整文件导入、多 layer、zip、原生 YAML imports。

不覆盖：

- Inja 模板与模板变量。
- QuickJS 脚本、`script:`、`filter_script`、`sort_script`。
- TOML 外部配置。
- `[Profile]` 请求参数包与 `/getprofile`。
- subconverter 的多客户端 base、gist、managed-config、cron、generate.ini。
- `!!PROVIDER=` 与 subconverter provider 语义。

## 输入形态

| 形态 | 说明 |
|---|---|
| 单文件 | 上传 `.ini`、粘贴文本或提供 URL |
| URL-only | 只提供 URL 列表；第一个 URL 作为入口，其余作为入口之前的层 |
| 条目级片段 | `!!import:` 引用的 `.txt`/`.list` 片段 |
| 整文件级联 | `[custom] import=` / `include=` / `imports=` 引用另一个完整 INI |
| 多 layer | 按顺序添加多个 INI；等价于逐层整文件导入 |
| zip bundle | 上传包含 `main.ini` 与片段的 zip，选择 entrypoint |
| 原生 YAML imports | routing 的 `imports:` 列表混合引用 `.ini` 与 `.yaml` |

导入接口返回 ImportTree、结构化的 routing 中间模型摘要（组/规则集/规则）、计数与诊断；规则集保留 URL/GEOSITE/GEOIP/内联来源，只有 Profile 生成时才按已批准内容内联为最终 rules。确认后保存为原生 routing；重新导入不修改运行中的当前配置，只有之后的生成才使用新 routing。

## 解析模型

```text
INI 文本
  → Lexer（section/key/行号/重复 key）
  → ImportResolver（本地/URL/zip 虚拟文件系统）
  → ResolvedDoc（展开后的条目）
  → Converter（routing 模型）
  → ImportReport（计数、重复、警告、错误）
```

Lexer 规则：

- 保留 section、key 顺序与重复 key；INI 的多值语义不能压成 map。
- 支持 UTF-8 BOM、CRLF、无尾换行。
- 只把行首 `;`、`#`、`//` 作为注释；不剥行内 `#`，因为 URL fragment 可能合法。
- 保留每条 item 的来源文件、行号与层号，供诊断定位。

## 支持的 INI 结构

| Section / Key | 映射 |
|---|---|
| `[custom] custom_proxy_group` | routing.groups |
| `[custom] ruleset` / `surge_ruleset` | routing.rulesets |
| `[custom] enable_rule_generator` | compile_options.enable_rules |
| `[custom] overwrite_original_rules` | compile_options.overwrite_base_rules |
| `[custom] import` / `include` / `imports` | 整文件级联 |
| `[custom] rename` | routing.node_ops.rename |
| `[custom] emoji` | routing.node_ops.emoji.rules |
| `[custom] add_emoji` / `remove_old_emoji` | routing.node_ops.emoji |
| `[custom] include_remarks` / `exclude_remarks` | routing.node_ops.include/exclude |
| `[custom] clash_rule_base` | 忽略并告警；base 由 profile 提供 |
| `[proxy_groups] custom_proxy_group` | pref 风格合并 |
| `[rulesets] enabled` / `ruleset` / `overwrite_original_rules` | pref 风格合并 |
| `[node_pref] rename_node` | routing.node_ops.rename |
| `[emojis] add_emoji` / `remove_old_emoji` / `rule` | routing.node_ops.emoji |
| `[Profile]` / `[template]` / `[common]` / `[server]` | 忽略并告警 |
| 未知 key | 告警，不失败 |

`clash_use_new_field_name`、`clash_proxies_style` 等输出样式键不影响原生 routing，导入时忽略。

## 组语法

```ini
custom_proxy_group=名称`类型`成员1`成员2`...`[url]`[interval,timeout,tolerance]
```

- 分隔符为反引号；首两段是名称与类型。
- `select` 只消费成员段。
- `url-test`、`fallback`、`load-balance` 至少 5 段；最后两段是 URL 与 `interval,timeout,tolerance`。
- 类型只允许 `select`、`url-test`、`fallback`、`load-balance`；`relay`、`ssid`、`smart` 导入报错。
- 空成员组在编译期回退 `DIRECT` 并告警。

成员：

| 写法 | 语义 |
|---|---|
| `[]NAME` | 直接引用组或 `DIRECT`/`REJECT`/`PASS` |
| `.[]NAME` | ACL4SSR 历史笔误兼容：按 `[]NAME` 引用，导入报 `INI015` warning |
| `.*` / 正则 | 对最终节点名做 RE2 搜索匹配 |
| `!!GROUPID=...` / `!!INSERT=...` | 按 profile 源选择顺序编号的组号/区间；base 静态节点为 `-1` |
| `!!GROUP=...` | 匹配源名称 |
| `!!TYPE=...` | 匹配节点类型 |
| `!!PORT=...` | 匹配端口 |
| `!!SERVER=...` | 匹配节点 server |
| `script:` | 不支持，导入报错 |
| `!!PROVIDER=` | 不支持，导入报错 |

正则使用 RE2 语义；PCRE 独有构造（lookbehind 等）不被接受，导入时给出明确错误。成员展开与去重由 routing 编译器完成。

## 规则集语法

```ini
ruleset=目标组,https://example.com/rules.list[,interval]
ruleset=目标组,[]GEOSITE,openai
ruleset=目标组,[]GEOIP,CN
ruleset=目标组,[]FINAL
```

- `group,URL` 是远程规则集；`interval` 只作为元数据展示，刷新由订阅请求驱动。
- `group,[]TYPE,code` 是伪规则，直接进入内联规则。
- `[]FINAL` 映射为 `MATCH,group`。
- `clash-domain:`、`clash-ipcidr:`、`clash-classic:` 前缀识别为对应格式提示。
- `surge:`、`quanx:` 内容按基础规则类型转换；无法映射的规则类型报错。
- 规则集内容最终全部内联到 `rules`；不生成 rule-providers。

规则集去重键是 `(目标组, 规范化 URL/伪规则)`；保留首次出现的位置。

## 级联

### A. 条目级 `!!import:`

```ini
[custom]
custom_proxy_group=!!import:snippets/groups.txt
ruleset=!!import:snippets/rulesets.txt
```

- 适用于 `custom_proxy_group`、`ruleset`、`rename`、`emoji`、`include_remarks`、`exclude_remarks`。
- 被引用内容按"裸条目行"处理：逐行去注释/空行后插入当前位置。
- 片段内部可以继续使用 `!!import:`。
- 引用可以是本地路径、HTTP(S) URL 或 zip member。

### B. 整文件 `import=` / `include=` / `imports=`

```ini
[custom]
import=./fragments/base.ini
import=./fragments/overrides.ini
```

- 被导入文件是完整 INI，可以包含 section。
- 被导入文件作为更早的层，先合并；当前文件在其后。
- 多个 import 按出现顺序依次合并。
- 支持递归；同一文件内可与条目级 `!!import:` 混用。

### C. 原生 YAML imports

```yaml
version: 1
imports:
  - ./fragments/base.ini
  - ./fragments/groups.yaml
  - https://example.com/overrides.ini
```

- `.ini` 先转换为 routing 模型，再按顺序合并。
- `.yaml` 直接作为 routing 模型。
- 多 layer 是同一 imports 链的 UI 表达；zip bundle 在上传后建立临时 import root。

### 引用解析与安全

- 本地引用相对包含文件解析，必须落在 `import_root` 内。
- URL 引用支持相对解析；受 SSRF 防护约束。
- zip 引用相对 bundle entry 解析；禁止 zip slip。
- 禁止路径逃逸、symlink 逃逸与越界读取。
- 限制：深度 8；单文件 5MB；单次总 20MB；最多 10,000 条目；按 canonical path/URL 检测循环。
- ImportTree 与诊断中的 URL 只展示安全形式（scheme/host/path，不含 userinfo、query 与 fragment）；完整 URL 只作为拉取目标与去重键，URL 中的访问 token 不进入日志或响应展示。

## 合并语义

层与层之间从左到右，后者覆盖前者：

| 数据 | 合并规则 |
|---|---|
| 标量编译选项 | 最后定义者生效 |
| groups | 按 name 覆盖；保留原位置；新组追加；同层重复后者生效并告警 |
| rulesets | 按 `(group, 规范化 URL/伪规则)` 去重；保留首次位置 |
| node_ops.rename/emoji/include/exclude | 按层顺序追加；规则按顺序应用 |
| 显式 rules | 按层顺序追加；全局按规则文本去重保序 |
| MATCH | 唯一且最后 |
| import 树 | 条目级展开发生在解析阶段；展开条目参与上述规则 |

## 节点操作

INI 节点操作是全局操作，作用于 profile 选中的全部源：

- `include_remarks` / `exclude_remarks`：对原始节点名做正则过滤。
- `remove_old_emoji`：按配置移除旧 emoji 前缀。
- `rename`：按规则顺序对原始名做正则替换。
- `emoji`：按规则顺序添加 emoji。
- 机场前缀最后追加。

节点操作的执行顺序由 [配置融合流水线](fusion-pipeline.md) 固定；组匹配看到最终名称。

## 重新导入与来源同步

- 导入提交保存原生 routing 与 `import_meta`（`tree`、`report`、`source`）；不保存 INI 正文作为运行时依赖。
- `source` 区分可刷新 URL 来源与快照：URL 入口 + URL 层（含 URL-only 的入口提升）可刷新；上传文件、zip、内联层、本地路径与 `import_root` 是快照，`refreshable=false` 并记录原因，不把正文或本地内容写入元数据。
- 旧 routing 的 `import_meta` 只有 `tree` 时，URL 根节点（及 URL 层子节点）可作为刷新来源；非 URL 入口/层或已脱敏的 URL 凭据不可刷新。
- 同步/刷新读取保存的来源，用当前设置（GitHub 镜像、`allow_private_sources`）重新拉取，并复用同一套 legacyini 解析、级联与合并语义，生成新的 ImportTree、routing 预览与模型级 diff；解析告警（含 `.[]DIRECT` → `INI015`）完整保留。
- 同步只生成预览，不修改 routing；不可刷新返回 `ROUTING_NOT_REFRESHABLE`；上游/解析失败返回真实诊断且不产生可提交预览。
- UI 展示与当前 routing 的 diff；确认后整体替换模型与来源。整体替换会丢失手工修改且不保留历史，确认前明确提示；替换后 Profile 当前配置不自动刷新，由之后预览/订阅重新生成。

## 兼容性矩阵

| 能力 | subconverter | SubFusion |
|---|---|---|
| 路由核心 | 支持 | 支持 |
| 节点操作 | rename/emoji/include/exclude | 支持，全局应用，前缀最后 |
| 高级匹配 | GROUPID/INSERT/GROUP/TYPE/PORT/SERVER/script/!!PROVIDER | 前六种；script/!!PROVIDER 报错 |
| 组类型 | select/url-test/fallback/load-balance/relay/ssid/smart | 前四种；其余报错 |
| 规则集 | URL/伪规则/typed 前缀 | 支持；全部内联 |
| 条目级 `!!import:` | 支持 | 支持 |
| 整文件级联 | 不支持 | 支持 |
| 多 layer/zip | 不支持 | 支持 |
| 外部配置 INI | 支持 | 支持子集 |
| TOML 外部配置 | 支持 | 不支持 |
| Inja 模板 | 支持 | 不支持 |
| QuickJS 脚本 | 支持 | 不支持 |
| `[Profile]` | 支持 | 不支持；使用原生 profile |
| 多客户端 base | 支持 | 不支持 |
| URL API | 支持 | 不支持；使用新 API |

## 诊断

| 错误码 | 含义 |
|---|---|
| `INI001` | 引用的文件/URL/zip member 不存在 |
| `INI002` | 循环导入 |
| `INI003` | 深度/大小/条目数超限 |
| `INI004` | 越界路径、symlink 或 zip slip |
| `INI005` | 不支持的组类型 |
| `INI006` | 不支持的成员写法（script/!!PROVIDER/PCRE 构造） |
| `INI007` | 组或规则集语法错误 |
| `INI008` | 重复/冲突定义 |
| `INI009` | URL 拉取失败 |
| `INI010` | 正则非法 |
| `INI011` | 缺少 entrypoint |
| `INI012` | zip 内部路径非法 |
| `INI013` | 不支持的 section/key（warning） |
| `INI014` | 编码错误 |
| `INI015` | 兼容的历史组引用笔误（warning） |

错误阻断导入；警告允许导入但进入 ImportReport，并在 UI 展示。

## 不变量

- INI 不是运行时依赖；导入后只存在原生 routing。
- 条目级、整文件、多 layer、zip 与 YAML imports 产生一致的 routing 模型。
- 合并顺序确定；重复组/ruleset 的处理可预测。
- 节点操作全局应用；机场前缀最后。
- 所有规则最终内联；MATCH 唯一且最后。
- 重新导入整体替换，不静默保留手工修改。
- URL 入口 + URL 层可重新拉取同步；快照导入不可刷新并说明原因。

详细词法、合并算法与诊断见 [INI 解析与转换](../design/ini-parser.md)。
