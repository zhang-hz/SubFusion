# 贡献指南

开发与协作约束见 [AGENTS.md](AGENTS.md)：本文件只描述分支、拉取请求与发布的操作流程，不重复那些约束。

## 分支与提交

- `main` 是稳定分支，所有改动经拉取请求合入；不直接向 `main` 提交。
- 分支从最新 `main` 创建，名称表达主题，例如 `feat/routing-import-diff`、`fix/ssrf-rebinding`。
- 提交信息使用 `type(scope): 摘要`，type 取 `feat`、`fix`、`docs`、`test`、`chore` 等，scope 使用领域术语（如 `dns`、`routing`、`web`、`store`）。
- 不提交构建产物、数据库、日志、`.tmp/`、密钥或订阅凭证；临时脚本放在 `mktemp -d` 或 `.tmp/` 并清理。

## 拉取请求

1. 推送功能分支并在 GitHub 上向 `main` 发起拉取请求，填写 [PR 模板](.github/pull_request_template.md)。
2. 必需检查是 CI 工作流（[.github/workflows/ci.yml](.github/workflows/ci.yml)）的 `verify` 作业：它固定 Go、Node/pnpm 与 mihomo/geodata 版本，运行仓库唯一验证入口 `scripts/check.sh`。检查未通过不合并。
3. 合并前在本地运行同一入口；涉及运行时、HTTP API 或生成链路时再运行 `bash scripts/e2e-smoke.sh`。两类脚本都需要 mihomo 校验二进制与预置 geodata，前置条件见 [README](README.md) 与 [测试](docs/testing.md)。
4. 合并采用 squash，保持 `main` 线性历史；合并后删除功能分支。`main` 上的 CI 同样运行，失败按红处理。

## 发布

发布以 tag 为版本权威，由 [.github/workflows/release.yml](.github/workflows/release.yml) 执行，流程与产物见 [GitHub Actions 流水线](docs/github-actions.md) 与 [发布](docs/release.md)。

- 版本使用 SemVer tag：稳定版 `vMAJOR.MINOR.PATCH`，预发布 `vMAJOR.MINOR.PATCH-rc.N` 或 `-beta.N`。tag 打在通过 CI 的 `main` 提交上。
- 推送 tag 触发发布：先调用与 PR 相同的 CI 验证 tag 提交，再构建多架构镜像与二进制，发布 GHCR 镜像、按架构可 `docker load` 的镜像归档、二进制、`checksums.txt` 与 GitHub Release；预发布 tag 的 Release 标记为 pre-release，稳定版额外更新 `latest` 镜像标签。
- 手动重发从默认分支运行 `workflow_dispatch`，输入已存在的 tag；tag 本身决定版本，流程不会创建或移动 tag。
- 已存在的 GitHub Release 不会被覆盖。需要重新发布同一 tag 时，先删除不完整的 Release（保留 tag），再运行 `workflow_dispatch`。
- 镜像与版本不可变：发布后不移动 tag、不覆盖 release 资产；修复通过新版本发布，回滚使用旧 tag/镜像 digest 与数据库备份（见 [发布](docs/release.md)）。
