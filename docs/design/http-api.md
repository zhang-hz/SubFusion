# HTTP API

## 通用约定

- 管理 API 前缀 `/api`；请求/响应 `application/json; charset=utf-8`。
- 管理 API 只允许已登录管理员；变更请求要求 CSRF。
- 订阅与 provider 端点不使用管理员会话，只校验全局 token。
- 未知字段拒绝；未知枚举值拒绝。
- 请求体上限由服务器配置；超限返回 413。
- 长操作服务端超时 30s；客户端可取消。

### 会话与 CSRF

- 登录成功设置 Cookie `subfusion_session`：HttpOnly、Secure、SameSite=Lax。
- 登录响应与 `GET /api/auth/me` 返回 CSRF token。
- 变更请求带 `X-CSRF-Token`；缺失/不匹配返回 403。
- 会话过期返回 401；前端跳登录。
- 改密后所有会话失效。

### 错误 envelope

```json
{
  "error": {
    "code": "SRC_PARSE",
    "message": "源解析失败",
    "details": [
      {
        "severity": "error",
        "code": "SRC_YAML",
        "scope": "source",
        "location": {"file": "vpn1.yaml", "line": 42},
        "message": "duplicate mapping key",
        "hint": "删除重复键"
      }
    ]
  }
}
```

- `code` 稳定；`message` 可读；`details` 是 `Diagnostic` 数组。
- 不返回堆栈、内部路径、token 或源 headers 原值。

### 状态码

| 状态 | 语义 |
|---|---|
| 200 | 成功；生成失败但返回诊断也用 200（管理预览/刷新） |
| 201 | 创建成功 |
| 204 | 删除/登出/改密成功 |
| 400 | 请求格式/字段非法 |
| 401 | 未登录/会话过期 |
| 403 | CSRF/token/权限失败 |
| 404 | 资源不存在 |
| 409 | 资源被引用不能删除，或资源状态冲突（如停用的 profile 不得生成/发布） |
| 413 | 请求体过大 |
| 422 | 配置语义校验失败（创建/更新/导入提交） |
| 429 | 登录限速 |
| 503 | 订阅请求无当前配置且生成失败 |
| 504 | 生成操作整体超时（管理预览/刷新） |

## 认证

### `POST /api/auth/login`

请求：

```json
{"password": "..."}
```

响应 200：

```json
{"authenticated": true, "csrf_token": "...", "expires_at": "..."}
```

- 失败 401；连续失败 429。
- 登录成功设置会话 Cookie。

### `POST /api/auth/logout`

- 204；清除会话与 Cookie。

### `GET /api/auth/me`

响应 200：

```json
{"authenticated": true, "csrf_token": "...", "expires_at": "..."}
```

未登录 401。

### `POST /api/auth/password`

```json
{"current_password": "...", "new_password": "..."}
```

- 204；失效所有会话（包括当前）并清除 Cookie，响应后需重新登录。
- 当前密码错误 403；新密码不满足策略 422。

## 设置

### `GET /api/settings`

返回设置对象：

```json
{
  "public_base_url": "https://sub.example.com",
  "default_user_agent": "clash-verge/v2.6.0",
  "default_headers": {},
  "fetch_timeout_ms": 20000,
  "fetch_max_body_bytes": 10485760,
  "fetch_concurrency": 4,
  "allow_private_sources": false,
  "github_mirror_prefix": "",
  "github_mirror_targets": ["raw.githubusercontent.com", "gist.githubusercontent.com", "objects.githubusercontent.com", "codeload.github.com", "media.githubusercontent.com", "github.com"],
  "mihomo_binary": "/app/mihomo",
  "mihomo_timeout_ms": 10000,
  "geodata_dir": "/app/geodata",
  "session_ttl_seconds": 86400,
  "subscription_token": "..."
}
```

### `PUT /api/settings`

- 局部更新；未提供字段保持不变。
- `public_base_url` 必须为 http/https 或空。
- `github_mirror_prefix` 必须为绝对 http(s) URL 或空；可带路径，不允许 query/fragment；保存时自动补全结尾 `/`（`https://ghproxy.example` 保存为 `https://ghproxy.example/`）。非法值 422，不静默忽略。
- `github_mirror_targets` 必须是 host 数组或空数组：元素只允许 host（小写、无 scheme/路径/端口/query/fragment/空格/通配符），保存时规范为小写、去重并保持顺序；非法值 422，不静默忽略。默认/内置为 `raw.githubusercontent.com`、`gist.githubusercontent.com`、`objects.githubusercontent.com`、`codeload.github.com`、`media.githubusercontent.com`、`github.com`；`github.com` 只匹配 `/owner/repo/(raw|blob)/ref/file` 文件路径，其他 host（含显式加入的自定义 host）匹配全部路径，host 精确匹配不做后缀匹配。字段缺失（旧数据）按内置默认读取；显式空数组表示全部不替换。
- 两个镜像设置配合生效：`github_mirror_prefix` 为空时整个功能关闭；前缀非空时只有范围命中的 GitHub 文件地址的实际请求变为「前缀 + 原始 URL」，缓存与诊断仍按原始 URL。
- `default_headers` 值必须为字符串。
- `mihomo_binary` 必须是已存在的文件；`geodata_dir` 必须存在且为目录，不存在时服务尝试创建。
- 变更立即生效；进行中的生成使用各自开始时的快照。

### `POST /api/subscription-token/rotate`

响应 200：

```json
{"subscription_token": "..."}
```

- 旧 token 立即失效；所有订阅/provider URL 需更新。
- 不保留旧 token 宽限期。

## 源

### DTO

源有两种互斥的位置类型：`url`（订阅链接）或 `content`（固定内容），由只读字段 `kind` 标识。

```json
{
  "id": "vpn1",
  "name": "VPN1",
  "kind": "url",
  "url": "https://example.com/sub",
  "format": "auto",
  "headers": {"User-Agent": "..."},
  "prefix": "[VPN1] ",
  "include": "",
  "exclude": "",
  "pseudo_filter": [],
  "disable_pseudo_filter": false,
  "hosts": "merge",
  "enabled": true,
  "timeout_ms": 6000,
  "last_status": "ok",
  "last_error": "",
  "last_fetched_at": "..."
}
```

固定内容源没有 URL，列表摘要只报告正文大小，详情返回正文：

```json
{
  "id": "fixed",
  "name": "固定内容",
  "kind": "content",
  "content_bytes": 2872,
  "format": "yaml",
  "prefix": "[固定内容] ",
  "enabled": true,
  "last_status": "never"
}
```

- `content` 与 `url` 二选一且互斥：同时提交返回 422 `SOURCE_LOCATION`；更新时提交 `url: ""` 与 `content` 可把位置类型从订阅链接切换为固定内容（反向同理）。
- 列表接口不返回 `content`/headers 原值；固定内容源只返回 `kind: "content"` 与 `content_bytes`，详情接口返回 `content`。
- `last_status`: `ok` / `stale` / `error` / `never`；固定内容源没有拉取概念，保持 `never`，列表按 `kind` 展示“无需刷新”。

### 端点

| 方法/路径 | 说明 |
|---|---|
| `GET /api/sources` | 列表（元数据摘要，不读也不返回正文） |
| `POST /api/sources` | 创建；ID 可省略由服务生成 |
| `GET /api/sources/:id` | 详情（含正文与 headers） |
| `PATCH /api/sources/:id` | 更新；ID 不可变 |
| `DELETE /api/sources/:id` | 删除；被 profile 引用返回 409 |
| `POST /api/sources/test` | 用草稿测试拉取/解析，不落库 |
| `POST /api/sources/:id/fetch` | 刷新源缓存并返回测试摘要；固定内容源只解析保存正文 |

### 固定内容源语义

- **无网络**：`source test`、`fetch`、预览/刷新/订阅生成都直接解析保存的 `content`，不访问任何 URL，也不读写 fetch cache。
- **无缓存/过期状态**：没有 ETag/Last-Modified 条件请求与 stale 回退；不会产生 `SRC_FETCH_CACHE`、`SRC_FETCH` 诊断。
- **fetch 响应**：成功时返回解析摘要，`kind: "content"`、`refreshed: false`、`ok` 与解析结果一致；不修改源的 `last_status`/`last_fetched_at`。
- **大小限制**：正文上限沿用 `fetch_max_body_bytes`（默认 10MiB）。创建/更新/测试超限返回 422 `SOURCE_CONTENT_SIZE`；已存定义被调低设置后超限时，测试/拉取/生成返回 error 诊断 `SRC_CONTENT_SIZE`，不截断内容。

### `POST /api/sources/test`

请求为 Source DTO（无需 ID）。响应：

```json
{
  "ok": true,
  "kind": "content",
  "refreshed": false,
  "nodes": {"total": 141, "types": {"anytls": 141}},
  "domains": ["node.example.com"],
  "resolver": {
    "servers": ["https://dns.example.com/dns-query"],
    "origin": "nameserver",
    "warnings": []
  },
  "hosts": [],
  "ignored": ["proxy-groups", "rules", "sniffer"],
  "diagnostics": []
}
```

- 解析失败 `ok:false` + diagnostics，HTTP 200；请求格式错误 400。

## 路由

### DTO

列表项只有计数摘要与 `refreshable`（是否可从保存的 INI URL 来源同步）：

```json
{
  "id": "acl4ssr",
  "name": "ACL4SSR DIY",
  "counts": {"groups": 55, "rulesets": 47, "rules": 651},
  "refreshable": true,
  "created_at": "...",
  "updated_at": "..."
}
```

详情在列表摘要之外返回原生模型文本，以及同一份模型解析出的结构化摘要。`groups`/`rulesets`/`rules` 与 `model` 始终来自同一次解析：已存模型解析失败时返回 422 `ROUTING_INVALID` 与真实解析诊断，不返回半成品摘要。

```json
{
  "id": "acl4ssr",
  "name": "ACL4SSR DIY",
  "model": "version: 1\n...",
  "counts": {"groups": 1, "rulesets": 2, "rules": 2},
  "groups": [
    {
      "name": "🇺🇸 美国节点",
      "type": "url-test",
      "members": [{"kind": "match", "value": "(美国|US)"}],
      "url": "https://cp.example.test/generate_204",
      "interval": 300,
      "tolerance": 50
    }
  ],
  "rulesets": [
    {
      "group": "🚀 SubProxy",
      "kind": "url",
      "url": "https://example.test/Siliconeer.list",
      "format": "auto",
      "interval": 0
    },
    {"group": "🚀 SubProxy", "kind": "inline", "inline": ["DOMAIN-SUFFIX,inline.example.test"]}
  ],
  "rules": ["DOMAIN-SUFFIX,example.test,🚀 SubProxy", "MATCH,🚀 SubProxy"],
  "compile_options": {"enable_rules": true, "overwrite_base_rules": true},
  "refreshable": true,
  "import_source": {
    "refreshable": true,
    "entry": "https://raw.githubusercontent.com/o/r/main/main.ini",
    "urls": ["https://raw.githubusercontent.com/o/r/main/override.ini"],
    "layers": []
  },
  "created_at": "...",
  "updated_at": "..."
}
```

- `groups[].members` 是声明式成员选择器（`kind` + `value`），不是展开后的节点列表；展开结果只能通过 `test-group` 按 Profile 节点池计算。组参数 `url`/`interval`/`timeout`/`tolerance`/`strategy`/`hash_key` 按需出现。
- `rulesets[].kind` 是单一来源类型：`url`/`geosite`/`geoip`/`inline`；`inline` 携带内联规则行，其余来源只有引用字段。规则集在 Profile 生成时按已批准内容展开为内联 `rules`，不生成 rule-providers。
- `rules` 是路由模型的显式规则字符串，按模型顺序；`MATCH` 唯一且最后。
- `import_source` 只在 routing 来自 INI 导入时返回；`entry`/`urls`/`layers` 是安全展示：URL 展示 `scheme://host/path` 以便识别实际同步的 INI 文件，不含凭据、query 与 fragment；原 URL 带查询参数时只以 `?<redacted>` 标记存在，不显示参数名与值；上传/粘贴/本地引用只展示文件名；单条展示最长 200 字节。`reason` 在不可刷新时说明原因；不可刷新来源中的 URL 同样展示 `scheme://host/path`。原生 routing 不返回该字段。
- `refreshable` 是来源是否可同步的摘要；原生 routing 与上传/zip/粘贴/本地路径的快照导入为 `false`。

### 端点

| 方法/路径 | 说明 |
|---|---|
| `GET /api/routings` | 列表（计数摘要，轻量） |
| `POST /api/routings` | 创建（model 或 import_id）；带 `routing_id` 时整体替换现有路由 |
| `GET /api/routings/:id` | 详情（model + 结构化摘要） |
| `PATCH /api/routings/:id` | 更新 model |
| `DELETE /api/routings/:id` | 删除；被 profile 引用返回 409 |
| `POST /api/routings/import/preview` | INI 导入预览；带 `target_routing_id` 时返回重新导入 diff |
| `POST /api/routings/:id/test-group` | 组匹配试算（完整匹配节点列表） |
| `POST /api/routings/:id/refresh` | 从保存的 INI URL 来源同步：重新遍历并拉取整棵导入树，返回与当前 routing 的 diff；不修改 routing |

### `POST /api/routings/import/preview`

Content-Type 二选一：

- `multipart/form-data`：`entry`、`file[]`、`zip`、`layer[]`、`url[]`、`target_routing_id`。
- `application/json`：

```json
{
  "entry": "main.ini",
  "layers": [{"name": "base", "content": "..."}],
  "files": {"snippets/groups.txt": "..."},
  "urls": ["https://example.com/extra.ini"],
  "import_root": "main",
  "target_routing_id": "acl4ssr"
}
```

`target_routing_id` 可选：非空表示重新导入，服务端读取该 routing 并把导入模型与现有模型做 diff；为空或不传为新建模式。

`entry` 可省略：有 `layers` 时第一个 layer 作为入口；没有 `layers` 时第一个 `urls` 作为入口，其余 URL 按数组顺序作为入口之前的层，每个 URL 只拉取一次。纯 URL 导入不需要 `import_root`，URL 内的相对引用按 URL 所在目录解析，URL 拉取仍受 SSRF 校验；同一语义对 multipart 的 `url[]` 生效。URL 拉取与源拉取共用同一边界：配置 `github_mirror_prefix` 且 host 命中 `github_mirror_targets` 时 GitHub 文件 URL 的实际请求为「前缀 + 原始 URL」，导入引用标识与 ImportTree 仍是原始 URL。

每次导入预览都从入口完整解析一次导入树，不复用上一次导入的树或正文：整文件 `import`/`include`/`imports`、条目级 `!!import:` 片段与原生 YAML `imports` 都会递归拉取。所有 import URL 拉取请求带 `Cache-Control: no-cache` 与 `Pragma: no-cache`，HTTP transport 禁用 keep-alive；这组请求头只作用于导入边界，不改变源或规则集的 ETag/Last-Modified 条件缓存语义。

响应：

```json
{
  "import_id": "...",
  "routing": {
    "model": "version: 1\n...",
    "counts": {"groups": 55, "rulesets": 46, "rules": 1},
    "groups": [{"name": "🚀 SubProxy", "type": "select",
                "members": [{"kind": "all", "value": "true"}]}],
    "rulesets": [{"group": "🚀 SubProxy", "kind": "url",
                  "url": "https://example.com/Siliconeer.list", "format": "auto", "items": 0}],
    "rules": [{"rule": "MATCH,🐟 Default", "type": "MATCH"}]
  },
  "tree": {"ref": "main.ini", "kind": "entry", "source": "file", "hash": "...", "items": 106, "children": []},
  "report": {"groups": 55, "rulesets": 46, "rules": 1, "duplicates": [],
             "unsupported": [{"severity": "warning", "code": "INI013", "message": "..."}],
             "diagnostics": []},
  "diff": {
    "target_routing_id": "acl4ssr",
    "changed": true,
    "summary": {
      "groups": {"added": 1, "removed": 1, "modified": 0, "reordered": false},
      "rulesets": {"added": 0, "removed": 0, "modified": 1, "reordered": false},
      "rules": {"added": 3, "removed": 2, "modified": 0, "reordered": false},
      "compile_options": {"added": 0, "removed": 0, "modified": 0, "reordered": false},
      "node_ops": {"added": 0, "removed": 0, "modified": 0, "reordered": false},
      "total": {"added": 4, "removed": 3, "modified": 1, "reordered": false}
    },
    "changes": [
      {"kind": "groups", "op": "remove", "name": "旧组"},
      {"kind": "rulesets", "op": "modify", "name": "Proxy -> https://example.com/rules.list",
       "before": "{\"group\":\"Proxy\",\"url\":\"https://example.com/rules.list\",\"format\":\"clash-domain\"}",
       "after": "{\"group\":\"Proxy\",\"url\":\"https://example.com/rules.list\",\"format\":\"classical\"}"},
      {"kind": "rules", "op": "add", "name": "DOMAIN,new.example.com,Proxy"}
    ]
  },
  "diagnostics": []
}
```

- 不传 `target_routing_id` 时不返回 `diff`；目标不存在返回 404 `ROUTING_NOT_FOUND`；目标模型不可解析返回 422 `ROUTING_INVALID`。
- diff 是模型级摘要：组按名称匹配，规则集按“目标组 + 规则集来源（url/geosite/geoip/inline）”匹配，规则按文本匹配；`changes` 按组、规则集、规则、编译选项、节点操作的顺序输出，`op` 为 `add`/`remove`/`modify`，`before`/`after` 是修改项的紧凑 JSON。`reordered` 表示该集合只有顺序变化。`node_ops` 也在 diff 中，因为替换会覆盖它。
- `routing` 是路由中间模型：`model` 是原生 routing YAML，`groups`/`rulesets`/`rules` 是同一模型的结构化摘要，供 UI 直接展示。规则集来源保留为 `rulesets[].kind`（`url`/`geosite`/`geoip`/`inline`）与 `url`/`geosite`/`geoip` 字段，规则集内容不在预览阶段展开；最终配置生成（Profile 预览/订阅）时才按已批准内容内联为 `rules`，最终 mihomo 配置不含规则集 URL，也不生成 rule-providers。
- `routing`/`tree`/`report` 只在转换成功时返回：`tree`/`report` 是结构化的 ImportTree/ImportReport。导入失败仍返回 200 + diagnostics + `import_id: null`，不携带半成品模型；请求格式错误 400。
- `import_id` 只能提交一次；提交失败后需要重新预览。

### `POST /api/routings`（import 提交）

- 新建：`{"import_id": "...", "name": "..."}` 返回 201。也可直接带 `model`。
- 重新导入或确认同步：`{"import_id": "...", "routing_id": "acl4ssr"}` 返回 200，整体替换该 routing 的 `model` 与 `import_meta`（含新的导入来源描述），保留 ID 与名称；替换会丢失旧模型的全部手工修改，不保留历史版本。
- `routing_id` 必须搭配 `import_id`，否则 400 `IMPORT_REQUIRED`；同时给出不同 `id` 与 `routing_id` 返回 400 `ROUTING_ID_CONFLICT`；目标不存在返回 404 `ROUTING_NOT_FOUND`。
- 创建与替换都先校验模型再落库；替换是单条原子 UPDATE，失败时不修改现有 routing。

### 导入来源与 `POST /api/routings/:id/refresh`

导入提交在 routing 的 `import_meta` 中保存 `tree`、`report` 与 `source` 来源描述：

- URL 入口 + URL 层（含 URL-only 的第一个 URL 作入口、其余作层）是可刷新来源：`source.refreshable=true`，保存可重新拉取的入口 URL 与 URL 层，并沿用导入时的 URL-only 入口提升语义。来源只保存入口与 URL 层引用，不保存导入正文或子树；刷新从入口重新解析，不使用旧 `tree` 作为缓存。
- 含上传文件、zip、粘贴/内联层、本地引用、`import_root` 或非 URL 层的导入是快照：`source.refreshable=false` 并记录 `reason`；不保存 INI 正文或本地内容，`entry`/`urls`/`layers` 只保存安全展示形式（URL 为 `scheme://host/path`，带查询参数时追加 `?<redacted>`）。
- 旧 routing 兼容：`import_meta` 只有 `tree` 且根节点为 URL（`kind=entry`、`source=url`）时，以树根 URL 作为来源；树中 `kind=layer` 的 URL 子节点一并恢复为 URL 层。出现非 URL 层、非 URL 入口，或旧树中的 URL 凭据已被脱敏时不可刷新。
- `POST /api/routings/:id/refresh`（无请求体，需会话与 CSRF）：读取保存的来源，使用**当前设置**（`github_mirror_prefix`、`github_mirror_targets`、`allow_private_sources`）重新拉取并走与导入相同的 legacyini 解析，返回与 import preview 同构的 `import_id`/`routing`/`tree`/`report`/`diff`/`diagnostics`；`diff.target_routing_id` 恒为当前 routing。本端点只创建待提交预览，不修改 routing。
- 刷新会重新遍历整棵导入树：保存的 URL 入口与 URL 层之外，入口及其子文件中的整文件 `import`/`include`/`imports`、条目级 `!!import:` 片段与原生 YAML `imports` 都会重新拉取；即使入口正文未变，子文件、片段或 YAML import 的变化也会进入 diff 与新的 `tree`。
- 上游不可达或 INI 非法：返回 200 + `import_id: null` + 真实 `diagnostics`（如 `INI009`/`INI007`），不产生可提交的半成品，routing 保持不变；`.[]DIRECT` 兼容告警（`INI015`）与其他解析告警照常返回。
- 上游内容与当前模型一致：`diff.changed=false`，仍返回 `import_id`（提交路径不变）与本次重新遍历的完整 `tree`；UI 明确显示“已重新遍历 N 个导入节点，上游内容与当前 routing 一致”（N 为 `tree` 节点总数）且不要求替换。
- 不可刷新（原生 routing 或快照导入）返回 409 `ROUTING_NOT_REFRESHABLE`，`message` 带保存的原因；routing 不存在返回 404 `ROUTING_NOT_FOUND`；当前模型不可解析返回 422 `ROUTING_INVALID`。
- 确认替换继续调用 `POST /api/routings` 的 `{import_id, routing_id}`：整体替换模型与 `import_meta`（含新的来源描述），保留 ID 与名称；失败不修改 routing。替换成功后不自动刷新 Profile 当前配置，仍由之后的 Profile 预览或订阅重新生成。
- 手动触发与缓存：刷新只由管理员在路由编辑器或列表入口手动触发，不轮询、不随 Profile 生成自动执行；import 请求携带 `Cache-Control: no-cache` 与 `Pragma: no-cache`，但 GitHub 镜像或上游 CDN 仍可能忽略 revalidate 头并返回旧缓存。配置了 GitHub 镜像时，同步 Modal 提示镜像缓存可能延迟（不阻断同步）；若未看到预期变更，可稍后重试或检查镜像设置。源与规则集的条件缓存语义不受影响。
- 安全：保存的 URL 仅用于重新拉取（可能包含账号、query token 与 fragment），不出现在日志、错误响应或 `import_source` 展示中；`import_source` 与 ImportTree 只展示 `scheme://host/path` 的安全形式，`import_source` 以 `?<redacted>` 标记被隐藏的查询参数。同步仍走导入时的 SSRF 与 GitHub 镜像规则，镜像只改变实际请求目标。

### `POST /api/routings/:id/test-group`

```json
{"profile_id": "router", "group": "🇭🇰 香港节点"}
```

响应：

```json
{
  "group": "🇭🇰 香港节点",
  "total": 12,
  "nodes": ["[VPN1] 🇭🇰 香港 01", "[VPN1] 🇭🇰 香港 02"],
  "members": [
    {"kind": "match", "value": "(港|HK)", "count": 12, "sample": ["[VPN1] 🇭🇰 香港 01"]}
  ]
}
```

- 需要 `profile_id` 以确定源顺序与节点池；试算只展开组，不生成完整配置、不写任何状态。
- `nodes` 是完整匹配节点名列表（展开顺序）；`members` 保留每个成员的匹配数与有界样例。
- `total` 是有效匹配节点数；空展开按 0 计，`nodes` 为空数组，不把编译器的 DIRECT 回退当作匹配节点。

## Profile

### DTO

```json
{
  "id": "router",
  "name": "路由器",
  "source_ids": ["vpn1", "vpn2"],
  "routing_id": "acl4ssr",
  "base": "mixed-port: 7890\n...",
  "output": {
    "mode": "inline",
    "provider": {"interval": 3600, "health_check": false}
  },
  "enabled": true,
  "subscription_url": "https://sub.example.com/sub/router.yaml?token=...",
  "current": {
    "generation": "...",
    "status": "published",
    "stale": false,
    "updated_at": "...",
    "diagnostics": []
  }
}
```

### 端点

| 方法/路径 | 说明 |
|---|---|
| `GET /api/profiles` | 列表 |
| `POST /api/profiles` | 创建 |
| `GET /api/profiles/:id` | 详情 |
| `PATCH /api/profiles/:id` | 更新 |
| `DELETE /api/profiles/:id` | 删除并清理当前配置/provider |
| `POST /api/profiles/:id/preview` | 生成预览，不发布 |
| `POST /api/profiles/:id/refresh` | 生成、校验、发布 |
| `GET /api/profiles/:id/base` | 读取原始 Base 覆盖、有效 DNS/GeoIP 配置与默认值 |
| `PATCH /api/profiles/:id/base` | 结构化更新 DNS/GeoIP；null 删除覆盖；422 `BASE_MANAGED_DNS` / `BASE_INVALID` / `BASE_DNS_MODEL_MANAGED` |
| `GET /api/profiles/:id/dns` | 读取 Profile DNS 模型、有效高级 DNS 字段与派生/告警信息 |
| `PUT /api/profiles/:id/dns` | 保存完整 DNS 模型与高级 DNS 编辑；422 `DNS_MODEL_INVALID` / `BASE_INVALID` / `BASE_MANAGED_DNS` |

- profile 可停用；停用只影响生成类操作：`preview`、`refresh` 以及订阅/provider 请求返回 409 `PROFILE_DISABLED` 并带说明诊断，读取与编辑不受影响。
- Profile 创建/更新（Raw `base`）、预览草稿与 Base PATCH 均不得包含 `dns.proxy-server-nameserver` 或 `dns.proxy-server-nameserver-policy`；出现时返回 422 `BASE_MANAGED_DNS`，提示这两个字段由系统按源自动生成。
- Profile 已有 DNS 模型时，模型接管 `nameserver`、`fallback`、`default-nameserver`、`direct-nameserver`、`nameserver-policy`：Raw `base` 保存与 Base PATCH 若仍写入这五个字段（即使值为 `null`），返回 422 `BASE_DNS_MODEL_MANAGED`；旧 Profile（无模型）保持原有 Base 行为。首次保存 DNS 模型会把 Base 中的这五个字段移除，之后不再并存。

### `POST /api/profiles/:id/preview`

请求可带草稿：

```json
{"profile": { /* Profile DTO 子集 */ }}
```

- 省略 body 使用已保存 profile。
- 停用 profile 的预览返回 409 `PROFILE_DISABLED`；草稿把 `enabled` 改为 true 时按启用后的定义生成。
- 响应 200：

```json
{
  "ok": true,
  "generation": "g-...",
  "config": "mixed-port: 7890\n...",
  "diagnostics": [],
  "dns_matrix": [
    {"source": "vpn1", "domain": "node.example.com", "servers": ["..."], "origin": "self-deref", "conflicts": []}
  ],
  "references": [
    {"from": "dialer-proxy", "to": "旧组", "status": "rewritten"}
  ],
  "providers": [
    {"source_id": "vpn1", "url": "", "bytes": 1234, "hash": "...", "valid": true}
  ],
  "stale": false,
  "validation": {
    "output_mode": "inline",
    "internal_ok": true,
    "mihomo_ok": true,
    "mihomo": {
      "version": "1.19.34",
      "exit_code": 0,
      "timed_out": false,
      "output": "configuration file test is successful",
      "duration_ms": 118
    },
    "checked_at": "2026-01-02T03:04:05Z",
    "generation_ms": 42,
    "internal_ms": 6,
    "diagnostics": []
  }
}
```

- 校验失败 `ok:false`，仍返回 200 + diagnostics；请求非法 400/422。
- `validation` 是候选校验的分阶段报告，字段与语义：
  - `output_mode`：`inline` 或 `providers`，决定是否存在第 4 阶段。
  - `internal_ok`：内部语义校验（YAML/结构/引用/DNS/provider 结构）是否通过；失败时 mihomo 阶段不运行。
  - `mihomo`：一次 `mihomo -t` 的观测结果（`version`/`exit_code`/`timed_out`/`output`/`duration_ms`）；`output` 已截断。
  - `mihomo_ok`：mihomo 阶段是否通过；未运行时为 `false` 且 `mihomo` 不带版本/输出。
  - `provider_mihomo`：provider 模式的第 4 阶段（provider 合成校验）结果；inline 模式缺席，未运行也缺席。
  - `checked_at`、`generation_ms`、`internal_ms`：校验时间与各阶段耗时（毫秒）。
  - `diagnostics`：校验阶段产生的诊断；失败时从这里与顶层 `diagnostics` 都能看到真实原因。
  - 生成在进入校验前失败时整个 `validation` 缺席，客户端据此显示“未运行验证”，不把它当作通过或失败。
- 预览只读：不写 `current_configs`、不触发发布；页面不得用预览结果推断已发布。
- 预览候选不是已发布 generation：`providers[].url` 恒为空，`source_id`/`bytes`/`hash`/`valid` 元数据保留；可访问的 provider URL 只在刷新或订阅发布后由 provider 端点提供。

### `POST /api/profiles/:id/refresh`

无请求体。响应 200：

```json
{
  "status": "published",
  "generation": "...",
  "current_generation": "...",
  "stale": false,
  "diagnostics": [],
  "validation": { "output_mode": "inline", "internal_ok": true, "mihomo_ok": true, "mihomo": {"version": "1.19.34", "exit_code": 0, "timed_out": false, "output": "configuration file test is successful", "duration_ms": 118}, "checked_at": "...", "generation_ms": 42, "internal_ms": 6, "diagnostics": [] }
}
```

- `status`: `published` / `failed` / `stale`。
- `validation` 与预览响应同构；生成失败未进入校验时缺席。发布门语义不变：`internal_ok` 与 `mihomo_ok`（provider 模式再加 `provider_mihomo`）都通过才写 `current_configs`。
- 停用 profile 的刷新返回 409 `PROFILE_DISABLED`。
- 刷新失败仍返回 200 + diagnostics；有当前配置时保留并标记 stale，没有当前配置时订阅端点返回 503。
- 上游超时作为诊断返回，不改变当前配置。

### `GET /api/profiles/:id/base`

返回 Profile Base 的原始覆盖与结构化有效视图：

```json
{
  "profile_id": "router",
  "base": "mixed-port: 7890\ndns:\n  nameserver: [...]\n",
  "dns": {
    "effective": {
      "enable": true,
      "listen": "",
      "ipv6": false,
      "enhanced-mode": "fake-ip",
      "fake-ip-range": "198.18.0.1/16",
      "fake-ip-filter": ["+.lan", "*.local"],
      "use-hosts": true,
      "respect-rules": false,
      "default-nameserver": ["223.5.5.5", "119.29.29.29"],
      "nameserver": ["https://dns.alidns.com/dns-query", "https://doh.pub/dns-query"],
      "fallback": [],
      "fallback-filter": {"geoip": true, "geoip-code": "CN", "ipcidr": [], "domain": []},
      "nameserver-policy": {}
    },
    "overrides": {"nameserver": ["https://dns.alidns.com/dns-query"]},
    "defaults": { "...": "同 effective 字段全集，来自内置模板与 mihomo 默认值" }
  },
  "geoip": {
    "effective": {
      "geodata-mode": false,
      "geodata-loader": "memconservative",
      "geo-auto-update": false,
      "geo-update-interval": 24,
      "geox-url": {
        "geoip": "https://github.com/MetaCubeX/meta-rules-dat/releases/download/latest/geoip.dat",
        "geosite": "https://github.com/MetaCubeX/meta-rules-dat/releases/download/latest/geosite.dat",
        "mmdb": "https://github.com/MetaCubeX/meta-rules-dat/releases/download/latest/geoip.metadb",
        "asn": "https://github.com/MetaCubeX/meta-rules-dat/releases/download/latest/GeoLite2-ASN.mmdb"
      }
    },
    "overrides": {},
    "defaults": { "...": "mihomo v1.19.34 内核默认值" }
  },
  "managed_dns": {
    "keys": ["dns.proxy-server-nameserver", "dns.proxy-server-nameserver-policy"],
    "ignored": []
  }
}
```

- `effective` 是默认值被 Base 覆盖后的有效值；`overrides` 只含 Base 中显式出现的可编辑字段；`defaults` 为内置模板（DNS）或 mihomo 内核（GeoIP）默认值。Profile 已有 DNS 模型时，模型-owned 字段以 `GET /api/profiles/:id/dns` 为准；本视图的 `effective` 不混入模型值。
- DNS 默认值来自内置模板，模板未定义的字段取 mihomo DNS 默认；GeoIP 默认值取 mihomo v1.19.34：`geodata-mode=false`（标准构建）、`geodata-loader=memconservative`、`geo-auto-update=false`、`geo-update-interval=24` 及上表四个 `geox-url`。
- `dns.effective` / `dns.overrides` / `dns.defaults` 不包含 `proxy-server-nameserver` 与 `proxy-server-nameserver-policy`，不存在可编辑入口。历史 Base 中残留这两个字段时，`managed_dns.ignored` 列出它们，生成阶段忽略并告警。
- `fallback-filter` 可编辑 `geoip`、`geoip-code`、`geosite`（geosite code 列表）、`ipcidr`、`domain`；未知子字段保留在 Raw Base 中。`geoip` 是 GeoIP 结果判断开关：开启时主 DNS 返回的 IP 不属于 `geoip-code` 地区（LAN/私有地址除外）时改用 `fallback` 组，关闭时忽略 `geoip-code`；因此仅 `geoip=true` 时要求 `geoip-code` 非空，`geoip=false` 时允许空字符串。
- 未知 DNS 字段与未知顶层段保留在 `base` 原文中，不出现在可编辑视图；PATCH 不会丢失它们。
- 已存 Base YAML 非法，或可编辑字段类型/值非法时返回 422 `BASE_INVALID`，`details` 使用 `CFG_YAML`、`BASE_DNS_INVALID`、`BASE_GEOIP_INVALID`。

### `PATCH /api/profiles/:id/base`

请求只包含要修改的段/字段：

```json
{
  "dns": {
    "nameserver": ["https://doh.example.com/dns-query"],
    "fake-ip-filter": ["+.lan", "*.local"],
    "fallback-filter": {"geoip": false, "ipcidr": ["203.0.113.0/24"]},
    "nameserver-policy": {"example.com": ["https://doh.example.com/dns-query"]}
  },
  "geoip": {
    "geodata-loader": "standard",
    "geo-auto-update": true,
    "geo-update-interval": 12,
    "geox-url": {"geoip": "https://geo.example.com/geoip.dat", "mmdb": null}
  }
}
```

- 只修改请求中出现的字段；省略的字段/段不变。字段值为 `null` 表示删除 Base 覆盖并回退到模板/内核默认；`fallback-filter`、`geox-url` 对象按子字段合并（未提供的子字段与未知子字段保留），`nameserver-policy` 对象整体替换，传 `null` 删除整个映射。
- 响应 200 返回更新后的 `ProfileBaseView`（字段同 GET），其中 `base` 为更新后的 Raw YAML；Profile 详情同步反映新 `base`；随后自定义 `mihomo -t` 校验与发布仍由 preview/refresh 触发。
- 其他 Base 段、未知顶层段、未知 DNS 字段与注释/字段顺序在结构化保存中保留；Base 使用别名或合并键时回退为解码后的稳定重编码（未知字段仍保留）。
- 校验失败返回 422 `BASE_INVALID`，`details` 使用 `BASE_DNS_INVALID` / `BASE_GEOIP_INVALID`（字段路径在 `location.field`）：
  - DNS：`enhanced-mode` 仅 `fake-ip`/`redir-host`；`fake-ip-range` 为 IPv4 CIDR；`listen` 为 `host:port` 或空；`default-nameserver` 为纯 IP 或 `system`；`nameserver`/`fallback` 为受支持的 DNS 服务器语法；`fallback-filter.geoip` 为布尔、`geoip-code` 为字符串（`geoip=true` 时非空，`geoip=false` 时忽略并允许空值）、`geosite` 为 geosite code 列表、`ipcidr` 为 CIDR、`domain` 为非空域名模式；`nameserver-policy` 键合法（精确域名、`+.suffix`、`.suffix`、`geosite:`、`rule-set:`）且去重后唯一、每个值至少一个服务器；有效 `enable=true` 时 `nameserver` 非空且 `default-nameserver` 非空。
  - GeoIP：`geodata-loader` 为 `memconservative`/`standard`；`geo-update-interval` 为正整数；`geox-url` 四项为绝对 http(s) URL。
- `dns.proxy-server-nameserver` 或 `dns.proxy-server-nameserver-policy` 出现在请求中（即使值为 `null`），或历史 Base 中仍残留这两个字段时，返回 422 `BASE_MANAGED_DNS`；`details[].code` 同为 `BASE_MANAGED_DNS`，提示字段由系统按源自动生成。删除残留字段需通过 Raw（`PATCH /api/profiles/:id`）。
- Profile 已有 DNS 模型时，`dns` 中出现模型-owned 字段（`nameserver`、`fallback`、`default-nameserver`、`direct-nameserver`、`nameserver-policy`，即使值为 `null`）返回 422 `BASE_DNS_MODEL_MANAGED`（`details[].code` 同名，`location.field=dns.<field>`）；请改用 `PUT /api/profiles/:id/dns`。高级 DNS 字段（含 `fallback-filter.geosite`）仍可通过本端点编辑。
- 请求 JSON 非法或包含未知字段返回 400；profile 不存在返回 404；缺少会话 401；缺少 CSRF 403。结构化更新成功后仍执行现有 profile 校验（引用、provider 配置等）。

### `GET /api/profiles/:id/dns`

读取 Profile 的 DNS 模型与高级 DNS 字段：

```json
{
  "profile_id": "router",
  "source": "legacy",
  "model": {
    "version": 1,
    "sources": [
      {"id": "s1", "name": "Source 1", "server": "https://dns.alidns.com/dns-query"}
    ],
    "groups": [
      {"id": "nameserver", "name": "Nameserver", "sources": ["s1"]}
    ],
    "policy": {
      "nameserver_group": "nameserver",
      "fallback_group": "",
      "default_nameserver_group": "",
      "direct_nameserver_group": "",
      "rules": []
    }
  },
  "derived": true,
  "advanced": {
    "enable": true,
    "prefer-h3": false,
    "ipv6": false,
    "ipv6-timeout": 100,
    "use-hosts": true,
    "use-system-hosts": true,
    "respect-rules": false,
    "fallback-filter": {"geoip": true, "geoip-code": "CN", "geosite": [], "ipcidr": [], "domain": []},
    "fallback-lazy-query": false,
    "listen": "",
    "listen-routing-mark": 0,
    "enhanced-mode": "fake-ip",
    "fake-ip-range": "198.18.0.1/16",
    "fake-ip-range6": "",
    "fake-ip-filter": ["+.lan", "*.local"],
    "fake-ip-filter-mode": "blacklist",
    "fake-ip-ttl": 1,
    "cache-algorithm": "",
    "cache-max-size": 4096,
    "direct-nameserver-follow-policy": false
  },
  "managed": {
    "keys": ["dns.proxy-server-nameserver", "dns.proxy-server-nameserver-policy"],
    "ignored": []
  },
  "warnings": []
}
```

- `source`：`"model"`（读取已存储模型，`derived=false`）或 `"legacy"`（无模型，`derived=true`）。
- 无模型时从有效 Base DNS 派生只读模型：`nameserver`/`fallback`/`default-nameserver`/`direct-nameserver` 各成角色组，`nameserver-policy` 每个 key 成规则与组；source 按 server 去重、ID 稳定（`s1`、`s2`…），角色组 ID 固定为 `nameserver`/`fallback`/`default-nameserver`/`direct-nameserver`，policy 组为 `policy-1`…。派生不写库，保存（PUT）才落库并切换到模型模式。
- `advanced`：当前有效的高级 DNS 字段（模板/内核默认值叠加 Base 覆盖），外加 Base 中保留的未知 DNS 字段；不含模型-owned 与 proxy-server 字段。已知字段始终物化出现；未知字段按 Base 原值出现。
- `managed`：`keys` 列出始终由 `dnsfusion` 生成的字段；`ignored` 列出旧 Base 中实际残留并被忽略的字段。
- `warnings`：非阻断诊断；包括模型-owned 残留（`DNS_MODEL_BASE_IGNORED`）、受管字段忽略（`DNS_MANAGED_DNS_IGNORED`）、不可表达的旧 policy key（`DNS_MODEL_POLICY_KEY_SKIPPED`）、缺失 rule-provider（`DNS_MODEL_RULE_SET_MISSING`）、旧 nameserver 为空（`DNS_MODEL_NAMESERVER_EMPTY`）、存储模型无法编译（`DNS_MODEL_COMPILE`）。无模型时直接从有效 Base DNS 派生，`source=legacy`/`derived=true` 已表达该状态，不再发出派生 warning。
- 已存 Base YAML 非法、Base 高级 DNS 非法或无模型时模型-owned Base 字段非法返回 422 `BASE_INVALID`；已存模型非法返回 422 `DNS_MODEL_INVALID`。
- 模型存在时，模型-owned 字段以本端点的 `model` 为准；`/base` 的 `effective` 是遗留 Base 视图，不把模型值混入其中。

### `PUT /api/profiles/:id/dns`

请求携带完整模型与可选高级字段：

```json
{
  "model": {
    "version": 1,
    "sources": [
      {"id": "ali", "name": "AliDNS", "server": "https://dns.alidns.com/dns-query"},
      {"id": "ip", "name": "IP", "server": "223.5.5.5"}
    ],
    "groups": [
      {"id": "default", "name": "Default", "sources": ["ali"]},
      {"id": "pure", "name": "Pure IP", "sources": ["ip"]}
    ],
    "policy": {
      "nameserver_group": "default",
      "fallback_group": "",
      "default_nameserver_group": "pure",
      "direct_nameserver_group": "",
      "rules": [
        {"kind": "suffix_plus", "value": "example.test", "group": "default"},
        {"kind": "geosite", "value": "cn", "group": "default"}
      ]
    }
  },
  "advanced": {
    "prefer-h3": true,
    "fallback-filter": {"geoip": false, "geosite": ["gfw"]},
    "fake-ip-filter": ["+.lan", "+.custom.test"],
    "cache-max-size": null
  }
}
```

- `model` 必填；schema 严格（未知字段拒绝），校验失败返回 422 `DNS_MODEL_INVALID`，`details[].code=DNS_MODEL_INVALID` 且 `location.field` 指向 `model.*`（如 `model.policy.rules[0].value`、`model.policy.nameserver_group`、`model.sources[1].server`）。
- 模型校验：`version=1`；source/group 的 id 与 name 非空唯一；group sources 非空、存在且去重；角色与规则 group 存在；`nameserver_group` 必填；`fallback`/`default`/`direct` 角色为空时编译省略；规则 kind 仅 `domain`/`suffix_plus`/`suffix_dot`/`geosite`/`rule_set`；编译 key 为 domain 原值、`+.value`、`.value`、`geosite:value`、`rule-set:value`；重复 key 拒绝；source server 校验 URL 语法（`http`/`https` 允许 path/query，`udp`/`tcp`/`tls`/`quic`/`ts`/`et` 为 `host[:port]`；`system`/`dhcp`/`rcode` 及未知协议按语法校验）。`rule_set` 需要 Base `rule-providers` 存在同名项；`default-nameserver` 展开项必须为纯 IP 或 `system`。
- GeoIP 不是 nameserver-policy 的合法 key：`kind=geoip` 或 `geoip:` value 返回 `DNS_MODEL_INVALID`，hint 指向 `fallback-filter`（`geoip`/`geosite`）+ `fallback` 组。
- `advanced` 可省略或为 `null`（不修改高级字段）；对象内只修改出现的字段，`null` 删除该 Base 覆盖并回退模板/内核默认；未知 DNS 字段可写且原样保留；不得包含模型-owned 字段（422 `BASE_INVALID`，detail `BASE_DNS_MODEL_MANAGED`）或 `proxy-server-*`（422 `BASE_MANAGED_DNS`，`location.field=advanced.proxy-server-nameserver`）。已知高级字段校验失败返回 422 `BASE_INVALID`（detail `BASE_DNS_INVALID`，`location.field=advanced.<field>`；`fallback-filter` 子字段为 `advanced.fallback-filter.<field>`）。`fallback-filter.geosite` 为 geosite code 列表，可编辑；`fallback-filter.geoip` 为 GeoIP 结果判断开关，`geoip-code` 仅在 `geoip=true` 时要求非空，`geoip=false` 时忽略并允许空值（空值会原样保存）。
- 有效字段集：`enable`、`prefer-h3`、`ipv6`、`ipv6-timeout`、`use-hosts`、`use-system-hosts`、`respect-rules`、`fallback-filter`（`geoip`/`geoip-code`/`geosite`/`ipcidr`/`domain`）、`fallback-lazy-query`、`listen`、`listen-routing-mark`、`enhanced-mode`、`fake-ip-range`、`fake-ip-range6`、`fake-ip-filter`、`fake-ip-filter-mode`、`fake-ip-ttl`、`cache-algorithm`、`cache-max-size`、`direct-nameserver-follow-policy` 及未知字段。
- 保存：先把 `advanced` 合并进 Base DNS，并移除 Base 中 `nameserver`/`fallback`/`default-nameserver`/`direct-nameserver`/`nameserver-policy`，保留其他 Base 段、注释、字段顺序与未知 DNS 字段；模型与 Base 在同一次 profile 更新中落库。校验失败返回 422 且不修改存储、不改变当前已发布配置；成功后返回更新后的 `DNSView`（同 GET），后续预览/刷新/订阅才重新生成配置。
- 已存 Base 含 `proxy-server-*` 时返回 422 `BASE_MANAGED_DNS`（`location.field=dns.*`）。
- 请求 JSON 非法或包含未知顶层字段返回 400；profile 不存在返回 404；缺少会话 401；缺少 CSRF 403。

## 规则集

### `GET /api/rulesets/pending`

```json
{
  "items": [
    {
      "ruleset_id": "sha256:...",
      "url": "https://example.com/rules.list",
      "approved_hash": "...",
      "pending_hash": "...",
      "approved_bytes": 1234,
      "pending_bytes": 1300,
      "fetched_at": "..."
    }
  ]
}
```

### `GET /api/rulesets/:rulesetId/diff`

```json
{
  "ruleset_id": "...",
  "url": "...",
  "unified_diff": "--- approved\n+++ pending\n..."
}
```

- 内容过大时返回摘要与变更计数；完整 diff 由 UI 按需请求。

### `POST /api/rulesets/:rulesetId/approve`

- 200；pending 变为 approved，清除 pending。
- 404：ruleset 不存在或无 pending。

### `POST /api/rulesets/:rulesetId/reject`

- 200；丢弃 pending，approved 不变。

## 订阅与 provider

### `GET /sub/{profileId}.yaml?token=...`

- 请求驱动一次生成（与 refresh 同管线，按 profile singleflight 合并）：成功则原子发布新 generation 并返回该 YAML；失败时若有当前配置，继续服务当前配置并以 `X-SubFusion-Status: stale` 标记；无当前配置返回 503 与诊断。
- 200：mihomo YAML；`Content-Type: application/yaml`。
- Header：`ETag`、`Last-Modified`、`Cache-Control: no-cache`、`X-SubFusion-Status: fresh|stale`、`X-SubFusion-Generation`、`X-SubFusion-Generated-At`。
- token 无效 403；profile 不存在 404；profile 停用 409 `PROFILE_DISABLED`；无当前配置 503。
- 条件请求命中返回 304。

### `GET /p/{profileId}/{generationId}/{sourceId}.yaml?token=...`

- 200：provider YAML（`proxies:` 列表）；`Content-Type: application/yaml`。
- Header：`ETag`、`Last-Modified`、`Cache-Control: no-cache`、`X-SubFusion-Generation`。
- 只读当前 generation；旧 generation 或 source 不存在 404。
- token 无效 403；profile 停用 409 `PROFILE_DISABLED`。
- 条件请求命中返回 304。

## OpenAPI

- 管理 API 的契约源：[OpenAPI 规范](../api/openapi.yaml)。
- 构建期生成 TypeScript 类型；前端不手写重复 DTO。
- 订阅/provider 端点与 `/healthz` 不进入管理 OpenAPI；其格式由 [架构](../architecture/fusion-pipeline.md) 与本文约束。
- `pnpm --dir web check:api` 校验生成的 TypeScript 类型与 OpenAPI 一致；handler 与 schema 的漂移由 `go test ./...` 中的 Go 契约测试检查。

## 并发与冲突

- 同一 profile 的预览、刷新与订阅生成按 singleflight 合并；并发请求共享一次生成结果。
- 更新 profile/routing/source 不阻塞进行中的生成；生成使用开始时读取的快照。
- 删除被 profile 引用的 source/routing 返回 409；需先调整或删除 profile。
- profile 停用是状态冲突而非引用冲突：其生成类请求返回 409 `PROFILE_DISABLED`。
- 规则集批准/拒绝是事务操作；与生成并发时，下一次生成看到新 approved。
- 发布是原子的：订阅请求成功返回即已发布该 generation；失败时继续服务上一次 current 并标记 stale。
