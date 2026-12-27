# SubFusion 全量团队开发计划

> 本文件是执行计划，不是知识型架构文档。设计契约以 `docs/concept.md`、`docs/architecture/`、`docs/design/`、`docs/testing.md`、`docs/release.md` 为准。

## 1. 交付目标

交付一个可自托管的 mihomo 配置融合服务：

- Go 单二进制运行时；独立 AntD SPA 静态目录；无 Node 运行时。
- 多机场完整 YAML/现代链接源；ACL4SSR/subconverter INI 导入；原生 routing。
- 每机场节点域名 DNS 作用域；规则全部内联；inline/provider 两种输出。
- 公网单管理员、SQLite、全局订阅 token、只保留当前配置。
- 通过内部校验与 `mihomo -t` 才发布；失败保留当前配置。
- Docker 镜像、静态产物、mihomo/geodata、校验和与发布文档。

完成定义：

- `docs/testing.md` 的验收基线全部通过。
- `docs/release.md` 的发布检查清单全部通过。
- 无自研 UI CSS/主题/布局；运行镜像无 Node；无未处理的关键安全/正确性缺陷。
- 文档与实现一致；OpenAPI、配置 schema、诊断码无漂移。

## 2. 团队角色

角色描述职责边界，不要求固定人数；单人执行时按关键路径串行并合并角色，不为了"团队感"拆出多余服务或流程。

| 角色 | 职责 | 主要产出 |
|---|---|---|
| Lead / Integrator | 契约、集成、评审、发布、跨包决策 | 接口冻结、集成分支、发布产物 |
| Core A：源与节点 | mihomo 源解析、抓取指纹、链接解析、节点管线 | `source`、`links`、`nodes`、源测试 |
| Core B：DNS/路由/融合 | DNS 作用域、routing 编译、INI 导入、融合、校验 | `dnsfusion`、`routing`、`legacyini`、`fusion`、`validate` |
| Platform | 配置、存储、鉴权、app 编排、HTTP/OpenAPI、CLI、订阅/provider | `config`、`store`、`auth`、`app`、`server`、`cli` |
| Frontend | AntD SPA、页面、状态、静态构建 | `web/`、页面与 Playwright 冒烟 |
| QA / Release | 测试骨架、golden、mihomo harness、Docker/CI、发布验证 | `testdata/`、测试脚本、镜像与发布检查 |

建议评审关系：

- Core A/B 的跨包变更由 Lead 评审。
- Platform 的 API/鉴权/事务变更由 Lead + Core B 评审。
- Frontend 的 UI 结构由 Lead 评审，安全/API 由 Platform 评审。
- 发布由 Lead + QA 共同确认。

## 3. 工作分解

### WS0 基础与契约

**Owner**：Lead + Platform  
**依赖**：无

- Go module、目录骨架、版本注入、启动配置。
- `domain` 纯类型：Source、Node、Routing、Profile、CurrentConfig、Generation、RulesetSnapshot、ResolverScope、Diagnostic。
- 诊断码命名空间与错误 envelope。
- SQLite 迁移骨架、settings/admin/sessions 表。
- 静态目录服务 + SPA fallback 骨架；API 路由优先级。
- CI 单工作流骨架；测试 fixture 约定；fake Fetcher/Validator。
- 合成 VPN1/VPN2、ACL4SSR INI、简单 native routing fixtures。
- Web 构建骨架：AntD 壳、无自研 CSS、静态产物路径。

**退出标准**：`go test ./...`、`go vet`、前端 build 通过；Go 能 serve 静态目录；镜像骨架无 Node。

### WS1 mihomo 配置解析、源抓取、链接解析

**Owner**：Core A  
**依赖**：WS0

- `mihomo-config` 解析：源只取 `proxies`/`dns`/`hosts`；ignored sections；未知字段保留。
- HTTP fetcher：Clash Verge Rev 稳定版 HTTP 头、每源 headers、条件请求、超时/大小/重定向。
- SSRF 防护、URL/本地内容边界、base64 链接识别。
- LinkParser 注册表：VLESS（REALITY/ECH/XHTTP）、AnyTLS、VMess、Trojan、Hysteria2、TUIC；SS/SSR 基础。
- Source test：节点统计、域名、resolver 推导链、hosts、ignored、诊断。
- 源缓存/拉取失败语义。

**退出标准**：合成源与链接 fixtures 解析稳定；错误可诊断；源测试输出与文档契约一致。

### WS2 节点管线

**Owner**：Core A  
**依赖**：WS1

- 伪节点过滤、每源 include/exclude、全局 include/exclude。
- remove_old_emoji、rename、emoji、机场前缀最后。
- 重名处理、指纹去重、base 静态节点独立区段。
- `dialer-proxy` 与 DNS `#组名` 引用重写；目标缺失失败。
- `!!GROUPID`/`!!INSERT`/`!!GROUP`/`!!TYPE`/`!!PORT`/`!!SERVER` 匹配输入。

**退出标准**：顺序/前缀/引用/去重测试通过；与 INI 节点操作契约一致。

### WS3 DNS 作用域

**Owner**：Core B  
**依赖**：WS1

- 源解析器推导：`proxy-server-nameserver` → 自身监听解引用 → `nameserver-policy` → `nameserver`。
- hosts 别名 BFS；自身监听识别；无专用 resolver 告警。
- 生成 `proxy-server-nameserver`/`proxy-server-nameserver-policy`；精确域名；冲突失败；Base 不可覆盖自动生成 policy。
- 前置条件：dns enable、default-nameserver 纯 IP、respect-rules。
- DNS 矩阵；常规 DNS 来自 Base；源常规 DNS 忽略。

**退出标准**：VPN1/VPN2 形状下每机场域名走自身 resolver；冲突负例失败；矩阵稳定。

### WS4 Routing 编译器

**Owner**：Core B  
**依赖**：WS0、WS2（节点池输入）

- 原生 routing schema/校验。
- 组展开：all/match/ref/literal/高级匹配；空组 DIRECT；组 DAG。
- inline/provider 两种组输出；provider filter/include-all。
- 规则集内联、伪规则、显式规则、base rules 插入、去重、MATCH 最后。
- 目标校验、规则类型诊断。

**退出标准**：组/规则 golden 通过；provider 模式组编译通过；非法引用失败。

### WS5 INI 导入

**Owner**：Core B  
**依赖**：WS4（routing 模型）

- Lexer：section/key/重复 key/注释/CRLF/BOM。
- ImportResolver：条目级 `!!import`、整文件 import、多 layer、zip、YAML imports；安全边界/循环/深度/大小。
- Converter：组、规则集、node_ops、compile_options；`insert_group_id`。
- 合并语义：组覆盖保留位置、ruleset 去重、node_ops 追加、FINAL 最后。
- ImportTree/ImportReport/诊断码；重新导入 diff。
- CLI `import-ini`；API 预览/提交支持。

**退出标准**：ACL4SSR_Online_Full_DIY.ini 导入无丢失；五种输入形态通过；错误矩阵通过。

### WS6 融合、校验、发布

**Owner**：Core B + QA  
**依赖**：WS2/WS3/WS4；WS5 提供 INI 输入后接入

- Base 合并：内置模板、profile 覆盖、生成段注入、旧式键拒绝。
- YAML 序列化：稳定顺序、block style、无注释/锚点、类型保持。
- 内部校验：结构/引用/DNS/规则/组/provider/listener/tunnel。
- mihomo runner：版本检查、`-t`、geodata、超时、stderr 诊断、provider 合成校验。
- 当前配置发布事务；provider 当前 generation；失败保留当前配置。
- 规则集 approved/pending 与首次确认。

**退出标准**：inline/provider 均通过 `mihomo -t`；校验失败不替换当前；规则集 pending 不进入生成。

### WS7 Platform：存储、鉴权、API、CLI

**Owner**：Platform  
**依赖**：WS0（可提前）、WS6（预览/刷新/订阅）

- SQLite schema/迁移、事务、内容存储、缓存。
- Auth：Argon2id、会话、CSRF、登录限速、改密失效。
- App 编排：source/routing/profile CRUD、preview、refresh、subscription、provider、ruleset approve/reject。
- HTTP API/OpenAPI/TS 类型；错误 envelope；ETag/stale。
- 订阅 `/sub/{profileId}.yaml?token=...`；provider `/p/{profileId}/{generationId}/{sourceId}.yaml?token=...`。
- CLI：serve/build/validate/import-ini/admin/token rotate。
- 单飞、并发、删除引用 409、无当前 503。

**退出标准**：HTTP 集成测试、认证/CSRF、订阅/provider、规则集 pending、atomic 替换通过。

### WS8 Web UI

**Owner**：Frontend  
**依赖**：WS7 OpenAPI/API；WS0 AntD 壳

- AntD 壳：Layout/Sider/Menu/Header/Profile Select/Theme Switch。
- 轻概览 4 卡；源管理；路由编辑器/组试算/规则集 pending diff；INI 导入向导。
- Profile：源子集/顺序、routing、base 表单/YAML、output、subscription。
- 预览：Config/Diff/诊断/DNS 矩阵/引用/Providers。
- 订阅：URL/QR/复制/刷新；设置：public_base_url/UA/mihomo/SSRF/token 轮换。
- 严格约束：无自研 CSS/主题/布局/自绘；无 ProComponents/Tailwind/拖拽；CodeMirror 仅 YAML/diff；上移/下移；窄屏隐藏复杂编辑器。
- Vitest/Testing Library；Playwright 冒烟；静态约束检查。

**退出标准**：页面流程可走通；无自研 CSS；移动端隐藏编辑器；Playwright 冒烟通过。

### WS9 质量与发布

**Owner**：QA + Lead  
**依赖**：全量

- 测试矩阵落地：单元/集成/契约/golden/E2E/UI/security。
- mihomo/geodata 固定版本与离线 harness。
- 单一 CI 工作流；缓存有界；golden 更新需显式审查。
- Docker 多阶段/多架构；非 root/只读根/`/data` 卷；镜像无 Node。
- checksums、许可证、CVE 扫描、发布说明。
- 升级/回滚演练；发布检查清单。
- Docker 缓存/临时脚本清理按 AGENTS 第 9 节。

**退出标准**：`docs/testing.md` 验收 + `docs/release.md` 检查清单通过。

## 4. 里程碑

| 里程碑 | 目标 | 主要工作 | 退出标准 |
|---|---|---|---|
| M0 走出骨架 | Go 服务 + 静态目录 + 契约 | WS0，WS1/WS4 的模型/假实现，fixtures，CI | build/test/vet 通过；静态目录可访问 |
| M1 核心内联 | CLI 生成内联配置 | WS1（YAML）、WS2、WS3、WS4、WS6（内联+校验） | 合成 VPN1/VPN2 + native routing：`mihomo -t` 通过 |
| M2 INI 与 provider | 导入与双输出 | WS5、WS1（链接）、WS6（provider/校验） | ACL4SSR INI 导入；inline/provider 均通过 `-t` |
| M3 服务化 | API/存储/鉴权/订阅 | WS7、WS6（发布/规则集） | HTTP 集成、auth/CSRF、stale、provider 404、规则集 pending |
| M4 Web UI | AntD 管理台 | WS8（+WS7 契约） | 页面流程、无自研 CSS、移动端隐藏、Playwright |
| M5 发布 | 镜像与验收 | WS9 | 无 Node 镜像、非 root/只读根、mihomo/geodata、发布清单 |

## 5. 并行轨道与关键路径

```text
WS0 ─┬─> WS1 ─> WS2 ─┐
     ├─> WS3 ────────┼─> WS6 ─> WS7 ─> WS8
     ├─> WS4 ────────┘
     └─> WS5 ─────────┘
WS9 贯穿：fixtures/harness/CI/镜像/验收
```

关键路径：`WS0 → WS1 → WS2/WS3/WS4 → WS6 → WS7 → WS8 → WS9`。

可并行：

- WS1 与 WS4 在 WS0 契约冻结后并行；WS5 依赖 WS4 模型。
- WS3 与 WS2 并行，最终汇入 WS6。
- Platform 在 WS0 后先做 store/auth/config 骨架，等 WS6 完成后接 preview/refresh/subscription。
- Frontend 在 WS7 OpenAPI 骨架冻结后先做壳/源/路由，避免等全部 API。
- QA 从 M0 开始建立 golden/harness，不等到 M5。

## 6. 契约冻结与集成

以下契约在 M0 冻结；变更需 Lead 评审并同步文档/测试：

- `domain` 类型与诊断码。
- 配置 schema：Source/Routing/Profile/Bundle/Base 边界。
- OpenAPI 路径/DTO/错误 envelope。
- 当前配置/Generation/provider URL 规则。
- INI 合并语义与错误码。
- AntD-only UI 约束与页面路由。

集成节奏：

- 每个里程碑结束做一次端到端集成，不以"最后再合"方式合并。
- 跨包变更先改契约/测试，再改实现。
- 同一文件修改按 workstream owner 协调；避免并行覆盖。
- 不引入多套并行 CI；单一工作流作为门禁。

## 7. 质量门

每个里程碑必须：

- `gofmt`/`go vet`/`go test` 通过；新增行为有测试。
- 前端 typecheck/lint/test/build 通过（M0 起）。
- Golden 变更显式审查；不自动接受。
- 生成物通过 `mihomo -t`（M1 起）。
- UI 静态约束：无自研 CSS/主题/布局；无 ProComponents/Tailwind/拖拽；CodeMirror 仅 YAML/diff。
- M3 起：auth/CSRF/token/订阅/provider/stale 集成测试。
- M5：镜像无 Node/包管理器；非 root/只读根；healthz；升级/回滚演练。
- 安全：SSRF/路径/zip/auth/日志脱敏测试；依赖/镜像 CVE。

不建立覆盖率数字门、多套流水线、形式化评审会；必要门禁保留，避免过度门禁。

## 8. 发布协作

- Lead 决定发布；QA 执行发布检查；Platform 负责镜像/迁移/部署契约。
- 发布产物按 `docs/release.md`：Go 二进制 + `web/` + mihomo/geodata + checksums + Docker 镜像。
- 升级前备份数据库；迁移只前进；回滚 = 旧镜像 + DB 备份。
- Docker 缓存/临时脚本按 AGENTS 第 9 节管理；发布后清理本任务资源。
- 不自动部署；生产变更在反向代理后人工执行。

## 9. 风险与缓解

| 风险 | 缓解 |
|---|---|
| mihomo 字段/版本面过大 | 原样透传未知字段；语义段按文档；以 `mihomo -t` 为最终门 |
| DNS 同域冲突/自身监听边界 | 负例 fixtures、DNS 矩阵、失败不静默 |
| INI 兼容性/PCRE 差异 | ACL4SSR 实样 golden；RE2 明确报错；不静默降级 |
| AntD-only 约束漂移 | 静态检查 + UI 评审；禁止 CSS/ProComponents/拖拽 |
| provider 与主配置错位 | 同 generation/同事务；旧 URL 404 测试 |
| 公网安全 | 威胁模型、SSRF/路径/zip/auth 测试；最小监听面 |
| 单人或小团队范围过大 | 里程碑切分；M1/M2 先 CLI/golden，UI 后置；不提前抽象 |
| Docker 磁盘/缓存爆炸 | `docker system df`、有界缓存、任务后清理、AGENTS |
| fixtures 脱敏导致误判 | 合成假域名 fixtures；真实配置本地验收 |
| 契约漂移 | OpenAPI/schema/golden 检查；跨包变更先改契约 |

## 10. 全量交付清单

- [ ] `domain`/`source`/`links`/`nodes`/`dnsfusion`/`routing`/`legacyini`/`fusion`/`validate`/`store`/`auth`/`app`/`server` 包。
- [ ] 原生 routing schema、Source/Profile/Bundle/Base 配置规范。
- [ ] INI 五种输入形态与转换报告。
- [ ] OpenAPI 契约与 TS 类型。
- [ ] AntD SPA 全部页面与静态约束检查。
- [ ] SQLite schema/迁移、当前配置事务、规则集 approved/pending、provider generation。
- [ ] 单元/集成/golden/E2E/UI/安全测试。
- [ ] Dockerfile 多阶段/多架构、非 root/只读根、mihomo/geodata、checksums。
- [ ] 测试/发布文档与验收证据。
- [ ] 无 Node 运行时镜像、无自研 UI CSS、无未处理关键缺陷。

## 11. 不做什么

- 不拆微服务、不引入消息队列/外部数据库/多环境矩阵。
- 不自动部署/自动回滚；不做配置历史。
- 不为"团队规模"增加形式化流程、重复门禁或多套 CI。
- 不做自研 UI 主题/布局/CSS/拖拽/图表。
- 不在运行时引入 Node。
- 不追求覆盖率数字或全量真实机场测试。
