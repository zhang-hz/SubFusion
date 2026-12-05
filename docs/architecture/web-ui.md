# Web UI 架构

## 定位与硬约束

Web UI 是 SubFusion 的管理台，负责源、路由、Profile、预览、规则集确认与订阅管理。它不持有业务真值：所有生成、校验、存储与发布由 Go 服务完成。

视觉基调是浅色 SaaS 管理台：AntD 默认颜色、舒适密度（`componentSize="middle"`）、浅色默认，深色通过 `darkAlgorithm` 切换；不做品牌主题定制。

UI 的硬约束：

- React 19 + Ant Design 6.7.x + `@ant-design/icons`。
- React Router 7、TanStack Query 5、Zustand 5、AntD Form、CodeMirror 6。
- 禁止 ProComponents、Tailwind、自建组件库与拖拽库。
- 禁止自研主题、布局、CSS、自绘组件/图表/图标；不写 CSS 文件或内联样式。
- 只允许官方 `antd/dist/reset.css`；CodeMirror 使用官方默认/暗色主题，是唯一非 AntD UI 例外。
- 主题使用 AntD 默认颜色；浅色默认，`ConfigProvider` 切换 `theme.darkAlgorithm`；`componentSize="middle"`；`locale={zhCN}`；界面仅中文。
- 布局只组合 AntD `Layout`、`Sider`、`Menu`、`Header`、`Content`、`Flex`、`Space`、`Row`、`Col`、`Splitter`。
- 排序只用 AntD 上移/下移按钮。
- 创建表单、diff/预览等浮层用 AntD `Modal`（`centered`），不用 `Drawer`；普通表单宽约 720，diff/预览宽 1000–1200，窄屏宽度自适应。
- 桌面优先；窄屏隐藏复杂编辑器，只保留只读/轻操作。

## 应用外壳

```text
Layout
├── Sider
│   └── Menu：概览 / 源管理 / 路由 / Profiles / 订阅 / 设置
└── Layout
    ├── Header
    │   ├── 产品名（Typography.Text）
    │   ├── Profile Select（当前上下文）
    │   ├── 主题 Switch
    │   └── 管理员 Dropdown（改密/退出）
    └── Content
        ├── Breadcrumb
        └── 页面内容
```

- 一级导航固定；Profile 是全局上下文，通过顶部 `Select` 切换。
- 不做全局状态条；源/校验/规则集状态在概览与对应页面展示。
- 深色切换只切 `darkAlgorithm`，不调整 AntD token 或自定义颜色。
- 登录页同样只使用 AntD `Layout`、`Card`、`Form`、`Alert`。

## 页面地图

| 路由 | 页面 | 主要 AntD 组件 |
|---|---|---|
| `/login` | 登录 | Layout / Card / Form / Alert |
| `/` | 轻概览 | Row / Col / Card / Statistic / Badge / Alert / Button |
| `/sources` | 源列表 | Card / Table / Input.Search / Select / Button / Tag / Badge / Modal |
| `/sources/:id` | 源详情与编辑 | Tabs / Form / Input / Select / Switch / Descriptions / Alert |
| `/routing` | 路由列表 | Card / Table / Button / Modal |
| `/routing/:id` | 路由编辑器 | Tabs / Table / Form / Splitter / Modal / Alert |
| `/routing/import` | INI 导入向导 | Steps / Upload.Dragger / Form / Table / Tree / Alert / Modal |
| `/profiles` | Profile 列表 | Card / List / Table / Badge / Button / Modal |
| `/profiles/:id` | Profile 编辑器 | Splitter / Tabs / Form / Table / Select / Switch / CodeMirror |
| `/profiles/:id/preview` | 合并预览 | Tabs / Table / Alert / Descriptions / CodeMirror |
| `/subscriptions` | 订阅 | List / Card / QRCode / Typography.Text copyable / Badge / Button |
| `/settings` | 设置 | Card / Form / Input / Switch / Alert |

## 轻概览

四张 `Card`：

1. **当前 Profile/订阅状态**：profile 名、启用状态、订阅 URL 可复制、stale 标记。
2. **快捷入口**：刷新、预览、复制订阅、进入路由。
3. **源新鲜度**：启用源数量、拉取状态、stale 源计数。
4. **校验/生成状态**：当前生成是否成功、校验时间、诊断入口。

不做图表、不做全局状态条。状态使用 `Badge`、`Statistic`、`Alert`、`Tag` 表达。

## 源管理

**列表**：`Table` 展示名称、位置 host、启用开关、节点数、类型分布、DNS 解析器摘要、拉取状态、前缀。工具栏使用 `Input.Search`、`Select`、`Button`。

**详情/编辑**：

- Basic：`Form` 编辑名称、URL 或粘贴内容、headers/cookies、prefix、include/exclude、伪节点规则、hosts 策略、超时、启用。
- Preview：`Descriptions` 展示节点统计、节点域名、解析器推导链、hosts、ignored sections、告警。
- Raw：CodeMirror 只读查看源内容。

“测试”在未保存状态下也可执行；结果以 `Descriptions` + `Alert` 呈现。源页不提供节点浏览列表。

## 路由编辑器

`Tabs`：Groups / Rulesets / Rules / Imports / Raw。

**Groups**：

- `Splitter` 左侧组列表（`Table` 或 `List`），每行上移/下移。
- 右侧 `Form` Inspector：name、type、members（`Form.List`）、url/interval/timeout/tolerance/strategy。
- member 行用 `Select` 选择 all/match/ref/literal/group_id/source_group/node_type/port/server，`Input` 填值。
- 组试算通过 `Tag` 展示匹配节点数；不触发完整配置生成。

**Rulesets**：

- `Table`：顺序、目标组、类型、URL/伪规则、状态、条数、interval。
- 规则集来源（URL/GEOSITE/GEOIP/内联）是路由中间模型引用，不是可路由规则；最终配置由 Profile 生成时展开为内联 `rules`，路由编辑器不展示最终展开结果。
- 上移/下移；行内预览用居中 `Modal` 展示解析后的规则摘要。
- 待确认用顶部 `Alert` 与 pending `Table`；不放到全局 header。

**Rules**：

- 有序列表/`Table`，目标组用 `Select`；MATCH 固定最后。
- 批量粘贴用 `Modal`；保存前服务端校验。

**Imports**：

- `Table` / `Tree` 展示层、引用、状态、hash。
- `Upload` / `Button` 添加层或 zip；循环/越界用 `Alert`。

**Raw**：

- CodeMirror 编辑完整 routing YAML；保存前服务端校验。

**规则集 pending**：

- 顶部 `Alert` 显示待确认数量。
- `Table` 列出规则集、目标组、approved/pending hash、时间。
- 点击行打开居中 `Modal`，用 CodeMirror MergeView 展示 diff；`Button` 批准/拒绝。
- 批准后更新 Approved；生成仍由订阅/预览触发。

## INI 导入向导

`Steps` 四步：

1. **Input**：上传 `.ini`、粘贴、URL、zip、多 layer；选择 entrypoint。只填 URL 时第一个 URL 即入口、其余 URL 为层，提交确认页展示实际生效的入口。
2. **Resolve**：`Tree` 展示 ImportTree 层级（`ref`/`kind`/`source`/`items`/`hash`/`warnings`）；`Descriptions` 展示 import_id、入口与组/规则集/显式规则计数；不支持语法（INI013）用 `Alert` 汇总，诊断与重复定义用 `Table` 展示。不展示 `tree`/`report` 原始 JSON。
3. **Preview**：`Alert` 说明这里是路由中间模型——规则集保留 URL/GEOSITE/GEOIP/内联来源；提交后在 Profile 预览或订阅生成时按已批准内容展开为内联 `rules`，不生成 rule-providers，最终配置不含规则集 URL。`Tabs` 用 `Table` 展示组（名称/类型/成员选择器）、规则集（目标组/来源类型/来源/格式）、显式规则、诊断与 routing YAML；重新导入时附 diff。
4. **Commit**：`Modal` 确认，保存原生 routing + import_meta。提交成功的 `notification` 提供“去 Profiles 预览最终配置”入口，因为最终 `rules` 只在 Profile 生成时产生。

向导不生成最终配置，也不把中间模型伪装成最终 rules；最终展开结果以 Profile 预览/订阅为准。

重新导入走同一向导；完成前展示与当前 routing 的 diff，并提示整体替换会丢失手工修改。

## Profile 编辑器

`Splitter` 左侧表单，右侧常驻预览。

**Tabs**：

- **Sources**：`Table rowSelection` 选择源；上移/下移调整顺序。顺序决定节点顺序、DNS policy 顺序与 `!!GROUPID`。源参数不在 profile 覆盖。
- **Routing**：`Select` 选择 routing；展示组/规则集/规则计数；跳转编辑。
- **Base**：`Tabs` General / DNS / TUN / Sniffer / Advanced / Raw。常用字段用 `Form`，其余用 CodeMirror；提供恢复内置默认的 `Button`。
- **Output**：inline/providers、provider interval/health-check。
- **Subscription**：订阅 URL 可复制、`QRCode`、stale/pending `Alert`。

右侧预览面板：

- 顶部 `Alert`/`Badge` 显示预览是否过期、校验是否通过、generation/stale。
- 内容用只读 CodeMirror 或 `Descriptions` 摘要。
- 表单改动只标记“预览已过期”；完整生成由显式“刷新预览”或保存触发，避免每次按键都拉取上游与校验。

## 预览页

`Tabs`：

| Tab | 内容 |
|---|---|
| Config | 最终 mihomo YAML，只读 CodeMirror，可复制/下载 |
| Diff | 与当前 generation 的差异；CodeMirror MergeView 或 AntD 行级差异 |
| Diagnostics | `Table`/`Alert`：错误/警告、code、来源、行号、提示 |
| DNS Matrix | `Table`：源、节点、域名、policy key、解析器、origin、冲突 |
| References | `Table`：from → to → rewritten/missing |
| Providers | provider 内容列表、URL、大小、校验状态；仅 provider 模式 |

操作：重新校验、刷新发布、下载。长操作显示 loading，允许取消；服务端超时返回诊断。

## 订阅页

`List`/`Card`：

- Profile 名、订阅 URL（`Typography.Text copyable`）、`QRCode`。
- `Badge`：fresh/stale；pending 规则集提示。
- `Button`：刷新、打开预览。
- 全局 token 轮换在设置页执行；轮换后所有订阅/provider URL 失效。

## 设置

`Card` + `Form`：

- 管理员密码修改与全局订阅 token 轮换。
- `public_base_url`：订阅与 provider URL 的公开前缀。
- 默认 User-Agent（默认 `clash-verge/v2.6.0`）、默认请求头。
- mihomo 校验二进制路径/版本、geodata 目录。
- SSRF 开关（是否允许私网源/导入 URL）。
- 数据目录与保留策略展示；不提供配置历史/回滚。

## 状态与数据流

- **路由**：React Router 7；页面路由即 URL。
- **服务端状态**：TanStack Query 5；查询键按实体划分，mutation 后失效相关键。
- **全局 UI 状态**：Zustand 5，只存主题、当前 profile、少量布局状态。
- **表单**：AntD Form；校验规则与后端校验共用语义；不使用 RHF/Zod。
- **草稿**：编辑页拥有本地草稿；显式保存；离开时拦截未保存修改。
- **预览**：预览请求携带草稿或已保存实体；返回 YAML、诊断、DNS 矩阵、引用与 provider 信息。
- **长操作**：按钮 loading + AbortController；服务端 30s 超时；失败返回可展示诊断。
- **认证**：会话 cookie；401 跳登录；变更请求带 CSRF token。
- **错误**：字段级错误、`Alert`、`Result`；YAML 错误带行号。
- **空态/加载**：AntD `Empty`、`Skeleton`、`Spin`。

## API 交互

| 页面动作 | API |
|---|---|
| 登录/登出/会话 | `POST /api/auth/login`、`POST /api/auth/logout`、`GET /api/auth/me` |
| 源 CRUD | `GET/POST /api/sources`、`GET/PATCH/DELETE /api/sources/:id` |
| 源测试/拉取 | `POST /api/sources/test`、`POST /api/sources/:id/fetch` |
| 路由 CRUD | `GET/POST /api/routings`、`GET/PATCH/DELETE /api/routings/:id` |
| INI 预览/提交 | `POST /api/routings/import/preview`、`POST /api/routings` |
| 组试算 | `POST /api/routings/:id/test-group` |
| Profile CRUD | `GET/POST /api/profiles`、`GET/PATCH/DELETE /api/profiles/:id` |
| 预览/刷新 | `POST /api/profiles/:id/preview`、`POST /api/profiles/:id/refresh` |
| token 轮换 | `POST /api/subscription-token/rotate`（设置页） |
| 规则集 pending | `GET /api/rulesets/pending`、`POST /api/rulesets/:rulesetId/approve`、`POST /api/rulesets/:rulesetId/reject` |
| 订阅/provider | `GET /sub/{profileId}.yaml?token=...`、`GET /p/{profileId}/{generationId}/{sourceId}.yaml?token=...` |
| 设置 | `GET/PUT /api/settings` |

API 类型由 OpenAPI 生成；前端不手写重复 DTO。

## 移动端

- `Grid.useBreakpoint` 判断窄屏。
- 窄屏隐藏路由、Base、导入向导、预览编辑等复杂编辑器，展示 `Alert` 或只读 `Descriptions`/`Table`。
- 保留订阅 URL 复制、二维码、刷新、启停等轻操作。
- 不写自研响应式 CSS；只用 AntD 断点与组件属性。

## 构建与运行

- 构建期：CI/Docker builder 使用 Node + pnpm + Vite 生成 `web/dist`；`dist` 不入库。
- 运行期：Go 以 `--web-dir` 提供静态文件，未知路径回退 `index.html`；API/`/sub`/`/p` 优先。
- 运行镜像：Go 二进制 + `web/` + mihomo + geodata；无 Node 运行时。
- 开发期：Vite dev server 代理 API；Node 只存在于开发环境。

## 测试

- Vitest + Testing Library 覆盖：导入向导、组编辑器、规则集 pending diff、订阅复制、移动端隐藏编辑器。
- Playwright 冒烟：登录 → 加源 → 导入 INI → 建 profile → 预览 → 复制订阅。
- 静态约束检查：无自研 CSS 文件、无内联样式、无 `Drawer`、无 ProComponents/Tailwind/拖拽库；组件导入只来自 AntD 与允许的编辑器/基础设施库。
