# 安全与部署

## 威胁模型

SubFusion 运行在公网，单管理员、单实例。系统按"外部输入不可信、公网默认不信任"设计。

| 资产 | 风险 |
|---|---|
| 管理员会话 | 暴力破解、会话劫持、CSRF |
| 全局订阅 token | 泄露导致所有订阅/provider 可被读取；查询参数进入访问日志 |
| 机场源凭证 | headers/cookies/URL userinfo 泄露到日志或仓库 |
| 上游内容 | 恶意 YAML、超大文件、重复键、路径穿越、zip bomb |
| 导入文件 | 越界读取、symlink 逃逸、zip slip、SSRF |
| 校验子进程 | 参数注入、资源耗尽、不可信二进制 |
| 数据库 | 明文数据泄露、未授权读取 |
| 构建链 | 依赖/镜像供应链风险 |

系统不把"内网"、"URL 只有持有者知道"或"单用户"作为安全边界。

## 信任边界

```text
Untrusted: Browser / Upstream sources / Import files / Ruleset URLs
Trusted boundary: Reverse proxy → Go service
Internal: SQLite + /data, mihomo validation subprocess
```

- 浏览器只通过反向代理访问；管理员会话不落到静态资源或订阅端点。
- 反向代理负责 TLS 终止与公网访问控制；Go 默认只监听回环地址。
- 上游内容、导入文件与规则集 URL 都是不可信输入，必须在进入解析前做边界校验。
- mihomo 只作为固定路径的校验子进程，不接受用户拼接的命令行。

## 身份与访问

### 管理员

- 单管理员；密码 Argon2id 哈希存储。
- 会话 token 随机生成；DB 存哈希；Cookie 为 HttpOnly、Secure、SameSite=Lax。
- 变更类请求必须带 CSRF token；CSRF 与会话绑定。
- 登录限速与失败退避；改密后失效所有会话。
- 生产环境不暴露调试/测试端点、不返回堆栈、不泄露内部路径。

### 订阅 token

- 实例级单 token；通过查询参数携带。
- 比较使用常量时间；无效 token 不泄露 profile 存在性。
- token 轮换是实例级操作，旧 URL 立即失效。
- 查询参数会进入访问日志；反向代理应关闭或脱敏查询字符串，应用日志不记录 token 原值。

### 网络面

- Go 服务默认绑定 `127.0.0.1`；公网入口只由反向代理暴露。
- 生产环境最小监听面：管理 API、订阅、provider、静态资源、健康检查；不开放调试端口。
- 健康检查只返回最小状态，不返回配置、token 或内部路径。

## 输入与资源边界

### 上游拉取

- 源/规则集 URL 默认禁止私网、回环、链路本地与云元数据地址；仅在设置显式允许时放开。
- 只允许 http/https；重定向上限 10；超时 20s；响应体大小上限；拒绝非预期 content-type 之外的二进制。
- 每源 headers/cookies 覆盖默认；默认对齐 Clash Verge Rev 稳定版 HTTP 头：
  - `User-Agent: clash-verge/v2.6.0`（设置可改）
  - `Accept: */*`
  - `Accept-Encoding: gzip`
  - URL userinfo → `Authorization: Basic ...`
- 只保证 header 集合与值，不保证顺序；不承诺 TLS/JA3/H2 指纹。
- 直连出口；不通过系统代理或上游节点抓取。
- GitHub 文件镜像前缀与替换范围共同决定镜像：只对范围内 host 的 GitHub 文件地址生效，实际请求为「前缀 + 原始 URL」；范围 host 精确匹配，拒绝 scheme/路径/端口/通配符，防止 `github.com.evil.test` 之类的后缀伪装。SSRF 校验作用于实际请求的 mirror 主机，镜像失败返回真实错误且不回退直连；抓取缓存键仍是原始 URL，前缀为空时整个功能关闭。

### 导入文件

- 本地导入路径限制在 `import_root`；规范化后禁止 `..` 越界、绝对路径逃逸与 symlink 逃逸。
- zip 解压禁止 zip slip；限制解压条目数、单文件大小与总大小。
- 文本内容限制大小、行数与嵌套深度；YAML 拒绝多文档、重复键与超深结构。
- 导入是显式操作；失败不修改当前 routing。
- 从保存来源同步时按当前设置的 SSRF 与 GitHub 镜像规则重新拉取；保存的 URL 仅用于服务端拉取，日志、错误、ImportTree 与 `import_source` 只展示安全形式（不含 userinfo/query/fragment；`import_source` 展示 `scheme://host/path` 与文件名，原 URL 带查询参数时只以 `?<redacted>` 标记存在；ImportTree 不显示参数），URL 中的访问 token 不进入响应。

### 校验子进程

- mihomo 路径由设置/环境提供，不使用用户输入拼接命令行；参数固定为 `-t -d <dir> -f <file>`。
- 校验在临时目录执行；超时 10s；失败只返回诊断，不影响服务进程。
- 校验二进制固定版本并附校验和；镜像内二进制不可由普通请求替换。
- geodata 由镜像预置；系统不下载/同步 geodata。

## 秘密与日志

- 代码、文档、提交、日志不出现密码、token、订阅 URL 凭证、源 headers 原值。
- 请求日志脱敏：查询参数、Authorization、Cookie、源 URL userinfo、GitHub 镜像前缀 userinfo。
- SQLite 明文是已接受的部署约束；通过卷权限、磁盘加密、主机访问控制降低风险。
- `/data` 仅服务账户可读写；容器以非 root 运行。
- 备份由外部运维负责；备份介质同样按敏感数据处理。

## 部署拓扑

```text
Internet
  │ HTTPS
Caddy/Nginx (TLS, access control)
  │ loopback
Go service ── /data/app.db (SQLite: current + provider + ruleset + cache)
  └── mihomo -t (validation subprocess)
```

- 反向代理负责证书、TLS 版本、基础访问控制；应用不内置 TLS/ACME。
- Go 服务不直接监听公网；如必须直连，需由部署方显式承担风险。
- 静态目录由 Go 以 `--web-dir` 提供；SPA 未知路径回退 `index.html`。
- 服务端无 Node.js 运行时；前端只是构建期产物。

## 构建与镜像

- 多阶段构建：Node/pnpm 构建 `web/dist`；Go 构建服务；运行镜像包含 Go 二进制、`web/`、mihomo、geodata。
- `dist` 不入库；运行镜像无 Node、无包管理器、无构建工具。
- 镜像以非 root 用户运行；根文件系统只读；`/data` 可写；不挂载 Docker socket，不使用特权模式。
- mihomo 固定版本、校验和与许可证声明；geodata 预置并随镜像更新。
- 依赖锁定；构建检查 CVE、许可证与供应链；不引入来源不明的二进制或脚本。
- 健康检查使用应用自身子命令或最小 HTTP 端点；不使用外部脚本。

## 失败与降级安全

| 场景 | 安全行为 |
|---|---|
| 上游不可用 | 使用当前配置；不使用未校验内容 |
| 校验失败 | 不替换当前配置；不暴露内部堆栈 |
| 导入失败 | 不修改 routing；返回诊断 |
| token 轮换 | 旧 URL 立即失效；不保留宽限 |
| 数据库写失败 | 不发布新 generation；保留当前配置 |
| 磁盘/权限异常 | 返回 5xx，不返回文件路径或密钥 |
| 旧 provider generation | 404，不回退到旧内容 |

## 安全不变量

- 公网入口只有反向代理；Go 默认回环监听。
- 管理会话与订阅 token 是两套鉴权域，互不替代。
- 外部输入在进入解析/执行前完成边界校验。
- 任何生成物只有通过内部校验与 `mihomo -t` 才能成为当前配置。
- 不保留配置历史与 provider 历史；减少泄露面。
- 秘密不落日志、不落文档、不落代码；SQLite 明文风险由部署环境承担。
- 运行时不依赖 Node.js；构建期 Node 不进入运行镜像。
