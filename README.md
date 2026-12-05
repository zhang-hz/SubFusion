# SubFusion

SubFusion 把多个机场的完整 mihomo 配置与用户自己的路由规则融合为一份可直接加载的 mihomo YAML。

它保证三件事：

- **DNS 作用域**：每个机场的节点域名继续由该机场自己的解析器解析，最终写入 `proxy-server-nameserver-policy`；同一域名被不同源要求不同解析器时生成失败并列出冲突。
- **规则权威**：策略组与规则只来自用户的 routing；机场配置只贡献节点、DNS 上下文与 hosts，机场自带的组和规则不进入最终路由。
- **配置有效**：输出必须同时通过内部语义校验与 `mihomo -t` 才成为当前配置；校验失败时保留已有当前配置，没有当前配置时订阅返回 503。

因此系统的核心是"节点 + DNS 作用域 + 用户路由"的语义融合，而不是文本拼接或节点导出。它是单实例、单管理员服务：管理面负责认证、源/路由/Profile/设置与规则集确认，生成面由预览/刷新/订阅请求驱动，分发面提供订阅 YAML 与 provider 内容；不承担多租户、配置历史、定时刷新、多客户端转换与 geodata 管理。概念与架构见 [软件概念](docs/concept.md)、[系统全景](docs/architecture/overview.md)。

## 运行时形态

- Go 单二进制 `subfusion` 提供管理 API、`/sub` 订阅、`/p` provider、`/healthz` 与静态 SPA；服务默认监听回环地址，公网入口由反向代理承担。
- SQLite 数据库与导入/校验临时目录位于 `data_dir`；当前配置、provider 内容、规则集快照与抓取缓存都在 SQLite 中。
- mihomo 只作为固定路径的校验子进程执行 `-t`，不承担服务进程或生成工作；geodata 由部署预置，运行期不下载。
- 前端是构建期产物：运行期没有 Node.js、SSR 或独立前端服务，静态目录由 Go 以 `--web-dir` 提供。

## 构建

构建机需要 Go（版本见 `go.mod`，1.26）、Node 与 pnpm（见 `web/package.json`，pnpm 11.21.0），以及用于本地验证的 mihomo 校验二进制与预置 geodata（见 [发布](docs/release.md)）。

```bash
pnpm --dir web install --frozen-lockfile
pnpm --dir web build                 # 生成 web/dist

go build -trimpath -o dist/subfusion ./cmd/subfusion
```

`web/dist` 是交给 `--web-dir` 的 SPA 静态目录；`dist/`、`web/dist/`、`web/node_modules/` 都是构建产物，不入库。

## 首次运行

启动配置默认路径 `/etc/subfusion/subfusion.yaml`，严格单文档 YAML，未知字段报错：

```yaml
version: 1
listen: 127.0.0.1:8080
data_dir: /data
web_dir: ./web
```

```bash
export SUBFUSION_ADMIN_PASSWORD='首次启动的管理员密码'
./dist/subfusion serve --listen 127.0.0.1:8080 --data-dir ./data --web-dir web/dist
```

- 首次启动用 `SUBFUSION_ADMIN_PASSWORD` 创建单管理员；订阅 token 在首次启动时自动生成，之后从设置页或 `subscription-token rotate` 获取。
- 配置优先级为 CLI 参数 > 环境变量 > 启动配置文件 > 默认值。环境变量：`SUBFUSION_CONFIG`、`SUBFUSION_LISTEN`、`SUBFUSION_DATA_DIR`、`SUBFUSION_WEB_DIR`、`SUBFUSION_ADMIN_PASSWORD`。
- 管理设置中的 `mihomo_binary` 与 `geodata_dir`（默认 `/app/mihomo`、`/app/geodata`）是预览、刷新与发布的校验输入。
- 其他子命令 `build`、`validate`、`import-ini`、`admin set-password`、`subscription-token rotate`、`healthcheck` 见 [CLI](docs/design/cli.md)。

## 反向代理与订阅

服务不内置 TLS/ACME，默认只监听 `127.0.0.1:8080`；由 Caddy/Nginx 终止 TLS 并转发到回环地址，反向代理同时是公网访问边界。

- 在设置页配置 `public_base_url`（例如 `https://sub.example.com`）；provider 输出模式要求该值非空，订阅 URL 也由它拼出。
- 客户端订阅：`GET {public_base_url}/sub/{profileId}.yaml?token=...`
- Provider 内容：`GET {public_base_url}/p/{profileId}/{generationId}/{sourceId}.yaml?token=...`
- token 是实例级凭据，通过查询参数携带，比较为常量时间；轮换后所有旧订阅/provider URL 立即失效。查询串会进入访问日志，反向代理应关闭或脱敏查询串，应用日志不记录 token 原值。
- `/healthz` 只返回最小状态，不暴露配置、token 或内部路径。

## 数据卷与部署

- `data_dir`（默认 `/data`）是唯一可写的运行目录：SQLite 数据库 `app.db`、`imports/` 与 `tmp/`。生产部署把它挂载为持久卷，并限制为服务账号可读写。
- 生产部署以非 root、只读根文件系统运行，只有 `/data` 可写；Go 二进制、`web/` 静态目录、mihomo 校验二进制与 geodata 位于只读的应用目录（镜像布局与升级/回滚见 [发布](docs/release.md)）。
- geodata 随部署预置并保持只读，不放进 `/data`，也不由应用下载或同步。

## 验证

`bash scripts/check.sh` 是唯一验证入口，按顺序执行并逐步输出 PASS/FAIL，任一步失败退出非 0：

- `gofmt -l .`、`go vet ./...`、`go test ./...`、`go test -race ./...`
- `web/` 存在时：`pnpm --dir web install --frozen-lockfile`、typecheck、lint、test、build（安装失败时其余 web 步骤标记跳过）
- `bash scripts/mihomo-check.sh testdata/expected/inline.yaml`（`mihomo -t`）
- `web/src` 的 AntD-only 静态约束：无自研样式表、无内联 `style` 属性、无 ProComponents/Tailwind/拖拽库/CSS-in-JS import

前置条件：mihomo v1.19.34 校验二进制位于 `/tmp/mihomo`，预置 geodata（`GeoSite.dat`、`geoip.metadb`）位于 `/tmp/mihomo-home`；可用 `MIHOMO_BIN`、`MIHOMO_HOME` 覆盖。单个配置可用 `bash scripts/mihomo-check.sh [config.yaml]` 校验。

Golden 期望文件默认只读，更新必须显式设置 `UPDATE_GOLDEN=1` 并审查 diff，不自动接受快照。PR 门禁是 [CI 工作流](.github/workflows/ci.yml) 的 `verify` 作业：固定 Go/Node/mihomo 版本并运行同一个脚本；发布由 tag 触发的 [Release 工作流](.github/workflows/release.yml) 复用该门禁，构建 GHCR 多架构镜像、按架构可 `docker load` 的归档、二进制与 `checksums.txt`，并创建 GitHub Release。流程细节见 [GitHub Actions 流水线](docs/github-actions.md)。

可选的 `bash scripts/e2e-smoke.sh` 在临时目录构建二进制并启动真实 `serve`，用 curl 覆盖登录→源→routing→profile→refresh→订阅→provider→停用 profile 的全链路，并用 `mihomo -t` 校验生成结果；它需要 Go、curl、python3 与同样的 mihomo/geodata 前置条件，不并入 `check.sh`。

## UI 边界

前端工程在 `web/`，仅在构建期使用 Node 与 pnpm；运行期由 Go 服务通过 `--web-dir` 提供 `web/dist` 静态文件，未知路径回退 `index.html`，`/api`、`/sub`、`/p`、`/healthz` 优先于静态文件。静态目录缺失时管理面不可用，但 API 与订阅端点仍可工作。UI 只使用 Ant Design 组件与官方图标（唯一例外是 YAML/JSON/diff 的 CodeMirror），细节见 [web/README.md](web/README.md) 与 [Web UI 架构](docs/architecture/web-ui.md)。

## 目录

| 路径 | 内容 |
|---|---|
| `cmd/subfusion/` | CLI 入口与子命令 |
| `internal/` | 领域模型、存储、拉取、节点/DNS/路由融合、校验与 HTTP 服务 |
| `web/` | Ant Design 管理台构建期工程 |
| `testdata/` | 合成 fixtures 与期望骨架（全部为假域名、假凭证） |
| `scripts/` | 验证脚本 |
| `.github/` | PR 门禁与 tag 发布工作流 |
| `docs/` | 概念、架构、设计、测试与发布文档 |

开发与协作约束见 [AGENTS.md](AGENTS.md)，分支/PR/发布操作流程见 [贡献指南](CONTRIBUTING.md)，文档索引见 [docs/README.md](docs/README.md)，测试矩阵见 [docs/testing.md](docs/testing.md)，发布检查清单见 [docs/release.md](docs/release.md)。
