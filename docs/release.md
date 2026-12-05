# 发布

## 目标与边界

发布把源码变成可运行、可验证、可回滚的产物：

- Go 二进制（运行时唯一进程）
- 独立静态目录 `web/`（AntD SPA，构建期产物）
- mihomo 校验二进制与 geodata
- 多架构 Docker 镜像
- 校验和与构建信息

发布不负责自动部署，不运行业务服务，不包含 Node 运行时。生产变更由人工在反向代理之后执行。

## 版本与产物

### 版本

- 应用版本使用 SemVer；发布以 tag 触发。
- 二进制通过 ldflags 注入版本、commit、构建时间；`subfusion --version` 输出。
- 配置/API 版本独立：配置文件 `version: 1`；OpenAPI `1.0.0`。
- mihomo 校验二进制固定版本并记录；geodata 记录来源与哈希。

### 产物

```text
dist/
├── subfusion-linux-amd64
├── subfusion-linux-arm64
├── web/                     # 静态 SPA
├── mihomo-linux-amd64
├── mihomo-linux-arm64
├── geodata/                 # GeoIP/GeoSite/MMDB
└── checksums.txt            # SHA-256
```

构建产物 `dist/` 不入库；自动化发布把镜像推送到 GHCR，并附按架构的离线归档：

```text
ghcr.io/<owner>/subfusion:<tag>        # 版本 tag：v1.2.3 或预发布 v1.2.3-rc.1
ghcr.io/<owner>/subfusion:sha-<short>  # 同一次构建的 commit
ghcr.io/<owner>/subfusion:latest       # 仅稳定版，部署不使用
```

镜像同时发布 `subfusion-<version>-linux-amd64.tar.gz`、`subfusion-<version>-linux-arm64.tar.gz` 与 `checksums.txt`；归档在 CI 中按目标架构 `docker load` 校验。

镜像内含 `/app/subfusion`、`/app/web/`、`/app/mihomo`、`/app/geodata/`；不含 Node、包管理器或构建工具。

## 构建输入

| 输入 | 约束 |
|---|---|
| Go | 版本见 `go.mod`；`-trimpath`；CGO 关闭（纯静态） |
| Node | 仅构建期；pnpm + lockfile；不进入运行镜像 |
| AntD | 锁定版本见 `package.json`；不跨大版本升级 |
| mihomo | 固定 v1.19.34（或显式替换的 Alpha）；附校验和 |
| geodata | 镜像预置；记录来源/哈希；运行期不下载 |
| 依赖 | lockfile 固定；许可证与 CVE 检查 |

## 构建流程

```text
1. 校验 git 工作树干净、tag 与版本一致
2. pnpm --dir web install --frozen-lockfile
3. pnpm --dir web typecheck && pnpm --dir web test && pnpm --dir web build
4. gofmt/go vet/go test
5. go build -trimpath -ldflags ... -o dist/subfusion ./cmd/subfusion
6. 准备 mihomo 二进制与 geodata；记录版本/哈希
7. 构建 Docker 镜像（多阶段、多架构）
8. 镜像/二进制 smoke test
9. 生成 checksums 与构建信息
10. 发布产物与镜像
```

- 前端构建只在 builder 阶段；运行镜像从 `web/dist` 复制到 `/app/web`。
- 不在镜像中保留 `node_modules`、pnpm store、源码或测试缓存。
- Docker 构建使用 `.dockerignore`；构建缓存按 [AGENTS.md](../AGENTS.md) 第 9 节管理，避免空间爆炸。
- 大构建前后查看 `docker system df`；只清理本任务临时镜像/容器/缓存，不清理用户卷或无关镜像。

## 自动化发布

发布由 [GitHub Actions 流水线](github-actions.md) 执行；本地构建流程用于开发与手工验证，自动化发布是 tag 的标准路径。

- `push` SemVer tag（稳定版 `vMAJOR.MINOR.PATCH`，预发布 `vMAJOR.MINOR.PATCH-rc.N`/`-beta.N`）触发 Release 工作流：先以与 PR 相同的 `scripts/check.sh` 门禁验证 tag 提交，再构建镜像与二进制、生成归档和 `checksums.txt`、创建 GitHub Release。
- 手动重发从默认分支 `workflow_dispatch` 输入已存在的 tag；tag 本身决定版本，工作流不创建或移动 tag。
- 已存在的 GitHub Release 不被覆盖；需要重发同一 tag 时先删除不完整 Release，保留 tag。
- 预发布 tag 的 Release 标记为 pre-release，且不更新 `latest`；稳定版更新 `latest`。
- 发布后不回写 tag、镜像 tag 与 release 资产。

## 镜像契约

```text
WORKDIR /app
ENTRYPOINT ["/app/subfusion"]
CMD ["serve", "--web-dir", "/app/web"]
```

- 非 root 用户运行；根文件系统只读；`/data` 为唯一可写卷。
- `/data` 保存 SQLite、导入/校验临时目录；挂载持久卷。
- geodata 位于 `/app/geodata`，由镜像预置或由部署挂载，不属于 `/data` 应用数据。
- mihomo 校验二进制位于 `/app/mihomo`，即设置 `mihomo_binary` 的默认值；镜像不创建 PATH 链接。
- `--web-dir /app/web`；SPA fallback 到 `index.html`；API/`/sub`/`/p` 优先。
- `HEALTHCHECK` 执行 `/app/subfusion healthcheck`：探测 `SUBFUSION_HEALTH_URL`（默认 `http://127.0.0.1:8080/healthz`），2xx 为健康。distroless 镜像无需 shell 或 curl，探测不写文件，可在只读根文件系统下运行。
- 运行镜像不含 shell 依赖、Node、包管理器、构建工具。
- 镜像标签不可变；`latest` 仅作便利标签，部署应使用版本或 digest。

## 配置与部署

启动：

```text
subfusion serve \
  --config /etc/subfusion/subfusion.yaml \
  --listen 127.0.0.1:8080 \
  --data-dir /data \
  --web-dir /app/web
```

环境变量：

| 变量 | 用途 |
|---|---|
| `SUBFUSION_CONFIG` | 启动配置路径 |
| `SUBFUSION_LISTEN` | 监听地址 |
| `SUBFUSION_DATA_DIR` | 数据目录 |
| `SUBFUSION_WEB_DIR` | 静态目录 |
| `SUBFUSION_ADMIN_PASSWORD` | 首次启动管理员密码 |

- 生产由 Caddy/Nginx 终止 TLS 并转发到回环监听。
- `public_base_url` 在设置页配置；provider 模式必填。
- 设置全局订阅 token 后，客户端使用 `/sub/{profileId}.yaml?token=...`。
- 不把密码、token、源 headers 写入镜像、Compose 文件或版本库；通过运行时环境/密钥管理注入。

## 升级与迁移

1. 备份 `{data_dir}/app.db`（外部加密存储）。
2. 停止旧服务，保留旧镜像 digest。
3. 启动新镜像；应用执行向前迁移。
4. 检查 `/healthz`、登录、订阅、provider、规则集 pending。
5. 观察日志与磁盘；确认当前配置正常服务。

约束：

- 迁移只前进；不提供自动降级。
- 应用不保存配置历史；升级不提供应用内回滚。
- 当前配置保存在 SQLite 中；升级后首次订阅/刷新可能重建当前配置。
- 数据库包含明文 token/headers；备份按敏感数据保护。

## 回滚

- 回滚 = 旧镜像 digest + 升级前数据库备份。
- 旧镜像按旧版本 tag 从 GHCR 解析 digest 拉取，或从对应 Release 的按架构归档 `docker load`；已发布 tag 与 Release 资产保持可取。
- 若较新的数据库迁移已执行，较早的二进制可能无法读取数据库；必须恢复备份。
- 回滚后重新启动服务，验证健康、登录、订阅与 provider。
- 不做应用内配置回滚；不使用旧 provider generation（旧 URL 已失效）。

## 发布验证

自动化发布在构建前必然运行 Release 工作流调用的 `verify` 作业（`scripts/check.sh`）；手工构建发布前必须完成：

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

mihomo -t -d dist/geodata -f testdata/expected/inline.yaml
docker build ...
docker run --rm subfusion:<version> --version
docker run --rm --read-only -v /tmp/subfusion-data:/data subfusion:<version> serve ...
```

镜像检查：

- `docker save` 后检查文件清单：不含 `node`、`npm`、`pnpm`、`node_modules`、构建缓存。
- 运行用户非 root；根文件系统只读；`/data` 可写。
- `/app/mihomo -v` 为固定版本；`mihomo_binary` 默认值 `/app/mihomo` 可用；geodata 存在。
- 运行容器的 `HEALTHCHECK` 为 healthy：`subfusion healthcheck` 通过回环探测 `/healthz`。
- Go 二进制 `--version` 输出正确版本/commit。
- 静态目录 `/` 返回 SPA；`/healthz` 正常；API/订阅优先于静态回退。
- 登录、CSRF、订阅 token、provider 404、规则集 pending 冒烟。
- checksums 与产物一致；mihomo/依赖许可证通知随发布。

## 发布检查清单

- [ ] 版本/tag/commit 一致；工作树干净
- [ ] 自动化发布：`verify` 作业通过，`binaries`/`images`/`release` 作业成功，Release 资产与 checksums 完整
- [ ] 前后端测试、lint、类型检查、构建通过
- [ ] golden/验收测试通过；`mihomo -t` 通过
- [ ] 运行镜像无 Node/包管理器/构建工具
- [ ] 镜像非 root、只读根、`/data` 卷、healthz；运行容器 healthcheck 为 healthy
- [ ] mihomo/geodata 版本与哈希记录；`mihomo_binary` 默认路径 `/app/mihomo` 可用
- [ ] checksums、许可证/第三方通知完整
- [ ] 依赖与镜像 CVE 扫描通过
- [ ] 数据库备份策略与回滚步骤明确
- [ ] 反向代理 TLS、回环监听、`public_base_url`
- [ ] 升级/回滚演练通过
- [ ] Docker 缓存/临时资源已清理，磁盘正常
- [ ] 发布说明只写版本、变更范围、已知限制与验证结果，不含密钥

## 发布后

- 检查健康、订阅、provider、规则集 pending、磁盘与日志。
- 不发送遥测；日志只保留运行所需信息。
- 清理本任务构建缓存/临时镜像/临时脚本；保留可复用缓存。
- 发现回归时优先回滚镜像 + 恢复数据库，再定位。
- 发布说明与校验和随产物保存；不记录 token、订阅 URL 凭证或源 headers。
- 不删除已发布 tag、GHCR 版本 tag 或 Release 资产；修复通过新版本发布。

## 不做什么

- 不做自动部署/自动回滚；发布与生产变更分离。
- 不在运行镜像中保留 Node 或构建链。
- 不提供应用内配置历史/回滚。
- 不建立多套并行发布流水线或环境矩阵。
- 不移动已发布 tag、不覆盖已存在 Release、不重建同一版本。
- 不把构建产物、数据库、日志写入镜像层。
- 不跳过测试或校验直接发布。
