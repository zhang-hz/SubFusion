# SubFusion Web UI

SubFusion 的 Ant Design 管理台。本目录是**构建期**前端工程：Node/pnpm 只在开发与构建阶段存在；运行期由 Go 服务通过 `--web-dir` 提供 `dist/` 静态文件，不运行 Node，也不内嵌前端服务。

## 边界

- 构建期：`pnpm install` + `vite build` 生成 `web/dist/`；`dist` 不入库。
- 运行期：Go 服务按 `--web-dir` 提供静态文件，`/api`、`/sub`、`/p`、`/healthz` 优先于静态文件，未知路径回退 `index.html`。
- 开发期：`vite dev` 只作为开发服务器，`/api` 代理到 Go 服务；代理目标用 `VITE_API_TARGET` 覆盖（默认 `http://127.0.0.1:8080`）。
- 服务端状态归 TanStack Query；Zustand 只保存主题与当前 Profile；表单使用 AntD Form。

## 技术栈

React 19、Ant Design 6.7.x、`@ant-design/icons`、React Router 7、TanStack Query 5、Zustand 5、CodeMirror 6、Vite 8、TypeScript strict、Vitest + Testing Library、Playwright。

UI 约束：只用 AntD 组件与官方图标；不写 CSS 文件、不写内联 style、不引入 ProComponents/Tailwind/拖拽库/自绘组件；唯一样式注入是入口的 `antd/dist/reset.css`。CodeMirror 只用于 YAML/JSON 编辑与 diff（官方默认主题与 `oneDark`），排序只用上移/下移按钮。

## 命令

```text
pnpm install              # 安装依赖并生成 pnpm-lock.yaml
pnpm dev                  # Vite 开发服务器（代理 /api）
pnpm typecheck            # tsc strict 类型检查
pnpm lint                 # ESLint（含 react-hooks 规则）
pnpm test                 # Vitest + Testing Library
pnpm build                # 生产构建到 dist/
pnpm e2e                  # Playwright 冒烟（需先安装 chromium）
pnpm gen:api              # 从 docs/api/openapi.yaml 重新生成 TS 类型
pnpm check:api            # 校验生成类型与 OpenAPI 一致（CI 用）
```

`pnpm e2e` 需要浏览器：`pnpm exec playwright install chromium`。冒烟测试用 `page.route` 提供 API 响应，不依赖 Go 后端。

## API 类型

管理 API 契约源是 `docs/api/openapi.yaml`。类型由 `openapi-typescript` 生成到 `src/api/schema.d.ts`，`src/api/types.ts` 只做 schema 名字的别名，不手写重复 DTO。契约变化后运行 `pnpm gen:api` 并提交生成结果；`pnpm check:api` 校验是否漂移。

`src/api/client.ts` 是唯一的 fetch 封装：相对 `/api` 前缀、会话 cookie、变更请求带 `X-CSRF-Token`、解析错误 envelope（`error.code/message/details`）、401 清空 CSRF 并触发会话重置。页面不把失败伪装成空态或成功，服务端错误与诊断直接展示。

## 路由

| 路由 | 页面 |
|---|---|
| `/login` | 登录 |
| `/` | 轻概览（四卡） |
| `/sources` | 源列表 |
| `/sources/:id` | 源详情与编辑（Basic/测试预览/原始内容） |
| `/routing` | 路由列表 |
| `/routing/:id` | 路由编辑器（组试算/规则集 pending/原始 YAML） |
| `/routing/import` | INI 导入向导 |
| `/profiles` | Profile 列表 |
| `/profiles/:id` | Profile 编辑器（Splitter + 常驻预览） |
| `/profiles/:id/preview` | 合并预览 |
| `/subscriptions` | 订阅 |
| `/settings` | 设置 |

## 契约边界

- 管理 API 只暴露 `Routing.model` 与 `Profile.base` 文本：路由/Base 的结构化编辑不做前端解析，相关页面提供原始 YAML 编辑，并由服务端校验。
- 源/规则集/导入的解析、校验、生成与发布全部由 Go 服务完成；前端只展示结果与诊断。
- `ruleset pending` 用 `GET /api/rulesets/pending` 与 `GET /api/rulesets/:rulesetId/diff`；diff 的 unified 文本被还原为两份文档后用 CodeMirror `MergeView` 展示。
- 窄屏用 `Grid.useBreakpoint` 判定，隐藏完整 YAML/导入向导等复杂编辑器，保留只读展示与轻操作。

## 测试约束

`src/test/static-constraints.test.ts` 静态检查：只有 `antd/dist/reset.css` 可被 import、生产代码无 `style=` 内联样式、无 ProComponents/Tailwind/拖拽/CSS-in-JS 库、无 `dangerouslySetInnerHTML`、DTO 类型来自生成的 schema。
