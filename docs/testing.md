# 测试

## 目标与边界

测试验证四类契约：

1. 领域语义：源、节点、DNS 作用域、路由编译、INI 导入、合并、校验。
2. 运行时契约：HTTP API、OpenAPI、存储事务、当前配置替换、规则集确认、订阅/provider。
3. 部署契约：Go-only 运行时、静态目录、无 Node、mihomo/geodata、非 root。
4. 安全契约：认证/CSRF、token、SSRF、路径/zip、日志脱敏。

测试策略遵循单人项目的反过度工程原则：必要的层级保留，不堆叠重复门禁、多套流水线或覆盖率表演。

## 测试层级

| 层级 | 范围 | 是否必需 |
|---|---|---|
| 单元 | 纯函数、解析器、编译器、DNS 推导、INI Lexer/Resolver、存储事务、auth | 是 |
| 组件集成 | `app` 编排 + fake fetcher + 临时 SQLite；预览/刷新/订阅/规则集确认 | 是 |
| 契约 | OpenAPI 与 handler 由 Go 契约测试校验；TS 类型用 `pnpm --dir web check:api` 校验；配置文件 schema 与示例 | 是 |
| Golden | 合成源 + ACL4SSR INI → routing/最终 YAML/DNS 矩阵/诊断 | 是 |
| 端到端 | 真实 mihomo `-t`（`scripts/check.sh`）；真实 HTTP 链路用可选的 `scripts/e2e-smoke.sh`；Docker 镜像属发布验证 | 是 |
| UI | AntD 组件测试 + 静态约束检查（`scripts/check.sh`）；Playwright 冒烟独立运行 | 是 |
| 性能/安全扫描 | 关键路径延迟、依赖 CVE、镜像扫描 | 按发布需要 |

不建立多套并行 CI；以仓库脚本与 CI 工作流的 `verify` 门禁为唯一验证入口，发布工作流复用同一门禁。

## 环境与数据

- 单元/集成测试默认离线：使用 fake `Fetcher`、`httptest`、临时 SQLite，不访问公网。
- 真实 `mihomo -t` 测试使用固定二进制与预置 geodata；不依赖运行期下载。
- 合成 fixtures 放 `testdata/`；使用不同的假域名与假凭证，不提交真实订阅、token、节点域名或真实配置。
- 临时数据库、导出文件、脚本放 `mktemp -d` 或 `.tmp/`；测试结束清理。Docker 构建缓存按 [AGENTS.md](../AGENTS.md) 第 9 节管理。
- 不使用真实机场订阅作为 CI 依赖；真实配置验收由本地/人工完成。

## 基线命令

单一验证入口是 `bash scripts/check.sh`：按顺序执行下列步骤，逐项输出 PASS/FAIL/SKIP，任一步失败退出非 0。CI 的唯一验证工作流执行同一个脚本，发布工作流在构建前复用该验证，不另设并行门禁。

```text
gofmt -l .
go vet ./...
go test ./...
go test -race ./...

pnpm --dir web install --frozen-lockfile
pnpm --dir web typecheck
pnpm --dir web lint
pnpm --dir web test
pnpm --dir web build

node scripts/check-web-static.mjs web/src
bash scripts/mihomo-check.sh testdata/expected/inline.yaml
```

- `web/` 存在时执行安装、类型检查、lint、组件测试、构建与静态约束；安装失败时其余 web 步骤标记 SKIP，整体仍失败。
- mihomo 步骤需要可执行的校验二进制与预置 geodata：默认 `/tmp/mihomo` 与 `/tmp/mihomo-home`（含 `GeoSite.dat`、`geoip.metadb`），用 `MIHOMO_BIN`、`MIHOMO_HOME` 覆盖。`scripts/mihomo-check.sh` 只调用本地二进制，不联网下载 geodata；单个配置可用 `bash scripts/mihomo-check.sh [config.yaml]` 校验。
- Golden 更新必须显式设置 `UPDATE_GOLDEN=1` 并审查 diff；默认不允许自动接受快照。
- 测试失败不通过重试掩盖；flaky 测试必须修复或显式隔离并记录原因。
- 覆盖率不作为门禁；关键路径必须有测试，避免为数字补空测试。

Playwright e2e 不在 `scripts/check.sh` 中：`pnpm --dir web e2e` 是独立的 UI 冒烟，需要先 `pnpm exec playwright install chromium`；它用 `page.route` 提供管理 API 响应，不启动 Go 后端，因此不验证生成与订阅链路。

真实 HTTP 链路由可选入口 `bash scripts/e2e-smoke.sh` 覆盖，它同样不并入 `scripts/check.sh`：构建二进制、在随机回环端口启动临时 `subfusion serve`，用 curl 完成登录/CSRF→源→routing→profile→refresh→订阅→`mihomo -t`→provider→停用 profile 409 的完整链路。它需要 Go、curl、python3 与本地 mihomo 校验二进制、预置 geodata（默认 `/tmp/mihomo`、`/tmp/mihomo-home`，可用 `MIHOMO_BIN`、`MIHOMO_HOME` 覆盖），不访问外网，临时数据在 `mktemp -d` 中并由脚本清理。

## 领域测试矩阵

### mihomo 配置与源解析

- 单文档/重复 key/顶层非 mapping 的拒绝。
- 源只取 `proxies`/`dns`/`hosts`；其余段 ignored。
- `proxies` 缺失、provider-only、节点无 server 类型、未知字段保留。
- 源 DNS 显式字段推导；不补 mihomo 默认值；自身监听解引用；policy 前置条件。
- Base 与内置模板合并：mapping 递归、数组/标量覆盖、生成段注入、旧式大写键拒绝。
- 生成输出顶层顺序、block style、无旧式键、`mihomo -t` 通过。
- 错误场景：重复节点名、组环、规则目标缺失、sub-rule 环、listener 类型未知、DNS policy 非法。

### 链接解析

- VLESS（REALITY/ECH/XHTTP）、AnyTLS、VMess、Trojan、Hysteria2、TUIC 常用字段。
- SS SIP002 基础、SSR 基础；不新增字段。
- base64 订阅识别；无效链接、缺失必填字段、未知 scheme 的诊断。
- 链接解析结果保持原始 node mapping；不丢失未知字段。

### 节点管线

- 伪节点过滤；每源过滤；全局 include/exclude；remove_old_emoji；rename；emoji；前缀最后。
- 重名追加序号；指纹去重保留首个；base 静态节点独立区段。
- `dialer-proxy`、DNS `#组名` 引用重写；目标缺失失败并列清单。
- `!!GROUPID`/`!!INSERT`/`!!GROUP` 按 profile 源顺序；base 为 `-1`。

### DNS 作用域

- `proxy-server-nameserver` → 自身监听解引用 → `nameserver-policy` → `nameserver` 的优先级。
- 自身监听识别：回环/通配 + `dns.listen` 端口。
- hosts 别名 BFS；循环/冲突失败。
- 同域不同 resolver 冲突；精确域名 policy 生成；Base 中残留的受管 DNS 字段被剥离并告警。
- Base 结构化 API：GET 视图、PATCH 保留未知字段/其他段、null 删除、DNS/GeoIP 字段校验（含 `fallback-filter.geosite`）、422 `BASE_MANAGED_DNS`、Raw 保存拒绝、旧 Base 生成忽略。
- DNS 模型：domain 校验（version/唯一 id/name、group 引用与去重、角色、规则 kind/value/重复 key、source 语法）；SQLite 迁移/CURD；旧 Base 派生（模板默认与 legacy nameserver/default/fallback/direct/policy、稳定 source ID、警告）；PUT 保存模型+advanced（移除模型-owned、保留未知 DNS 字段/注释/其他段、null 删除、rule-set 校验、`DNS_MODEL_INVALID`/`BASE_INVALID`/`BASE_MANAGED_DNS` 与非变更保证）；模型存在时 Raw/Base 写模型-owned 返回 422 `BASE_DNS_MODEL_MANAGED`；模型编译（角色展开、空角色省略、domain/`+.`/`.`/geosite/rule-set key、规则与组内顺序、proxy-server 自动生成不被覆盖、mihomo -t）；CLI bundle `profile.dns`；真实本地 server 的 GET 派生 → PUT → Preview/订阅 → `mihomo -t` → Raw 422 → proxy-server 自动生成。
- 前置条件：`dns.enable`、`default-nameserver` 纯 IP、`proxy-server-nameserver` 非空、`respect-rules`。
- DNS 矩阵顺序稳定；源常规 DNS 不进入最终配置。

### 路由编译

- 组类型/选项合法性；成员 all/match/ref/literal/高级匹配。
- 空组回退 DIRECT；组环、目标缺失失败。
- provider 模式 `include-all-providers` + filter + proxies。
- 规则集内联、`GEOSITE/GEOIP/MATCH`、no-resolve、去重、MATCH 最后。
- base rules 在 routing 非 MATCH 后插入；`overwrite_original_rules` 生效。

### INI

- 单文件、条目级 `!!import:`、整文件 import、多 layer、zip、原生 YAML imports 五种形态。
- 组语法/time 解析/成员转换；`!!INSERT` 的 `insert_group_id`。
- ruleset URL/伪规则/clash-* 前缀/surge/quanx 基础转换。
- 合并：组覆盖保留位置；ruleset 去重；node_ops 追加；FINAL 最后覆盖。
- 错误：缺失引用、循环、越界、zip slip、PCRE 构造、unsupported type、非法正则。
- 重新导入 diff；整体替换提示手工修改丢失。
- 导入来源存储与旧 `tree` 推断；URL-only / URL+layers 同步、上传/zip/本地快照不可刷新；同步失败不改 routing；镜像/SSRF 设置按当前值生效；URL 凭据与 query token 不出现在展示/错误。
- 刷新完整遍历导入树：仅改子文件、`!!import:` 片段或 YAML imports 时重新拉取全部引用并产生 diff；无变化时仍返回完整 Tree；import 拉取请求（含镜像与重定向）携带 `Cache-Control: no-cache` 与 `Pragma: no-cache`。

### 存储与 API

- 发布事务：current_configs 与 provider_current 原子替换；失败保留旧配置。
- 订阅读取当前配置；无配置 503；provider 旧 generation 404。
- 规则集 pending/approve/reject 状态迁移；首次自动 approved。
- 源/路由删除被 profile 引用返回 409。
- 登录/退出/改密；CSRF；会话过期；登录限速。
- 全局 token 轮换使旧订阅/provider URL 失效。
- OpenAPI 与 handler/TS 类型一致；错误 envelope；ETag/304。
- 并发单飞：同一 profile 并发预览/刷新共享一次生成。

### UI

- AntD 组件渲染；页面路由；表单校验；错误/空态/加载态。
- 源测试、INI 导入向导、组编辑器、规则集 pending diff、Profile 预览、订阅复制。
- 路由同步 INI：可用性/禁用原因、加载、diff、手工修改警告、无变化“已重新遍历 N 个导入节点”文案、来源完整展示路径（入口 + URL 层）与层数量、账号/查询参数隐藏且不渲染假链接、不可刷新 URL 来源仍展示路径与真实原因、导入树统计与可展开层级、镜像缓存提示、确认替换、失败诊断、居中 Modal、窄屏隐藏完整 diff 与导入树明细、列表入口自动打开。
- 静态约束：无自研 CSS 文件/内联样式；无 ProComponents/Tailwind/拖拽库；CodeMirror 仅 YAML/JSON/diff。
- 窄屏隐藏复杂编辑器；订阅轻操作可用。
- Playwright 冒烟：登录 → 加源 → 导入 INI → 建 profile → 预览 → 复制订阅；用 `page.route` 模拟管理 API，不依赖 Go 后端。

### 部署与安全

- 运行镜像无 Node、包管理器、构建工具；Go 二进制 + `web/` + mihomo + geodata。
- Go `--web-dir` 静态目录 + SPA fallback；API/订阅优先。
- 非 root、根文件系统只读、`/data` 可写；healthz。
- SSRF：源/import URL 私网拒绝；路径穿越/symlink/zip slip 拒绝。
- 认证/CSRF/token 轮换；日志与错误不泄露 token、headers、堆栈。
- 依赖/镜像 CVE 与许可证检查；mihomo 校验和；geodata 预置。

## 验收基线

- 合成 VPN1/VPN2 + ACL4SSR INI：inline 与 provider 输出均通过 `mihomo -t`。
- DNS 矩阵：每个机场节点域名映射到自身有效 resolver；无串用；policy 前置满足。
- Profile DNS 模型：旧 Profile 派生只读；保存后 `source=model`；生成的 `nameserver`/`fallback`/`default-nameserver`/`direct-nameserver`/`nameserver-policy` 来自模型，`proxy-server-*` 仍来自源推导；模型保存不改变已发布配置，后续预览/刷新通过 `mihomo -t`。
- INI 五种输入形态均可导入；重新导入有 diff；错误场景有稳定诊断。
- URL 导入可同步：刷新重新遍历整棵导入树（入口、整文件 import、`!!import:` 片段、YAML imports），仅修改子文件也产生 diff；确认整体替换、再次刷新无变化；上游失败或 INI 非法不改变 routing。
- 订阅请求超时/失败时返回当前配置 + stale；无当前配置 503。
- 规则集 pending 不进入生成；批准后下一次生成生效。
- provider 与主配置同 generation；旧 URL 404。
- UI 无自研 CSS/主题/布局；CodeMirror 仅用于 YAML/diff；移动端隐藏复杂编辑器。
- 运行镜像内无 Node；Go serve 静态目录；`mihomo -t`、healthz、认证、订阅、provider 冒烟通过。

## 不做什么

- 不追求覆盖率数字或无意义断言。
- 不用随机重跑、放宽超时或跳过测试掩盖 flaky。
- 不把真实机场订阅、token、真实域名作为 CI 依赖或提交内容。
- 不建立多套并行 CI/门禁；不自动更新 golden。
- 不为测试引入长期维护的额外服务、数据库或代理。
