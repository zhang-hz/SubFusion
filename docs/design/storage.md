# 存储

## 介质

持久化只使用一个 SQLite 数据库：`{data_dir}/app.db`。

- 当前配置、provider 内容、规则集快照、抓取缓存、源内容、routing、profile、设置、会话全部在数据库中。
- 不写配置快照目录或 provider 文件目录；`{data_dir}` 包含数据库、导入临时目录与校验临时目录。geodata 由部署提供（镜像 `/app/geodata` 或挂载），不属于应用数据。
- 订阅与 provider 端点从数据库读取内容并流式返回。

该设计使"替换当前配置 + provider 内容"可以在一个事务内完成，读取方不会看到半成品。

## SQLite 参数

启动时设置：

```sql
PRAGMA journal_mode = WAL;
PRAGMA foreign_keys = ON;
PRAGMA busy_timeout = 5000;
PRAGMA synchronous = NORMAL;
```

- 写事务短小；不在事务内执行网络请求、文件解压或 `mihomo -t`。
- 读多写少；订阅读取使用独立连接或连接池。
- 数据库文件权限仅服务账户可读写；明文存储是已接受的部署约束。

## 模式

时间统一为 UTC RFC3339 字符串；布尔为 `0/1`；JSON 列使用 TEXT。

迁移只前向追加：`0001_init.sql` 建初始表；`0002_profile_dns_config.sql` 为 `profiles` 增加 `dns_config`，旧行默认空串，读取时按旧 Profile（无模型）处理。Profile 的 Base 与 DNS 模型在同一次 `UPDATE profiles` 中写入，模型保存失败不产生半更新。

```sql
CREATE TABLE schema_migrations (
  version INTEGER PRIMARY KEY,
  applied_at TEXT NOT NULL
);

CREATE TABLE settings (
  key TEXT PRIMARY KEY,
  value TEXT NOT NULL
);

CREATE TABLE admin (
  id INTEGER PRIMARY KEY CHECK (id = 1),
  password_hash TEXT NOT NULL,
  updated_at TEXT NOT NULL
);

CREATE TABLE sessions (
  id TEXT PRIMARY KEY,
  token_hash TEXT NOT NULL,
  csrf_token TEXT NOT NULL,
  created_at TEXT NOT NULL,
  expires_at TEXT NOT NULL
);

CREATE TABLE sources (
  id TEXT PRIMARY KEY,
  name TEXT NOT NULL,
  url TEXT NOT NULL DEFAULT '',
  content TEXT NOT NULL DEFAULT '',
  format TEXT NOT NULL,
  headers TEXT NOT NULL,              -- JSON object
  prefix TEXT NOT NULL,
  include TEXT NOT NULL DEFAULT '',
  exclude TEXT NOT NULL DEFAULT '',
  pseudo_filter TEXT NOT NULL,        -- JSON array
  disable_pseudo_filter INTEGER NOT NULL DEFAULT 0,
  hosts_policy TEXT NOT NULL,
  enabled INTEGER NOT NULL DEFAULT 1,
  timeout_ms INTEGER NOT NULL,
  last_status TEXT NOT NULL,
  last_error TEXT NOT NULL DEFAULT '',
  last_fetched_at TEXT,
  etag TEXT NOT NULL DEFAULT '',
  last_modified TEXT NOT NULL DEFAULT '',
  created_at TEXT NOT NULL,
  updated_at TEXT NOT NULL
);

CREATE TABLE routings (
  id TEXT PRIMARY KEY,
  name TEXT NOT NULL,
  model_yaml TEXT NOT NULL,
  import_meta TEXT NOT NULL DEFAULT '', -- JSON: tree/report/source
  created_at TEXT NOT NULL,
  updated_at TEXT NOT NULL
);

CREATE TABLE routing_imports (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  routing_id TEXT NOT NULL REFERENCES routings(id) ON DELETE CASCADE,
  position INTEGER NOT NULL,
  name TEXT NOT NULL,
  kind TEXT NOT NULL,
  location TEXT NOT NULL,
  content_hash TEXT NOT NULL,
  report TEXT NOT NULL                -- JSON
);

CREATE TABLE profiles (
  id TEXT PRIMARY KEY,
  name TEXT NOT NULL,
  source_ids TEXT NOT NULL,           -- JSON array, ordered
  routing_id TEXT NOT NULL REFERENCES routings(id) ON DELETE RESTRICT,
  base_yaml TEXT NOT NULL DEFAULT '',
  dns_config TEXT NOT NULL DEFAULT '',  -- JSON DNS 模型；空串表示旧 profile（从 Base 派生）
  output_mode TEXT NOT NULL,
  provider_interval INTEGER NOT NULL,
  provider_health_check INTEGER NOT NULL,
  enabled INTEGER NOT NULL DEFAULT 1,
  created_at TEXT NOT NULL,
  updated_at TEXT NOT NULL
);

CREATE TABLE current_configs (
  profile_id TEXT PRIMARY KEY REFERENCES profiles(id) ON DELETE CASCADE,
  generation TEXT NOT NULL,
  config_yaml TEXT NOT NULL,
  status TEXT NOT NULL,
  diagnostics TEXT NOT NULL,          -- JSON array
  stale INTEGER NOT NULL DEFAULT 0,
  updated_at TEXT NOT NULL
);

CREATE TABLE provider_current (
  profile_id TEXT NOT NULL REFERENCES profiles(id) ON DELETE CASCADE,
  source_id TEXT NOT NULL,
  generation TEXT NOT NULL,
  provider_yaml TEXT NOT NULL,
  content_hash TEXT NOT NULL,
  PRIMARY KEY (profile_id, source_id)
);

CREATE TABLE ruleset_approved (
  ruleset_id TEXT PRIMARY KEY,        -- URL 的稳定 hash
  url TEXT NOT NULL,
  content TEXT NOT NULL,
  content_hash TEXT NOT NULL,
  approved_at TEXT NOT NULL
);

CREATE TABLE ruleset_pending (
  ruleset_id TEXT PRIMARY KEY,
  url TEXT NOT NULL,
  content TEXT NOT NULL,
  content_hash TEXT NOT NULL,
  fetched_at TEXT NOT NULL
);

CREATE TABLE fetch_cache (
  kind TEXT NOT NULL,                 -- source / ruleset
  cache_key TEXT NOT NULL,            -- source id 或 ruleset url hash
  content TEXT NOT NULL,
  content_hash TEXT NOT NULL,
  etag TEXT NOT NULL DEFAULT '',
  last_modified TEXT NOT NULL DEFAULT '',
  fetched_at TEXT NOT NULL,
  PRIMARY KEY (kind, cache_key)
);

CREATE INDEX idx_sessions_expires ON sessions(expires_at);
CREATE INDEX idx_routing_imports_routing ON routing_imports(routing_id, position);
```

约束：

- `profiles.routing_id` 删除受限；应用层先拒绝删除被引用的 routing。
- `source_ids` 是 JSON 数组，不建关联表；应用层校验源存在与唯一性。
- `ruleset_approved` / `ruleset_pending` 以 URL hash 为 identity；规则集内容可被多个 routing 共享。
- `provider_current` 每 profile/source 一行；写入新 generation 时覆盖，旧 generation 不保留。
- `routings.import_meta` 保存 `tree`、`report` 与 `source` 来源描述：可刷新 URL 来源保存重新拉取所需的入口/URL 层；快照只保存安全展示与不可刷新原因；不保存 INI 正文、zip 或本地文件内容。旧行只有 `tree` 时由应用层按 URL 树推断来源。
- 无配置历史表、无 provider 历史表。

## 迁移

- 迁移脚本内嵌在二进制；按 `schema_migrations.version` 前进。
- 每个迁移在一个事务中执行；失败回滚并拒绝启动。
- 只前进，不提供自动降级；数据库损坏或版本过高时启动失败并给出诊断。
- 首次启动创建管理员：`SUBFUSION_ADMIN_PASSWORD` 必须提供；否则启动失败（或生成一次性随机密码写入 stderr，由 CLI 初始化流程决定）。
- 首次启动生成 `subscription_token` 与 `public_base_url` 默认设置。

## 发布事务

生成候选配置在事务外完成：

```text
1. 生成 candidate YAML + provider YAML
2. 内部校验 + mihomo -t
3. BEGIN
4. UPSERT current_configs(profile_id, generation, config_yaml, status, diagnostics, stale)
5. DELETE provider_current WHERE profile_id=? AND generation<>?
6. UPSERT provider_current(profile_id, source_id, generation, provider_yaml, hash)
7. COMMIT
```

- 第 4–6 步在同一事务；提交前读取方看到旧 generation。
- 提交后读取方看到新 generation；旧 provider 行已被删除，旧 URL 404。
- 事务失败不改变当前配置；返回错误。
- 单飞保证同一 profile 同时只有一个发布事务。

## 读取路径

- 订阅：`SELECT config_yaml, generation, status, stale FROM current_configs WHERE profile_id=?`；无行则 503。
- provider：`SELECT provider_yaml FROM provider_current WHERE profile_id=? AND generation=? AND source_id=?`；无行则 404。
- 管理预览：不读 current_configs；直接返回生成结果。
- 源详情：读 `sources`；列表不返回 content/headers 原值。
- 规则集 pending：读 `ruleset_pending`；批准时在事务中移动到 approved。

## 规则集事务

### 拉取后写入 pending

```text
BEGIN
UPSERT ruleset_pending(ruleset_id, url, content, content_hash, fetched_at)
COMMIT
```

- 若新内容 hash 等于 approved hash，删除 pending 并结束。
- 首次拉取无 approved 时，直接写 approved，不产生 pending。

### 批准

```text
BEGIN
SELECT pending WHERE ruleset_id=?
UPSERT ruleset_approved(... pending ...)
DELETE ruleset_pending WHERE ruleset_id=?
COMMIT
```

### 拒绝

```text
DELETE ruleset_pending WHERE ruleset_id=?
```

## 抓取缓存

- `kind=source`：key 为 source id；保存成功拉取的内容与 ETag/Last-Modified。
- `kind=ruleset`：key 为规则集 URL hash；保存拉取的内容。
- 条件请求 304 时只更新 `fetched_at`。
- 拉取失败不覆盖缓存；生成可使用缓存并标记 stale。
- 缓存内容上限与来源上限一致；超限拒绝写入。

## 删除与清理

- 删除 profile：级联删除 current_configs/provider_current。
- 删除 source/routing：被 profile 引用时应用层返回 409；不依赖数据库级联。
- 删除 source：删除其 fetch_cache 行与 provider_current 中对应 source 行（在 profile 清理后）。
- 删除 routing：删除其 routing_imports 行。
- 会话过期行在登录/校验时清理；不运行后台清理任务。
- 导入临时目录在请求完成/失败后删除。

## 内容大小

| 内容 | 上限 |
|---|---|
| 源/规则集 HTTP 响应 | `fetch_max_body_bytes`（默认 10MiB） |
| source.content / fetch_cache | 与响应上限一致 |
| current_configs.config_yaml | 20MiB |
| provider_current.provider_yaml | 10MiB |
| ruleset_approved/pending.content | 20MiB |
| base_yaml / routing.model_yaml | 10MiB |

超限拒绝写入并返回诊断；不截断内容。

## 备份与恢复

- 备份对象是 `{data_dir}/app.db`；外部运维负责快照/复制/加密。
- 恢复时停止服务、替换数据库、重新启动；不提供应用内历史或回滚。
- 数据库明文包含 token、源 headers 与订阅凭证；备份介质按敏感数据处理。
