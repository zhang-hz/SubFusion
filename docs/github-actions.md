# GitHub Actions 流水线

本文描述仓库的两个 GitHub Actions 工作流：PR 门禁与 tag 发布。它们把 [发布](release.md) 的验证与构建步骤接到 CI 上，验证入口始终是 `scripts/check.sh`，不引入第二套检查清单。

## 定位与边界

- [`.github/workflows/ci.yml`](../.github/workflows/ci.yml) 是唯一验证工作流：`push` 到 `main`、`pull_request`、`workflow_dispatch` 与 `workflow_call` 共用同一个 `verify` 作业。
- [`.github/workflows/release.yml`](../.github/workflows/release.yml) 是发布工作流：tag 是版本权威，先调用 `ci.yml` 验证 tag 提交，再构建并发布镜像、二进制、归档与 GitHub Release。
- 工作流只准备工具链与输入，不复制验证逻辑；mihomo/geodata 的版本与 SHA-256 固定值仍只存在于 `ci.yml`。
- 镜像路径由事件上下文（`github.repository_owner`）派生并转小写，仓库不硬编码账号、owner 或 repo 名。

## 仓库配置前提

- Actions 已启用，默认分支为 `main`；仓库/组织策略允许工作流用 `GITHUB_TOKEN` 写入 contents 与 packages。
- 发布由 `v*.*.*` tag push 或默认分支上的手动 dispatch 触发；tag 由有写权限的维护者创建，发布后不移动。
- GHCR 包默认私有；需要匿名拉取时在包的 package settings 中把可见性改为 public。
- 预发布 tag（`vX.Y.Z-rc.N`/`-beta.N`）走同一条流水线，其 Release 标记为 pre-release，可作为稳定版的发布演练；手动 dispatch 只用于重发已存在的 tag。

## PR 门禁

`verify` 作业的行为：

- 工具链固定：Go 版本取自 `go.mod`，Node 24 + pnpm 版本取自 `web/package.json`，mihomo v1.19.34 与 geodata 快照按 SHA-256 校验后使用。
- 缓存有界：Go 模块/构建缓存、pnpm store 与 mihomo/geodata 各用固定 key，由 GitHub 仓库缓存配额（10 GiB，LRU 淘汰）限制；缓存命中也会按固定校验和重新校验，损坏缓存不会改变检查对象。
- 运行 `bash scripts/check.sh`，即 `gofmt`/`go vet`/`go test`/`go test -race`、Web 的 install/typecheck/lint/test/build、AntD-only 静态约束与 `mihomo -t`。
- 并发按 ref 分组，只有被新提交取代的 `pull_request` 运行会取消；`timeout-minutes: 30`；权限只有 `contents: read`，checkout 不持久化凭据。

合并到 `main` 的必需检查就是该工作流的 `verify` 作业。

## 发布工作流

### 触发与版本权威

- `push` tag `v*.*.*`：tag 提交决定发布内容。
- `workflow_dispatch`：从默认分支手动运行，输入一个**已存在**的 tag；流程用 `gh api` 校验 tag ref，再从该 tag 检出。手动运行不会创建或移动 tag。

`metadata` 作业把事件解析为发布标识，规则是：

| 输入 tag | version（注入二进制/镜像） | 预发布 | 镜像 tag |
|---|---|---|---|
| `v1.2.3` | `1.2.3` | 否 | `v1.2.3`、`sha-<short>`、`latest` |
| `v1.2.3-rc.1` | `1.2.3-rc.1` | 是 | `v1.2.3-rc.1`、`sha-<short>` |

tag 必须是 `vMAJOR.MINOR.PATCH` 或带预发布后缀的严格 SemVer：不使用 build metadata（`+` 不是合法 docker tag 字符），长度不超过 128 个字符。镜像路径是 `ghcr.io/<owner>/subfusion`，`<owner>` 取事件的仓库 owner 并转小写。

### 作业顺序与失败语义

`metadata` → `verify` → `binaries` 与 `images`（并行）→ `release`。

- `verify` 是 reusable workflow 调用：`uses: ./.github/workflows/ci.yml`，`with.ref` 传入 tag ref。被调用工作流在调用方的 `github` 上下文里检出该 ref，权限链只能降级，所以调用作业只授予 `contents: read`。
- 验证失败时后续构建与发布作业不会启动，workflow 失败并保留日志。
- 构建或发布失败时 tag、已推送镜像与日志都保留；重新发布同一 tag 前需要先删除不完整的 Release（tag 保留），再手动 dispatch。已存在的 Release 不会被覆盖。

### 镜像

`images` 作业发布多架构镜像并生成离线归档：

- `linux/amd64,linux/arm64`，buildx + QEMU；build-args 为 `VERSION`（不带 `v`）、`COMMIT`（tag 提交的完整 SHA）、`BUILD_TIME`（UTC RFC 3339）。
- GHCR tag：`<tag>`、`sha-<short>`，稳定版额外 `latest`；`latest` 从不指向预发布。
- 构建缓存使用固定 scope 的 GitHub Actions cache（`type=gha,mode=max`），由仓库缓存配额限制；缓存导出失败不阻塞发布。按 GitHub 的缓存作用域，不同 tag 的缓存互不可见：同一 tag 重跑可复用，新 tag 的首个构建是冷缓存。
- 构建时生成 buildx provenance 与 SBOM attestation，随镜像推送到 GHCR。它们属于 OCI 镜像 attestation，不需要 GitHub attestation API，因此工作流不申请 `attestations`、`id-token` 权限。

镜像归档从刚推送的镜像按平台 `docker pull`，再 `docker save --platform` 后 `gzip -n`，文件名为 `subfusion-<version>-linux-amd64.tar.gz` / `-linux-arm64.tar.gz`。保存步骤要求 runner 的 Docker 支持 `docker save --platform`（Docker 25+），更旧的引擎回退为普通 `docker save`。CI 内会 `docker load` 校验、用 `image inspect` 断言 `linux/<arch>`，并运行镜像的 `--version` 校验注入的版本（arm64 经 QEMU 执行）。现代 Docker 的 `docker save` 输出为 OCI 内容加向后兼容的 `manifest.json`，当前与旧版 `docker load` 都能读取；load 后的镜像带 GHCR 版本 tag。

### 二进制与 Release

- `binaries` 作业用 `go build` 交叉编译 `subfusion-linux-amd64`、`subfusion-linux-arm64`（`-trimpath`、`CGO_ENABLED=0`、ldflags 注入版本/commit/构建时间），执行 amd64 二进制的 `--version` 与 arm64 二进制的 build info 架构断言。GitHub Release 下载的文件不带可执行位，使用前需要 `chmod +x`。
- `release` 作业生成 `checksums.txt`，覆盖除自身外的所有资产，并在发布前用 `sha256sum --check` 自检。
- `gh release create` 使用 tag 作标题、`--generate-notes` 生成 release notes、`--verify-tag` 确认 tag 存在；预发布 tag 加 `--prerelease`。资产包括两份镜像归档、两份二进制与 `checksums.txt`。
- 发布资产只追加：同一 tag 的 Release 已存在时作业失败，不修改已发布内容。

### 权限

顶层 `permissions: contents: read`，作业按需申请：

| 作业 | 权限 | 用途 |
|---|---|---|
| `metadata` | `contents: read` | 解析 tag、校验 dispatch tag 存在 |
| `verify`（调用 reusable CI） | `contents: read` | 检出并验证 tag 提交 |
| `binaries` | `contents: read` | 检出、交叉编译 |
| `images` | `contents: read`, `packages: write` | 检出、推 GHCR |
| `release` | `contents: write` | 创建 GitHub Release |

工作流不使用除 `GITHUB_TOKEN` 之外的 secret，`packages: write` 只在 `images` 作业、`contents: write` 只在 `release` 作业。

## 消费与回滚

- 拉取镜像：公开包可直接 `docker pull ghcr.io/<owner>/subfusion:<tag>`；私有包先 `docker login ghcr.io`。新 GHCR 包默认私有，公开可见性在包的 package settings 中调整。
- 离线部署：下载 `subfusion-<version>-linux-<arch>.tar.gz` 后在目标架构 `docker load`，镜像以 GHCR 版本 tag 出现；用 `sha256sum -c checksums.txt` 校验全部资产。
- 部署使用版本 tag 或镜像 digest，不使用 `latest`；tag 与 release 资产发布后不再变化。
- 回滚使用旧版本 tag/镜像 digest 加升级前数据库备份，步骤见 [发布](release.md)。旧镜像 digest 可从 GHCR 的 tag 解析。

## 本地可验证与仅 CI 可验证

本地没有 GitHub Actions runner，工作流本身只能在 GitHub 上真实执行。以下内容可在本地用仓库脚本与配置验证：

- YAML 结构、触发、job 依赖图、permissions、动作版本固定、表达式上下文、复用工作流调用与输入匹配（actionlint 与 PyYAML 校验脚本）。
- `run` 步骤的 bash 语法，以及 tag/version/镜像名解析、tag 存在性检查、镜像 tag 组合、checksums 与 `gh release create` 参数拼装（提取工作流中的实际脚本执行，`gh` 用桩程序）。
- `docker buildx build --call=check`（amd64+arm64）、amd64 镜像按发布 build-args 构建并运行 `--version`、arm64 的 mihomo/geodata 下载与交叉编译链、镜像归档的 `save`/`gzip`/`load`/架构断言、基础镜像的 arm64 manifest。

以下内容只能在 CI 中验证，本地结果不能替代：工作流启动与权限计算、reusable workflow 调用、QEMU 下的 arm64 镜像构建与运行、GHCR 登录与推送（含 provenance/SBOM）、artifact 上传下载、GitHub Release 创建与自动 notes。每次 tag 发布都由 CI 真实执行这些路径，失败日志即定位依据。
