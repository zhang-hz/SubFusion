# SubFusion 软件概念

## 定位

SubFusion 把多个机场的完整 mihomo 配置与用户自己的路由规则融合为一份可直接加载的 mihomo YAML。

它解决的不是"节点导出"，而是三个同时成立的约束：

- **DNS 作用域**：每个机场配置携带自己的节点域名解析器；融合后，每个机场的节点域名必须继续由该机场自己的解析器解析。
- **规则权威**：策略组与规则由用户的路由配置定义；机场配置只提供节点及其 DNS 上下文，不把机场自带的组和规则混入最终路由。
- **配置有效**：输出必须能通过 mihomo 的配置解析与语义校验；无效配置不进入可服务状态。

因此，SubFusion 的核心是"节点 + DNS 作用域 + 用户路由"的语义融合，而不是文本拼接或节点列表合并。

## 确定性保证

| 保证 | 含义 |
|---|---|
| 有效性门 | 一次生成只有在内部语义校验与 `mihomo -t` 都通过后，才替换当前配置。校验失败时，已有当前配置继续服务；没有当前配置时返回 503。 |
| DNS 作用域 | 每个源节点的域名解析安排由该源的有效解析器推导，并写入 `proxy-server-nameserver-policy`。同一域名被不同源映射到不同解析器时，生成失败并列出冲突。 |
| 节点保真 | 节点映射原样保留；前缀、伪节点过滤、去重、引用重写是仅有的字段级变换。未知字段与新协议字段不会被丢弃。 |
| 规则权威 | 顶层策略组与规则只来自用户的 routing；机场配置的 `proxy-groups`、`rules`、`rule-providers` 等不参与最终路由。 |
| 单当前配置 | 每个 profile 只保留一份当前配置。新配置校验通过后原子替换；不保留历史版本，不提供回滚列表。 |
| 规则集确认 | 规则集内容分为"已确认"与"待确认"；生成只使用已确认内容。规则集内容变化进入待确认状态，由 UI 展示 diff 并批准或拒绝。 |
| 刷新语义 | 订阅请求触发上游实时拉取；拉取失败、超时或校验失败时继续使用当前配置。系统不运行后台定时任务。 |
| Provider 一致性 | provider 内容与主配置共享同一个 generation id；只保留当前 generation，旧 generation 的 URL 返回 404。 |
| 输出确定性 | 给定相同的源内容、路由、主配置与规则集快照，生成结果的章节顺序、节点顺序、域名顺序、组顺序与规则顺序稳定，便于 diff 与复核；provider 模式仅 generation 标识及其派生的 provider URL 变化。 |

DNS 作用域保证有明确边界：mihomo 的节点解析器是全局单例，只有 `proxy-server-nameserver-policy` 能按域名分流。若两个源对同一节点域名要求不同解析器，单份 mihomo 配置无法同时满足，系统只能失败并暴露冲突，不能静默选择其中一个。

系统面向 mihomo ≥ v1.19.20；校验使用 v1.19.34 二进制。低于该版本无法使用 `proxy-server-nameserver-policy`，不满足 DNS 作用域保证。

## 范围边界

SubFusion 的系统范围包括：

- 机场源管理：完整 mihomo YAML、现代分享链接订阅、每源请求头与过滤。
- 路由管理：ACL4SSR/subconverter INI 导入、原生 routing 编辑、规则集确认。
- Profile 管理：源子集与顺序、routing、主配置、内联/provider 输出模式。
- 配置生成：节点管线、DNS 作用域、路由编译、合并、校验、发布。
- 订阅服务：全局 token、按 profile 的订阅 URL、provider 端点。
- 单管理员 Web UI：Ant Design 组件、表单优先、CodeMirror 仅用于 YAML/diff。

以下内容不在系统范围：

- 多客户端输出（sing-box、Surge、Loon、Quantumult 等）。
- 为 SS/SSR 等旧协议新增字段或传输能力；旧协议只保留基础链接解析与节点透传。
- 路由规则生成 rule-providers；规则全部内联。
- 配置版本历史、回滚、provider 历史版本。
- 后台定时刷新、任务队列、告警平台。
- 多用户、TOTP、角色权限。
- 地理数据（geodata）的下载、同步与生命周期管理。
- subconverter 的 Inja 模板、QuickJS 脚本、TOML 外部配置、`[Profile]` 请求包、gist、managed-config、cron。
- subconverter 的 `/sub` URL API 兼容层。
- TLS/JA3/HTTP2 指纹对齐；抓取只对齐 HTTP 请求头集合与值。
- Tailscale/ZeroTier 分享链接解析；两者仅作为 YAML 节点导入。
- 备份、迁移、GitOps、配置包导出；这些由外部运维承担。

## 核心术语

| 术语 | 定义 |
|---|---|
| 源 / Source | 一个机场配置或链接订阅，带名称、位置、请求头、节点前缀、过滤规则与 DNS 上下文。 |
| 节点 / Node | 源 `proxies` 序列中的一项；保留原始映射，经前缀、过滤、去重与引用重写后进入节点池。 |
| 路由 / Routing | SubFusion 原生 YAML 中间模型：节点操作、编译选项、策略组、规则集、显式规则。 |
| 主配置 / Base | 提供常规 DNS、TUN、sniffer、general、hosts 等非机场贡献段的 mihomo 配置；由内置模板与 profile 覆盖合并而成。 |
| Profile | 一次输出配置的完整定义：有序源子集、routing、base、输出模式、provider 选项。 |
| 当前配置 / CurrentConfig | 每个 profile 唯一可服务的已校验配置及元数据。 |
| Generation | 当前配置及其 provider 内容的不可变标识；主配置中的 provider URL 携带该标识。 |
| 规则集快照 / RulesetSnapshot | 某个规则集 URL 的已确认内容与 hash，以及待确认内容与 hash。 |
| 解析器 / Resolver | 某个源用于解析其节点域名的 DNS 服务器集合，可能来自 `proxy-server-nameserver`、自身 DNS 监听解引用、`nameserver-policy` 或 `nameserver`。 |
| DNS 作用域 | "源节点域名 → 源解析器"的映射，落地为 `proxy-server-nameserver-policy` 条目。 |
| 导入树 / ImportTree | INI 导入时文件、URL、片段与展开条目的层级关系，以及每层的内容 hash 与诊断。 |
| 订阅 token | 实例级单 token；订阅与 provider URL 通过查询参数携带，轮换后所有旧 URL 失效。 |
| 诊断 / Diagnostic | 带严重级别、错误码、来源、位置与修复提示的校验/导入/生成消息。 |

## 使用模型

1. **添加源**：录入机场 YAML URL 或链接订阅；配置前缀、include/exclude、伪节点规则、hosts 策略与请求头。系统测试拉取并展示节点统计、解析器推导、ignored sections 与告警。
2. **建立路由**：导入 ACL4SSR/subconverter INI，或直接维护原生 routing。URL 导入保存可刷新的来源，可随时重新拉取、查看 diff 并确认整体替换；上传/zip/粘贴/本地导入是快照，重新导入同样先 diff 再整体替换。
3. **创建 Profile**：选择有序源子集、routing、base、输出模式；预览生成结果、校验报告与 DNS 矩阵。
4. **发布与订阅**：刷新生成当前配置；客户端通过 `/sub/{profileId}.yaml?token=...` 拉取。provider 模式额外提供当前 generation 的 provider 内容。
5. **持续维护**：源内容在订阅请求时实时拉取；规则集内容变化进入待确认；当前配置在校验通过后原子替换，失败时保持原状。

## 信任与运行边界

- 系统运行在公网，前置反向代理负责 TLS 与访问控制；Go 服务默认只监听回环地址。
- 单管理员通过会话登录 Web UI；订阅与 provider 端点使用实例级 token，不使用管理员会话。
- 机场源、规则集 URL 与导入文件都是外部不可信输入；系统对 URL、路径、压缩包与外部命令执行做边界校验。
- SQLite 明文保存业务数据是已接受的部署约束；密钥、token 与订阅凭证不得进入日志、文档或代码。
- 系统不假设内网安全，不以"URL 只有持有者知道"作为安全边界。

## 成功判据

- 内联与 provider 两种输出都能通过 `mihomo -t`，且 DNS 作用域矩阵与源解析器一致。
- 同一域名在不同源上要求不同解析器时，系统明确失败，不产生静默错误配置。
- INI 的条目级片段、整文件级联、多 layer、zip 导入产生一致的 routing 模型；重新导入可 diff，URL 来源可同步且失败不改动当前 routing。
- 源/规则集拉取失败时，当前配置继续服务；无当前配置时返回可诊断的 503。
- Web UI 只使用 Ant Design 组件与官方图标，CodeMirror 仅用于 YAML/JSON 与 diff；运行时不依赖 Node.js。
