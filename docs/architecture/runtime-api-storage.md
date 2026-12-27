# 运行时接口、存储与鉴权

## HTTP 表面

服务对外暴露四类路径：

| 路径 | 用途 | 鉴权 |
|---|---|---|
| `/api/*` | 管理 API | 管理员会话 + CSRF（变更请求） |
| `/sub/{profileId}.yaml` | profile 订阅 | 全局 token 查询参数 |
| `/p/{profileId}/{generationId}/{sourceId}.yaml` | provider 内容 | 全局 token 查询参数 |
| `/` + 静态目录 | Ant Design SPA | 管理会话（页面级） |

路径优先级：`/api`、`/sub`、`/p`、`/healthz` 先于静态文件；其余路径落到 `--web-dir` 的文件，未知路径回退 `index.html`。

订阅 URL 形如：

```text
https://example.com/sub/{profileId}.yaml?token={globalToken}
https://example.com/p/{profileId}/{generationId}/{sourceId}.yaml?token={globalToken}
```

`profileId` 是不可变短 ID；profile 改名不影响 URL。全局 token 是实例级凭据，轮换后所有订阅与 provider URL 失效。

## API 约定

- 请求/响应使用 JSON；订阅与 provider 响应为 YAML/文本。
- 错误响应：

```json
{
  "error": {
    "code": "INI002",
    "message": "循环导入",
    "details": [
      {"path": "main.ini", "line": 12, "hint": "移除对自身的 import"}
    ]
  }
}
```

- 订阅与 provider 支持 `ETag`/`Last-Modified`；可返回 `304`。
- 订阅响应可带 `X-SubFusion-Status: fresh|stale`、`X-SubFusion-Generated-At`、`X-SubFusion-Generation`。
- 长操作（预览/刷新/导入）服务端超时 30s；超时返回诊断，不替换当前配置。
- 认证失败 401；权限/凭据无效 403；profile 不存在或 token 无效统一 404/403，不泄露存在性。
- 生成失败且无当前配置返回 503；有当前配置返回当前配置并标记 stale。

## 管理 API

| 方法/路径 | 用途 |
|---|---|
| `POST /api/auth/login` | 管理员登录 |
| `POST /api/auth/logout` | 退出 |
| `GET /api/auth/me` | 当前会话、CSRF token |
| `POST /api/auth/password` | 修改管理员密码 |
| `POST /api/subscription-token/rotate` | 轮换全局订阅 token |
| `GET/POST /api/sources` | 源列表/创建 |
| `GET/PATCH/DELETE /api/sources/:id` | 源详情/修改/删除 |
| `POST /api/sources/test` | 未保存源测试拉取 |
| `POST /api/sources/:id/fetch` | 刷新源缓存 |
| `GET/POST /api/routings` | 路由列表/创建 |
| `GET/PATCH/DELETE /api/routings/:id` | 路由详情/修改/删除 |
| `POST /api/routings/import/preview` | INI 导入预览（multipart/JSON） |
| `POST /api/routings/:id/test-group` | 组匹配试算 |
| `POST /api/routings/:id/refresh` | 从保存的 INI URL 来源重新拉取并返回 diff（不修改 routing） |
| `GET/POST /api/profiles` | Profile 列表/创建 |
| `GET/PATCH/DELETE /api/profiles/:id` | Profile 详情/修改/删除 |
| `POST /api/profiles/:id/preview` | 生成预览（不发布） |
| `POST /api/profiles/:id/refresh` | 生成、校验、发布当前配置 |
| `GET/PATCH /api/profiles/:id/base` | Profile Base 原始覆盖/有效 DNS、GeoIP 视图与结构化更新 |
| `GET /api/rulesets/pending` | 规则集待确认列表 |
| `POST /api/rulesets/:rulesetId/approve` | 批准 pending |
| `POST /api/rulesets/:rulesetId/reject` | 拒绝 pending |
| `GET/PUT /api/settings` | 设置读取/更新 |
| `GET /healthz` | 存活与基础状态 |

`rulesetId` 是规则集 URL 的稳定内部标识（hash），避免 URL 路径编码问题；规则集内容仍按 URL 去重与确认。

`POST /api/routings/import/preview` 接收文件、zip、entrypoint、layers、URLs 与 import_root 依据；返回 ImportTree、routing 预览、ImportReport 与临时 `import_id`。提交接口使用 `import_id` 保存原生 routing 与 import_meta；import_meta 保存 ImportTree、ImportReport 与导入来源（可刷新 URL 来源或快照原因）。`POST /api/routings/:id/refresh` 从保存的 URL 来源按当前设置重新拉取并返回 diff；确认替换仍复用 `POST /api/routings` 的 `{import_id, routing_id}`。

## 认证与授权

### 管理员会话

- 单管理员；密码使用 Argon2id 哈希。
- 登录成功创建随机会话 token；DB 存哈希；Cookie 为 HttpOnly、Secure、SameSite=Lax。
- 变更请求要求 CSRF token；CSRF token 与会话绑定。
- 登录限速；连续失败触发延迟/锁定。
- 改密后失效所有现有会话。
- 生产环境不开放调试或测试端点。

### 订阅 token

- 实例级单 token；保存在 settings 中（SQLite 明文为已接受约束）。
- 订阅与 provider 端点用查询参数携带；常量时间比较。
- token 轮换立即失效所有旧 URL；不保留旧 token 宽限期。
- 设置 API 可返回 token 供管理员构造订阅 URL；token 不进入日志、文档或错误响应。
- 端点不返回 profile 列表或存在性信息；token 无效与 profile 无效的响应不区分敏感细节。

## 存储模型

SQLite 保存元数据、设置与内容（当前配置、provider、规则集快照、抓取缓存）；`/data` 只放数据库与临时目录。

| 表 | 内容 |
|---|---|
| `settings` | public base URL、默认 UA/请求头、GitHub 镜像前缀与替换范围、mihomo 路径、geodata 目录、SSRF 开关、全局 token |
| `admin` | 密码哈希 |
| `sessions` | 会话哈希、CSRF、过期时间 |
| `sources` | 源定义、headers、前缀、过滤、fetch 状态 |
| `routings` | 原生 routing YAML、import_meta |
| `routing_imports` | 层、引用、hash、ImportReport |
| `profiles` | 有序 source_ids、routing_id、base、输出模式、provider 选项 |
| `current_configs` | 每 profile 一行：generation、config YAML、校验状态、诊断、stale 标记 |
| `provider_current` | 每 profile/source 当前 generation 的 provider 内容与 hash |
| `ruleset_approved` | 按 URL 的已确认内容、hash |
| `ruleset_pending` | 按 URL 的待确认内容、hash |
| `fetch_cache` | 源/规则集缓存内容、ETag/Last-Modified、抓取时间 |

文件布局：

```text
/data/
├── app.db                 # SQLite：配置、provider、规则集、缓存、会话
├── imports/{importId}/... # 导入临时目录
└── tmp/                   # 校验临时目录

geodata 不在 `/data`：由运行镜像放在 `/app/geodata`（只读）或由部署挂载；应用不管理其生命周期。
```

- 当前配置与 provider 内容在同一个 SQLite 事务中替换；读取方不会看到半成品。
- 只保留当前 generation 的 provider 行；旧 generation 在发布事务中删除。
- 导入临时目录在导入完成/失败后清理。
- 不保存配置历史；不保留 provider 历史 generation。

## 原子性与并发

- 生成/发布按 profile 串行化；并发订阅请求使用 singleflight 合并为一次生成。
- 读取当前配置不阻塞生成；替换使用单个 SQLite 事务。
- 规则集批准/拒绝更新 approved/pending 状态；生成读取 approved 快照。
- 抓取缓存按 `(kind, cache_key)` 写入并保存内容 hash；失败不覆盖已有缓存。
- SQLite 使用 WAL；写操作短事务；不在事务中执行网络请求或 `mihomo -t`。
- 订阅响应返回的 generation 与 provider URL 中的 generation 一致。

## 生成与发布流程

1. 读取 profile、有序源、routing、base、settings。
2. 拉取源（条件 GET）；失败源使用缓存；无缓存则不能生成新配置。
3. 拉取规则集（条件 GET）；新 hash 写 pending；生成读取 approved。
4. 节点管线、DNS 作用域、路由编译、base 合并。
5. 内部校验 + `mihomo -t`。
6. 通过：在同一事务中更新 current_configs 与 provider_current，删除旧 generation，提交。
7. 失败：保留 current_configs；记录诊断与 stale 原因。
8. 返回 YAML 或 JSON。

预览使用同一流程但第 6 步不写 current_configs。

## 抓取与缓存

- 源与规则集使用条件请求；ETag/Last-Modified 命中时复用缓存。
- 缓存按内容 hash 命名；每次成功拉取写入新内容，失败保留旧内容。
- 规则集 pending 由“最新拉取 hash ≠ approved hash”产生；pending 不覆盖 approved。
- 首次拉取成功自动 approved。
- `interval` 只作为规则集元数据展示；刷新由请求驱动，不进入调度器。

## CLI

```text
subfusion serve --web-dir ./web
subfusion build -p bundle.yaml -o config.yaml [--validate]
subfusion validate -f config.yaml [--mihomo /path/to/mihomo]
subfusion import-ini --entry main.ini --layer overrides.ini --import-root ./imports --zip bundle.zip -o routing.yaml
subfusion admin set-password
subfusion subscription-token rotate
```

`build` 使用与 HTTP 生成相同的核心；bundle 文件提供源、routing、profile 与 base，不依赖运行中的 SQLite。

## OpenAPI 与类型

- `docs/api/openapi.yaml` 是管理 API 的契约来源。
- 构建期用 OpenAPI 生成 TypeScript 类型；前端不手写重复 DTO。
- Go handler 的请求/响应类型与 OpenAPI 保持契约一致；CI 校验生成类型与规范一致。
- 订阅/provider 响应不进入管理 API schema；其格式由本文与生成器共同约束。

## 状态码与失败语义

| 场景 | 状态 |
|---|---|
| 未登录/会话过期 | 401 |
| CSRF 失败 | 403 |
| token 无效 | 403 |
| profile 不存在 | 404 |
| 当前配置存在但刷新失败 | 200 + stale 标记 |
| 无当前配置且生成失败 | 503 + 诊断 |
| 导入/预览校验失败 | 422 + 诊断 |
| 上游超时 | 504（预览/刷新）或 stale 200（订阅） |
| 旧 provider generation | 404 |

## 不变量

- 每个 profile 只有一个 current_configs 行。
- generation 不可变；provider 行与主配置同 generation。
- 无历史配置与历史 provider。
- 全局 token 轮换是实例级操作。
- 管理 API 与订阅/api 的鉴权域分离。
- 写当前配置与写 provider 内容属于同一次发布事务；读取方不会看到半成品。

详细 API 契约见 [HTTP API](../design/http-api.md)；表结构、迁移与事务见 [存储](../design/storage.md)。
