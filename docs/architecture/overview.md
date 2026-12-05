# 系统全景与运行时

## 定位与边界

SubFusion 是一个单实例、单管理员的配置融合服务。它对外提供三类能力：

- **管理面**：认证、源/路由/Profile/设置管理、预览、规则集确认。
- **生成面**：按订阅请求实时拉取上游、生成 mihomo YAML、校验并原子替换当前配置。
- **分发面**：按 profile 提供订阅 YAML；provider 模式提供当前 generation 的节点内容。

系统不承担多租户、配置历史、定时调度、多客户端转换与地理数据管理。概念边界见 [软件概念](../concept.md)。

## 拓扑

```text
Browser (Ant Design SPA, static assets)
        │  HTTPS
        ▼
Reverse proxy (TLS, access boundary)
        │  loopback
        ▼
Go service ────────────── SQLite (current config, provider content, ruleset snapshots, cache)
   │
   ├── fetch upstream airport configs / rulesets (direct HTTP)
   ├── generate + validate (internal validator + mihomo -t subprocess)
   ├── /sub/{profileId}.yaml?token=...        subscription
   ├── /p/{profileId}/{generationId}/...     provider files
   └── /  + --web-dir                        static SPA (fallback to index.html)
```

## 职责与所有权

| 组件 | 职责 | 不承担 |
|---|---|---|
| Browser / SPA | 展示、表单编辑、预览呈现、订阅复制 | 不信源/路由/配置的业务真值；不直接访问上游；不保存敏感凭证 |
| Go HTTP 服务 | 认证与会话、CRUD、上游拉取、生成、校验、发布、provider、静态文件 | 不做多租户；不做定时任务；不做上游内容审查 |
| SQLite | 持久化源、路由、profile、当前配置、provider 内容、规则集快照、抓取缓存 | 不保存配置历史；不保存多份 provider generation |
| mihomo 二进制 | 作为校验子进程执行 `-t` | 不作为服务进程；不参与生成 |
| 反向代理 | TLS 终止、公网访问边界、基础访问控制 | 不承载业务鉴权与生成逻辑 |
| 上游机场/规则集 | 提供节点、DNS 上下文、规则集内容 | 其组/规则不直接成为最终路由 |

**所有权转移**：上游内容进入 Go 服务后，解析结果、节点映射、已确认规则集内容与当前配置归本系统所有；浏览器只持有表单草稿与展示状态。provider 内容归属当前 generation，换 generation 后旧 URL 不再提供。

## 运行时形态

- Go 单二进制运行；前端构建期产物放在独立静态目录，由 Go 以 `--web-dir` 提供，SPA 未知路径回退到 `index.html`。
- API、`/sub`、`/p` 路由优先于静态文件；静态目录缺失时管理面不可用，但 API 与订阅仍可独立工作。
- 服务端不运行 Node.js、SSR 或独立前端服务；Node 只出现在 CI/Docker 构建阶段。
- 构建产物不进入源码仓库；运行镜像包含 Go 二进制、`web/` 静态目录、mihomo 校验二进制与 geodata。
- 服务默认绑定回环地址，公网暴露由反向代理承担。
- 不运行后台刷新任务；源与规则集的拉取由订阅/预览/刷新请求驱动。

## 数据流与控制流

### 管理面

1. 管理员登录，获得会话与 CSRF 凭据。
2. 维护源、routing、profile、设置；读取抓取缓存与诊断。
3. 触发预览或刷新：Go 拉取上游 → 生成 → 校验 → 返回预览或发布当前配置。
4. 规则集内容变化时，管理员查看 diff 并批准/拒绝待确认内容。

### 订阅面

1. 客户端携带 profileId 与全局 token 请求订阅。
2. Go 校验 token 与 profile。
3. 按 profile 的有序源子集实时拉取源；规则集做条件拉取并比较 hash。
4. 规则集有新内容时进入 pending，生成继续使用已确认内容。
5. 生成 YAML，执行内部校验与 `mihomo -t`。
6. 校验通过则原子替换当前配置与 generation；失败则保留当前配置。
7. 返回当前 generation 的 YAML；provider 模式的主配置引用当前 generation 的 provider URL。

### Provider 面

provider 端点只读当前 generation 的节点内容；不触发重新生成。旧 generation 的 URL 返回 404。主配置与 provider 内容来自同一 generation，避免 DNS 作用域与节点内容错位。

## 状态与并发不变量

- 每个 profile 至多一份当前配置；替换是原子的，读取方不会看到半成品。
- 生成与发布按 profile 串行化；并发订阅请求合并为一次生成（singleflight）。
- 规则集内容、抓取缓存与当前配置的写操作使用 SQLite 事务；读取方只看到完整版本。
- 规则集"已确认内容"与"待确认内容"并存；生成只读已确认内容。
- provider 只保留当前 generation；generation 标识不可变。
- 全局订阅 token 是实例级凭据；轮换后所有旧订阅/provider URL 失效。
- 不保留配置历史；不提供回滚；失败时保持当前配置不变。

## 失败语义

| 场景 | 行为 |
|---|---|
| 源拉取超时/失败 | 使用当前配置；若该源已有缓存，生成可使用缓存内容并标记 stale |
| 规则集拉取失败 | 使用已确认内容；无已确认内容时生成失败 |
| 内部校验失败 | 不替换当前配置；返回诊断 |
| `mihomo -t` 失败 | 不替换当前配置；返回诊断 |
| 无当前配置且生成失败 | 订阅端点返回 503 与可诊断错误 |
| 规则集 pending | 生成继续，使用已确认内容；UI 显示待确认 |
| 旧 provider generation | 404 |
| token 无效/缺失 | 401/403，不泄露 profile 是否存在 |
| 请求路径/导入文件越界 | 拒绝并记录诊断，不读取越界内容 |

## 技术边界

- 服务端：Go；前端：React 19 + Ant Design 6.7.x + 官方图标；YAML/JSON/diff 编辑器：CodeMirror 6。
- UI 不写自研 CSS、主题、布局或自绘组件；只使用 AntD 组件与官方 reset.css。详见 [Web UI 架构](web-ui.md)。
- 依赖选择、测试、安全与文档规则见 [AGENTS.md](../../AGENTS.md)。

## 文档地图

- [领域模型](domain-model.md)：实体、关系、状态机与不变量。
- [配置融合流水线](fusion-pipeline.md)：源、节点、DNS、路由编译、校验与发布。
- [INI 导入与级联](legacy-ini.md)：ACL4SSR/subconverter INI 的导入语义。
- [Web UI 架构](web-ui.md)：AntD-only 管理台的结构与页面。
- [运行时接口、存储与鉴权](runtime-api-storage.md)：HTTP API、数据表、认证与 token。
- [安全与部署](security-deployment.md)：公网威胁模型、构建与运行边界。
