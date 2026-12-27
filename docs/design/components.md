# 组件与接口

## 边界

服务端是 Go 模块内的分层组件，不提供插件系统。HTTP 层只做协议转换与鉴权上下文；业务编排在 `app`；融合算法在 `fusion` 及其依赖包；持久化在 `store`。

组件之间的依赖是单向的；`domain` 不依赖任何内部包。

## 包布局与依赖

```text
cmd/subfusion
  └── internal/config, internal/store, internal/app, internal/server

internal/server ──> internal/app, internal/auth, internal/config
internal/app ─────> internal/source, internal/legacyini, internal/routing,
                    internal/fusion, internal/validate, internal/store
internal/fusion ──> internal/nodes, internal/dnsfusion, internal/routing
internal/source ──> internal/links
internal/legacyini > internal/routing
internal/auth ────> internal/store
internal/validate > internal/domain
internal/store ───> internal/domain
all packages ─────> internal/domain
```

| 包 | 职责 |
|---|---|
| `internal/domain` | 纯领域类型、值对象、诊断、错误分类；无 I/O |
| `internal/config` | 启动配置加载、环境变量/CLI 覆盖、默认值 |
| `internal/source` | 源抓取、YAML/链接解析、源快照 |
| `internal/links` | 分享链接解析器注册表与各协议实现 |
| `internal/nodes` | 伪节点过滤、include/exclude、rename/emoji、前缀、去重、引用重写 |
| `internal/dnsfusion` | 解析器推导、hosts 别名链、policy 生成、冲突检测 |
| `internal/routing` | 原生 routing 模型校验、组展开、规则集内联、规则合并 |
| `internal/legacyini` | INI Lexer、ImportResolver、Converter、ImportReport |
| `internal/fusion` | 编排节点、DNS、路由与 base，生成 mihomo YAML |
| `internal/validate` | 内置语义校验、mihomo 子进程校验、provider 合成校验 |
| `internal/store` | SQLite 模式、事务、内容 BLOB、当前配置与规则集快照 |
| `internal/auth` | 管理员密码、会话、CSRF、登录限速 |
| `internal/app` | 用例编排：源测试、导入、预览、刷新、规则集确认、订阅读取 |
| `internal/server` | HTTP 路由、中间件、静态目录、订阅/provider 端点 |
| `internal/version` | 版本与构建信息 |

## 核心类型

`domain` 是跨包契约的类型集合。

| 类型 | 用途 |
|---|---|
| `Source` | 源定义：位置、请求头、前缀、过滤、hosts 策略、启用状态 |
| `SourceSnapshot` | 一次解析结果：节点原始 mapping、`dns`、`hosts`、ignored sections、告警 |
| `Node` | 原始 mapping、来源、最终名称、指纹、域名、引用 |
| `NodePool` | 稳定顺序的节点池，含 base 静态节点区段 |
| `Routing` | 原生中间模型：node_ops、compile_options、groups、rulesets、rules |
| `Group` / `Member` | 组与展开规则 |
| `Ruleset` / `Rule` | 规则集来源与内联规则 |
| `Profile` | 源子集、routing、base、输出模式 |
| `BaseConfig` | 内置模板与 profile 覆盖合并后的基础配置 |
| `CurrentConfig` | 当前配置内容、generation、校验状态、诊断 |
| `Generation` | 当前配置与 provider 内容的不可变标识 |
| `RulesetSnapshot` | 规则集 URL 的 approved/pending 内容与 hash |
| `ResolverScope` | 源节点域名与有效解析器 |
| `Diagnostic` | 严重级别、错误码、来源、位置、提示 |
| `ImportTree` / `ImportReport` | INI 导入层级与报告 |

值对象不可在多个 goroutine 间被原地修改；生成流程每阶段返回新值或只读视图。

## 组件契约

### 配置与启动

```go
type App struct {
    Listen      string
    DataDir     string
    WebDir      string
    AdminInit   string
    // 其余运行设置由 store.settings 提供
}

func Load(args []string, env []string) (App, error)
```

- 优先级：CLI 参数 > 环境变量 > 配置文件 > 默认值。
- `DataDir` 存放 SQLite 与临时导入目录；`WebDir` 由 `server` 提供静态文件。
- 启动配置不包含业务设置；业务设置由 `store` 读取并可在 UI 修改。

### 抓取与解析

```go
type FetchRequest struct {
    URL                string
    Content            []byte
    Headers            map[string]string
    Timeout            time.Duration
    AllowPrivate       bool
    MaxBody            int64
    GitHubMirrorPrefix  string
    GitHubMirrorTargets []string
}

type FetchResult struct {
    Content      []byte
    ETag         string
    LastModified string
    NotModified  bool
    Status       int
}

type Fetcher interface {
    Fetch(ctx context.Context, req FetchRequest) (FetchResult, error)
}

type Parser struct{ Links *links.Registry }

func (p *Parser) Parse(ctx context.Context, content []byte) (domain.SourceSnapshot, error)
```

- `Fetcher` 负责 HTTP 边界、条件请求、超时、大小限制、GitHub 镜像前缀/替换范围与 SSRF 防护；不解析内容。镜像只改变实际请求目标（前缀 + 原始 URL），请求身份、缓存键与诊断目标仍是原始 URL。
- `Parser` 先判定 YAML/链接；YAML 解析 `proxies`/`dns`/`hosts`，链接逐条交给 `links.Registry`。
- 解析失败返回带位置的 `Diagnostic`；不返回半成品快照。

### 链接解析

```go
type LinkParser interface {
    Scheme() string
    Parse(raw string) (domain.Node, error)
}

type Registry struct{ parsers map[string]LinkParser }

func (r *Registry) Register(p LinkParser)
func (r *Registry) Parse(raw string) (domain.Node, error)
```

- 协议解析器只做"链接 → 原始 node mapping"，不参与前缀、过滤与分组。
- SS/SSR 解析器只覆盖基础语法；不新增字段或传输。
- Tailscale/ZeroTier 没有注册链接解析器，只接受 YAML 节点。

### 节点管线

```go
type Pipeline struct{}

type NodeInput struct {
    Sources   []domain.SourceSnapshot
    NodeOps   domain.NodeOps
    Prefixes  map[string]string
    Pseudo    []*regexp.Regexp
}

func (p Pipeline) Apply(ctx context.Context, in NodeInput) (domain.NodePool, []domain.Diagnostic, error)
```

- 顺序固定：伪节点 → 每源过滤 → 全局过滤 → remove_old_emoji → rename → emoji → 前缀 → 重名/去重 → 引用重写。
- 引用缺失是错误；不返回部分节点池。
- `!!GROUPID` 的源索引由 `Sources` 顺序决定；base 静态节点为 `-1`。

### DNS 作用域

```go
type Planner struct{}

type DNSInput struct {
    Sources []domain.SourceSnapshot
    Base    domain.DNSBase
}

type DNSPlan struct {
    NameServers  []string
    Policy       []domain.PolicyEntry
    Hosts        domain.Hosts
    Scopes       []domain.ResolverScope
}

func (p Planner) Plan(ctx context.Context, in DNSInput) (DNSPlan, []domain.Diagnostic, error)
```

- `Plan` 只读源 DNS 与 base；不写配置。
- 冲突、无法满足前置条件时返回错误级诊断。
- 输出顺序稳定：源顺序、域名顺序、服务器顺序。

### 路由编译

```go
type Compiler struct{}

type CompileInput struct {
    Pool        domain.NodePool
    BaseRules   []domain.Rule
    OutputMode  domain.OutputMode
    ProviderIDs []string
    SourceOrder []string
}

type CompiledRouting struct {
    Groups []domain.CompiledGroup
    Rules  []domain.Rule
}

func (c Compiler) Compile(ctx context.Context, model domain.Routing, in CompileInput) (CompiledRouting, error)
```

- 组展开、成员匹配、空组回退、provider 模式过滤、规则集内联、规则合并都在此完成。
- 输出不包含 rule-providers；规则全部为字符串。
- 目标缺失、组环、MATCH 异常是错误。

### INI 导入

```go
type Importer struct{}

type ImportRequest struct {
    Entry     string
    Layers    []Layer
    Files     map[string][]byte
    URLs      []string
    ImportRoot string
}

type ImportPreview struct {
    Routing domain.Routing
    Tree    domain.ImportTree
    Report  domain.ImportReport
}

func (i Importer) Preview(ctx context.Context, req ImportRequest) (ImportPreview, error)
```

- `Preview` 完成 Lexer、ImportResolver、Converter 与诊断，不写 store；每次调用都从入口完整重新解析导入树，不缓存正文或复用旧树。
- 提交由 `app` 完成；提交内容是原生 routing，不是 INI。
- 详细语法见 [INI 解析与转换](ini-parser.md)。

### 融合与校验

```go
type Builder struct{}

type BuildInput struct {
    Profile      domain.Profile
    Base         domain.BaseConfig
    Pool         domain.NodePool
    DNS          domain.DNSPlan
    Routing      domain.Routing
    OutputMode   domain.OutputMode
    Generation   domain.Generation
    PublicBaseURL string
}

type BuildResult struct {
    Config    []byte
    Providers []domain.ProviderFile
}

func (b Builder) Build(ctx context.Context, in BuildInput) (BuildResult, error)
```

- `Build` 只负责组装与序列化，不执行校验。
- provider 内容与主配置使用同一 generation。

```go
type Validator interface {
    Validate(ctx context.Context, c Candidate) (Result, error)
}

type Candidate struct {
    Config    []byte
    Providers []domain.ProviderFile
    OutputMode domain.OutputMode
}

type Result struct {
    OK    bool
    Diags []domain.Diagnostic
}
```

- 内置校验与 `mihomo -t` 都通过才 `OK`。
- provider 内容通过合成内联配置校验。
- 失败不发布。

### 存储

```go
type DB struct{ /* sql.DB */ }

func Open(path string) (*DB, error)
func (db *DB) Migrate(ctx context.Context) error
func (db *DB) Close() error
```

- `DB` 暴露按实体分组的方法；事务由 `app` 的发布流程控制。
- 内容以 BLOB/TEXT 存在 SQLite；不写快照目录。
- 迁移内嵌、只前进；详见 [存储](storage.md)。

### 鉴权

```go
type Auth struct{ /* db, password params */ }

func (a *Auth) Login(ctx context.Context, password string) (Session, error)
func (a *Auth) Verify(ctx context.Context, sessionID string) (Session, error)
func (a *Auth) Logout(ctx context.Context, sessionID string) error
func (a *Auth) ChangePassword(ctx context.Context, current, next string) error
```

- 会话 Cookie、CSRF、限速都在 `auth` 内。
- 订阅 token 校验属于 `app`/`server` 的订阅路径，不混用管理员会话。

### 用例编排

```go
type Service struct {
    Store         *store.DB
    Auth          *auth.Auth
    Fetcher       Fetcher
    Parser        Parser
    Generator     Generator
    Validator     Validator
    Importer      Importer
    GroupTester   GroupTester
    RoutingParser RoutingParser
}

func (s *Service) TestSource(ctx context.Context, in SourceInput) (SourceTest, error)
func (s *Service) FetchSource(ctx context.Context, id string) (SourceTest, error)
func (s *Service) PreviewProfile(ctx context.Context, id string, draft *ProfileInput) (Preview, error)
func (s *Service) RefreshProfile(ctx context.Context, id string) (RefreshResult, error)
func (s *Service) ApproveRuleset(ctx context.Context, rulesetID string) error
func (s *Service) Subscription(ctx context.Context, profileID, token string) (Subscription, error)
func (s *Service) Provider(ctx context.Context, profileID string, generation domain.Generation, sourceID, token string) (ProviderContent, error)
```

- `Service` 负责单飞、超时、当前配置替换与错误分类；不直接写 HTTP。
- `PreviewProfile` 不发布；`RefreshProfile` 发布。
- `Subscription` 执行一次请求驱动的生成（与 `RefreshProfile` 同管线，按 profile singleflight 合并）：校验通过后原子发布并返回该 generation；失败时有当前配置则返回当前配置并标记 stale，无当前配置返回 503。
- provider 路径只读当前 generation；不触发重新生成。

### HTTP 层

```go
type Server struct {
    App    *app.Service
    Auth   *auth.Auth
    WebDir string
    PublicBaseURL string
}

func (s *Server) Handler() http.Handler
```

- 路由、中间件、静态目录、订阅/provider 端点在 `server`。
- 不包含融合算法；只做 DTO 转换、鉴权上下文与错误映射。
- `/api`、`/sub`、`/p`、`/healthz` 优先于静态回退。

## 编排流程

### 预览

```text
app.PreviewProfile
  → 读取 profile/源/routing/base
  → 拉取源（缓存/超时）
  → 拉取规则集（approved，pending 只记录）
  → nodes.Pipeline
  → dnsfusion.Planner
  → routing.Compiler
  → fusion.Builder
  → validate.Validator
  → 返回 YAML/诊断/DNS 矩阵，不写 current_configs
```

### 刷新

与预览相同，但校验通过后：

```text
store.Tx:
  upsert current_configs(profile_id, generation, yaml, status, diagnostics)
  replace provider_current(profile_id, source_id, generation, yaml, hash)
提交事务
```

读取方只看到提交后的 generation；旧 generation 的 provider URL 在下一读时 404。

### 订阅

```text
server /sub/{profileId}.yaml?token
  → app.Subscription
  → 校验 token/profile（停用 profile 返回冲突诊断）
  → 触发一次生成（与刷新同管线，singleflight 合并）
  → 成功：原子发布当前配置与 provider，返回新 generation 的 YAML
  → 失败：有 current 则返回 current + stale，无 current 则 503
```

### INI 导入

```text
app 接收文件/zip/layers/URLs
  → legacyini.Importer.Preview
  → 返回 ImportTree/routing/report
  → 用户确认
  → store 保存原生 routing 与 import_meta（tree/report/source）
  → URL 来源后续可经 POST /routings/{id}/refresh 按当前设置重新遍历整棵导入树并 diff
  → 确认仍走 {import_id, routing_id} 整体替换
```

## 并发与所有权

- 每个 profile 的生成/发布由 `app` 的 singleflight 串行化；并发订阅请求共享一次结果。
- 源与规则集拉取在单次生成内可并行，结果按源/规则集顺序回收；并发上限为设置 `fetch_concurrency`（1..16）。
- `validate` 使用独立于拉取的有界信号量，最多同时运行 4 个 `mihomo -t`，避免子进程与临时文件耗尽资源。
- SQLite 使用 WAL；写事务短小，不在事务中执行网络请求或子进程。
- `domain` 值对象在编排中只读；需要变换时返回新值。
- 全局设置与 token 由 `Service.settingsSnapshot` 在每次生成开始时读取为只读快照；更新通过 store 事务写入，下一次生成生效。

## 错误模型

- 解析、编译、DNS、INI、校验错误统一为 `domain.Diagnostic`，带稳定错误码。
- `app` 区分：输入错误、未找到、冲突、上游失败、校验失败、内部错误。
- `server` 将错误映射为 HTTP 状态与统一错误 envelope；不把原始 Go error/堆栈返回给客户端。
- 可恢复的 stale 状态不是错误；以状态字段与响应头表达。

## 扩展点

- **新链接协议**：实现 `LinkParser` 并注册；不修改节点管线。
- **新配置段/合并规则**：在 base 合并表中显式增加规则，并补内部校验；不允许静默透传语义变化。
- **新校验规则**：增加稳定错误码与测试；不绕过 `mihomo -t`。
- **新 UI 页面**：只通过 app/server API；不把业务逻辑放进前端。
- 不引入插件系统、动态加载或运行时脚本。

## 测试缝

- `source.Fetcher` 用 fake 实现，覆盖条件请求/超时/失败。
- `validate.Validator` 用 fake 或真实 mihomo；单元测试不依赖网络。
- `store.DB` 使用临时 SQLite 文件；迁移在测试启动时执行。
- 融合/INI/DNS 使用 golden 测试；输入与期望输出放 `testdata/`。
- HTTP 用 `httptest` 覆盖鉴权、CSRF、订阅、provider 404、stale。
