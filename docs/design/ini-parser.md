# INI 解析与转换

## 范围

本设计把 ACL4SSR/subconverter INI 转换为 SubFusion 原生 routing。

- 输入：INI 文本、片段、zip、URL、多 layer。
- 输出：`domain.Routing` 与 `ImportReport`。
- 不执行：Inja、QuickJS、TOML、`[Profile]`、多客户端 base、managed-config。

INI 只在导入期存在；转换结果保存为原生 routing，生成与订阅不再读取 INI。

## 输入模型

```go
type ImportRequest struct {
    Entry      string                 // 入口文件名或 URL
    Layers     []Layer                // 有序层；每层是完整 INI
    Files      map[string][]byte      // 上传/zip 解出的虚拟文件
    URLs       []string               // 远程层；无 Entry 且无 Layers 时第一项是入口
    ImportRoot string                 // 本地导入根目录
}

type Layer struct {
    Name    string
    Content []byte
    BaseURL string // URL 层用于相对解析；本地层为空
}
```

- `Entry` 为空时，入口取 `Layers[0]`；没有 `Layers` 时取 `URLs[0]`。
- 纯 URL 导入只有一个 URL 时，该 URL 即入口；多个 URL 时第一个为入口，其余按列表顺序作为入口之前的层。每个 URL 只拉取一次，入口不重复作为层出现。
- 纯 URL 导入不需要 `ImportRoot`：URL 内的相对引用按 URL 所在目录解析，URL 拉取受 SSRF 校验。
- `Files` 是虚拟文件系统；zip 解压后填入。
- 本地引用必须落在 `ImportRoot` 内；URL 引用必须通过 SSRF 校验。
- 同一请求的层按数组顺序合并；后者覆盖前者。

## 词法

### 行与编码

- UTF-8；允许 BOM；允许 CRLF/LF；允许末行无换行。
- 不支持行继续；反斜杠不转义换行。
- 空行与注释行忽略。

### 注释

行的第一个非空白字符为 `;`、`#` 或 `//` 时是注释。

不剥行内注释：URL fragment、规则参数或值中的 `#` 保留原样。

### Section

```ini
[section-name]
```

- section 名大小写不敏感；保留原始文本用于诊断。
- 进入 section 前的 key 属于隐式空 section；只允许出现在片段模式。

### Key/Value

```ini
key=value
```

- 第一个 `=` 前为 key，之后为 value。
- key 去除首尾空白；value 去除首尾空白，不做引号解码。
- 同一 key 可重复；保存顺序，不压成 map。
- 空 key 或空 value 保留并在语义阶段处理。

### 片段模式

片段文件（`!!import:` 的目标）没有 section 与 key：

```text
Group`select`.*`[]DIRECT
Group2`url-test`.*`https://example.com`300,,50
```

- 每行去注释/空行后作为一条 item。
- 片段内可以再次出现 `!!import:`。
- 片段模式与文档模式的判定由导入上下文决定：`!!import:` 目标按片段读取；整文件 import/entry 按文档读取。

### 文档模式

完整 INI 必须使用 section + key/value；裸行在文档模式下报错（`INI007`），除非该行是 `!!import:` 指令。

## 导入解析

### 引用类型

| 引用 | 形态 |
|---|---|
| 条目级片段 | `custom_proxy_group=!!import:snippets/groups.txt` |
| 整文件 | `[custom] import=./fragments/base.ini` |
| 原生 YAML imports | routing 的 `imports:` 引用 `.ini`/`.yaml` |
| zip member | `entry`/引用指向 zip 内的相对路径 |

### 解析算法

```text
resolve(entry, base):
  read entry (local/root, URL, zip member)
  parse document/fragment depending on caller
  for each item:
    if value starts with "!!import:":
      ref = resolve_reference(value, base)
      items = resolve_fragment(ref)
      splice items at current position
    if key is import/include/imports:
      for each ref:
        doc = resolve_document(ref)
        merge doc as earlier layer
  return resolved document + import tree
```

- 条目级 `!!import:` 适用于 `custom_proxy_group`、`ruleset`、`rename`、`emoji`、`include_remarks`、`exclude_remarks`。
- 整文件 import 只允许在 `[custom]`；被导入文件是完整 INI。
- 导入顺序：整文件 import 先作为更早层；当前文件条目在其后；同一文件内按出现顺序。
- 多 layer 等价于在入口文件之前叠加层；后者覆盖前者。

### 引用解析

| 引用形式 | 解析 |
|---|---|
| `http://` / `https://` | URL；相对 URL 按包含 URL 的目录解析 |
| 其他带 `/` 或 `.` 的路径 | 相对包含文件目录；必须落在 `import_root` |
| 无路径分隔符 | 当前目录/虚拟根下查找 |

- 本地路径规范化后必须仍在 `import_root` 内；禁止 `..` 逃逸、绝对路径逃逸、symlink 逃逸。
- zip 内路径必须规范化且不越出 bundle 根；禁止 zip slip。
- URL 默认拒绝私网/回环/链路本地地址；受 `allow_private_sources` 控制。
- 配置 `github_mirror_prefix` 且 host 命中 `github_mirror_targets` 时，GitHub 文件 URL 的实际请求为「前缀 + 原始 URL」，SSRF 校验作用于实际 mirror 主机；引用 canonical key、ImportTree 与诊断仍使用原始 URL，镜像失败不静默回退直连。
- 每次 `Preview`（导入预览或 `POST /api/routings/:id/refresh` 同步）都从入口完整遍历一次导入树，不复用上次的树或正文缓存：整文件 `import`/`include`/`imports`、条目级 `!!import:` 片段与原生 YAML `imports` 递归重新拉取；只修改子文件或片段也会得到新 hash 与 diff。
- 所有 URL 拉取请求带 `Cache-Control: no-cache` 与 `Pragma: no-cache`，HTTP transport 禁用 keep-alive；镜像请求同样携带这些头。镜像或上游 CDN 仍可能缓存旧正文，同步 Modal 在启用镜像时提示该风险；导入不保存跨请求正文缓存，也不改变源与规则集的 ETag/Last-Modified 条件缓存语义。
- ImportTree、诊断与错误信息中的 URL 只展示 scheme/host/path 的安全形式，不包含 userinfo、query 与 fragment；完整 URL 只用于拉取、去重与循环检测，URL 中的访问 token 不进入日志或响应展示。
- 资源上限：深度 8、单文件 5MiB、单次总 20MiB、条目 10,000；超限报 `INI003`。
- 循环检测按规范化路径/URL 的 canonical key；循环报 `INI002`。

### ImportTree

```go
type ImportNode struct {
    Ref      string
    Kind     string // entry/layer/fragment/document
    Source   string // file/url/zip
    Hash     string
    Children []ImportNode
    Items    int
    Warnings []Diagnostic
}

type ImportReport struct {
    Tree        ImportNode
    Groups      int
    Rulesets    int
    Rules       int
    Duplicates  []Duplicate
    Unsupported []Diagnostic
    Diagnostics []Diagnostic
}
```

- Tree 保留层/引用/展开条目数，用于 UI 展示与复核；同步响应中的 Tree 是本次重新遍历的结果。
- Hash 是引用内容的 SHA-256；用于 UI 复核各引用正文是否变化。导入不按 hash 跳过拉取，同步刷新始终重新拉取全部引用。

## 支持的键

| Section / Key | 处理 |
|---|---|
| `[custom] custom_proxy_group` | 多值；转 groups |
| `[custom] ruleset` / `surge_ruleset` | 多值；转 rulesets |
| `[custom] enable_rule_generator` | compile_options.enable_rules |
| `[custom] overwrite_original_rules` | compile_options.overwrite_base_rules |
| `[custom] import` / `include` / `imports` | 整文件级联 |
| `[custom] rename` | node_ops.rename |
| `[custom] emoji` | node_ops.emoji.rules |
| `[custom] add_emoji` / `remove_old_emoji` | node_ops.emoji |
| `[custom] include_remarks` / `exclude_remarks` | node_ops.include/exclude |
| `[custom] clash_rule_base` | 忽略 + warning |
| `[proxy_groups] custom_proxy_group` | pref 风格合并 |
| `[rulesets] enabled` / `ruleset` / `overwrite_original_rules` | pref 风格合并 |
| `[node_pref] rename_node` | node_ops.rename |
| `[emojis] add_emoji` / `remove_old_emoji` / `rule` | node_ops.emoji |
| `[Profile]` / `[template]` / `[common]` / `[server]` | 忽略 + warning |
| 未知 key | warning；不失败 |

## 组语法

```text
Name`type`member1`member2`...`[url]`[times]
```

- 反引号分隔；至少三段。
- 类型：`select`、`url-test`、`fallback`、`load-balance`。
- `url-test`/`fallback`/`load-balance` 至少五段；倒数第二段为 URL，最后一段为 `interval,timeout,tolerance`。
- 其他类型报 `INI005`。

### times

```text
300
300,5
300,,50
300,5,50
```

- 第 1 段 interval（秒，必填 > 0）。
- 第 2 段 timeout（秒，可空）。
- 第 3 段 tolerance（毫秒，可空）；仅 url-test 使用。
- 空段为 0。
- 非数字报 `INI007`。

### 成员

| 写法 | 转换 |
|---|---|
| `[]NAME` | `{ref: NAME}` |
| `.[]NAME` | ACL4SSR 历史笔误兼容：`{ref: NAME}`，并报 `INI015` warning |
| `.*` | `{match: ".*"}` |
| 正则 | `{match: 正则}` |
| `!!GROUPID=...` | `{group_id: ...}` |
| `!!INSERT=...` | `{insert_group_id: ...}`（编译器按负向语义处理） |
| `!!GROUP=...` | `{source_group: ...}` |
| `!!TYPE=...` | `{node_type: ...}` |
| `!!PORT=...` | `{port: ...}` |
| `!!SERVER=...` | `{server: ...}` |

`script:` 与 `!!PROVIDER=` 报 `INI006`。

`.[]NAME` 兼容只针对前导 `.` 的历史笔误：去掉该 `.` 后按 `[]NAME` 处理并报 `INI015` warning；其他非法正则与成员写法仍按 `INI010`/`INI006` 阻断。

### 高级匹配范围

- `!!GROUPID` / `!!INSERT` 接受 `N`、`N-M`、`!N`、逗号分隔组合；按 profile 源选择顺序编号，base 静态节点为 `-1`。
- `!!GROUP` 的值为对源名称的 RE2 搜索。
- `!!TYPE` 使用大写节点类型；`!!PORT` 支持端口/区间；`!!SERVER` 为 RE2 搜索。
- 正则统一 RE2；PCRE 独有构造报 `INI006`。

## 规则集语法

```text
Group,https://example.com/rules.list
Group,https://example.com/rules.list,86400
Group,[]GEOSITE,openai
Group,[]GEOIP,CN
Group,[]FINAL
Group,clash-domain:https://example.com/domain.yaml
```

- 第一个逗号前是目标组。
- `[]` 开头是伪规则；`[]GEOSITE`、`[]GEOIP`、`[]FINAL` 直接映射。
- 其余是 URL；最后一个逗号后的数字是 interval 元数据。
- 类型前缀 `clash-domain:`、`clash-ipcidr:`、`clash-classic:` 进入对应解析格式。
- `surge:`/`quanx:` 做基础规则转换；无法转换的类型报错。

### 规则集内容

- 以 `payload:` 开头按 YAML 列表解析。
- 否则按行解析：`TYPE,value[,no-resolve]`；忽略注释/空行；容忍 CRLF/无尾换行。
- 每条规则追加目标组；`no-resolve` 保留。
- 不支持的规则类型报错并给出文件/行号。
- 内容最终全部内联到 `rules`；interval 不用于调度。

### FINAL

- `[]FINAL` 转成 `MATCH,group`。
- 同一次导入中多个 FINAL：后者覆盖前者并记录 warning；最终 MATCH 唯一且最后。

## 节点操作

| INI | Routing |
|---|---|
| `include_remarks` | `node_ops.include` |
| `exclude_remarks` | `node_ops.exclude` |
| `rename=match@replace` | `node_ops.rename`（首个 `@` 分割） |
| `emoji=match,emoji` | `node_ops.emoji.rules`（首个 `,` 分割） |
| `add_emoji` / `remove_old_emoji` | `node_ops.emoji.add/remove_old` |

- 节点操作全局作用于 profile 选中的全部源。
- 顺序由融合流水线固定；机场前缀最后。
- 正则使用 RE2；非法正则报 `INI010`。

## 合并语义

层从左到右合并：

| 数据 | 规则 |
|---|---|
| compile_options 标量 | 最后定义者生效 |
| groups | 按 name 覆盖；保留原位置；新组追加；同层重复后者生效并 warning |
| rulesets | 按 `(group, 规范化 target)` 去重；保留首次位置 |
| node_ops.include/exclude | 追加 |
| node_ops.rename/emoji | 追加；按顺序应用 |
| FINAL | 最后定义者覆盖；warning |
| import 树 | 条目级展开发生在解析阶段；展开条目参与合并 |

- 组名重复但类型/成员不同：后层覆盖，记录 warning。
- 规则集同 URL 不同 group：保留两条，目标不同。
- 规则集同 URL 同 group：保留首次，记录重复。

## 转换到 Routing

```go
type Converter struct{}

func (c Converter) Convert(doc Resolved) (domain.Routing, domain.ImportReport, error)
```

映射：

```text
INI sections
  → 有序 groups/rulesets/node_ops/compile_options
  → domain.Routing
```

- `custom_proxy_group` → `groups[]`。
- `ruleset` → `rulesets[]`。
- `[]GEOSITE/GEOIP` → `rulesets[]` 伪规则。
- `[]FINAL` → `rules[]` 的 `MATCH`。
- `enable_rule_generator` → `compile_options.enable_rules`。
- `overwrite_original_rules` → `compile_options.overwrite_base_rules`。
- `rename/emoji/include/exclude` → `node_ops`。
- `clash_rule_base` 忽略；base 由 profile 提供。

转换后 routing 必须通过原生 routing 校验：组名唯一、成员可解析、规则目标存在、MATCH 唯一最后。

## 重新导入与来源同步

- 导入提交保存原生 routing 与 `import_meta`（`tree`、`report`、`source`）；不保存 INI 为运行时依赖。
- URL 入口 + URL 层（含 URL-only 的入口提升）是可刷新来源；上传文件、zip、内联层、本地路径与 `import_root` 是快照并记录原因，元数据不保存正文。旧 `import_meta` 只有 `tree` 时，从 URL 根节点与 URL 层子节点恢复来源；非 URL 入口/层或已脱敏的 URL 凭据不可刷新。
- 同步/刷新重新拉取来源并复用同一套解析器，生成新 routing 预览；与当前 routing 做模型级 diff，兼容告警（如 `INI015`）完整保留。
- 同步只产生预览；不可刷新返回 `ROUTING_NOT_REFRESHABLE`，上游/解析失败返回真实诊断且不产生可提交预览。
- 确认后整体替换模型与来源，提示手工修改会丢失；替换后 Profile 当前配置不自动刷新，由之后预览/订阅重新生成。

## 诊断

| 错误码 | 含义 |
|---|---|
| `INI001` | 引用不存在 |
| `INI002` | 循环导入 |
| `INI003` | 深度/大小/条目数超限 |
| `INI004` | 越界路径/symlink/zip slip |
| `INI005` | 不支持的组类型 |
| `INI006` | 不支持的成员写法/PCRE 构造 |
| `INI007` | 组/规则集/文档语法错误 |
| `INI008` | 重复/冲突定义 |
| `INI009` | URL 拉取失败 |
| `INI010` | 非法正则 |
| `INI011` | 缺少 entrypoint |
| `INI012` | zip 内部路径非法 |
| `INI013` | 不支持的 section/key（warning） |
| `INI014` | 编码错误 |
| `INI015` | 兼容的历史组引用笔误（warning） |

`Diagnostic` 带来源文件/URL、行号、section、item 与 hint。

## 示例

### 条目级片段

```ini
[custom]
custom_proxy_group=!!import:snippets/groups.txt
ruleset=!!import:snippets/rulesets.txt
```

`groups.txt`：

```text
🚀 大流量`select`.*
🇭🇰 香港节点`url-test`(港|HK|Hong Kong)`https://cp.cloudflare.com/generate_204`300,,50
```

### 整文件级联

```ini
[custom]
import=./base.ini
import=./overrides.ini
enable_rule_generator=true
overwrite_original_rules=true
```

### 多 layer

```yaml
layers:
  - name: base
    content: |
      [custom]
      custom_proxy_group=...
  - name: override
    content: |
      [custom]
      custom_proxy_group=...
```

第二层同名组覆盖第一层。

## 不变量

- 输出 routing 不引用 INI 文件。
- 条目级、整文件、多 layer、zip、YAML imports 产生一致的模型。
- 合并顺序确定；重复处理可预测。
- 所有规则最终内联；MATCH 唯一且最后。
- 导入失败不改变当前 routing。
- URL 来源可重新拉取同步；快照不可刷新且原因可诊断；保存的 URL 凭据与 token 不进入展示、日志或错误。
- 路径/URL/zip 访问受 import_root、SSRF 与大小限制约束。
