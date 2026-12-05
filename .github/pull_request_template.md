## 变更说明

<!-- 做了什么、为什么；关联的 issue 或设计文档。 -->

## 影响范围

<!-- 指出涉及的层面：domain/store/auth/source/links/nodes/dnsfusion/routing/legacyini/fusion/validate/server/app/CLI/web/构建/发布。 -->

- [ ] 配置或契约：`docs/design/config-files.md`、`docs/design/http-api.md`、`docs/api/openapi.yaml`、`docs/design/cli.md`
- [ ] Web UI：`web/` 只使用 Ant Design 组件与官方图标；CodeMirror 仅用于 YAML/JSON 编辑与 diff
- [ ] 安全面：认证、CSRF、会话、SSRF、路径/压缩包处理、子进程、日志脱敏
- [ ] 文档：`docs/`、`README.md`、`CONTRIBUTING.md`

## 验证

<!-- 实际运行过的命令与结果；未运行的检查不要勾选。 -->

- [ ] `bash scripts/check.sh`
- [ ] `bash scripts/e2e-smoke.sh`（涉及运行时、HTTP API 或生成链路时）
- [ ] 其他（构建镜像、手动 UI 冒烟等）：

## 检查清单

- [ ] 新增行为有测试；修 bug 先复现再修
- [ ] 未提交构建产物、数据库、日志、`.tmp/`、密钥、token 或订阅凭证
- [ ] 无无关重构、格式化或依赖升级
- [ ] 行为或契约变化已同步对应文档
