# CLI

## 通用

```text
subfusion <command> [flags]
```

- 所有命令支持 `--help`、`--version`。
- 支持 `--json` 输出机器可读结果；默认输出人类可读诊断。
- 配置优先级：CLI 参数 > 环境变量 > 启动配置文件 > 默认值。
- 退出码：

| 码 | 含义 |
|---|---|
| 0 | 成功 |
| 1 | 通用失败 |
| 2 | 用法/参数错误 |
| 3 | 校验失败 |
| 4 | 未找到/未初始化 |
| 5 | 认证/权限失败 |

## serve

```text
subfusion serve [--config path] [--listen addr] [--data-dir dir] [--web-dir dir]
```

- 启动 HTTP 服务；执行迁移；打开 SQLite。
- `--web-dir` 指向构建期静态目录；缺失时管理面不可用，API/订阅仍可工作。
- 不启动 Node.js、不内嵌前端。
- 收到 SIGINT/SIGTERM 时优雅关闭：停止接受新请求，等待进行中请求，关闭数据库。

## build

```text
subfusion build -p bundle.yaml -o config.yaml [--validate] [--mihomo path] [--public-base-url url]
```

- 读取 Bundle（源/routing/profile），拉取源与规则集，生成 mihomo YAML。
- `--validate` 运行内部校验 + `mihomo -t`；失败退出码 3。
- provider 模式必须提供 `--public-base-url` 或 bundle/settings 中的公开前缀。
- 不读写服务数据库。
- 规则集使用已确认内容；本地构建没有 approved 时首次拉取自动确认。

## validate

```text
subfusion validate -f config.yaml [--mihomo path] [--geodata dir]
```

- 对已有 mihomo YAML 执行内部校验与 `mihomo -t`。
- `--geodata` 覆盖设置中的 geodata 目录。
- 失败退出码 3；诊断输出到 stderr，`--json` 时为 JSON。

## import-ini

```text
subfusion import-ini \
  --entry main.ini \
  [--layer overrides.ini]... \
  [--file path=localpath]... \
  [--zip bundle.zip] \
  [--url https://example.com/extra.ini]... \
  [--import-root ./imports] \
  -o routing.yaml
```

- 解析 INI/片段/zip/URL，输出原生 routing YAML。
- 不写服务数据库；可在导入前用编辑器复核。
- 导入失败退出码 3；不产生部分输出。
- `--json` 输出 ImportReport 与诊断。
- 本地引用限制在 `--import-root`；URL 受 SSRF 规则约束。

## admin

```text
subfusion admin set-password [--data-dir dir]
```

- 交互式读取新密码；也支持从 stdin 读取，避免密码进入 argv。
- 需要服务数据库存在；服务运行时执行需确保没有并发写冲突（SQLite 事务）。
- 成功后使所有会话失效。
- 首次初始化管理员使用 `SUBFUSION_ADMIN_PASSWORD`，不使用命令行参数传密码。

## subscription-token

```text
subfusion subscription-token rotate [--data-dir dir]
```

- 轮换实例级订阅 token；旧订阅/provider URL 立即失效。
- 输出新 token 到 stdout；不写入日志。
- 服务运行时执行需确保 SQLite 可用。

## 版本

```text
subfusion --version
```

输出二进制版本、Go 版本、构建时间与目标平台；不输出配置或 token。

## 退出与信号

- `serve` 收到终止信号后不再接受新连接；进行中的预览/刷新在超时内完成或取消。
- `build`/`validate`/`import-ini` 在 SIGINT 时取消上游请求与子进程。
- 所有命令不执行 shell；不使用用户输入拼接命令行。
