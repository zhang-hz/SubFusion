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
│   └── Menu：概览 / 源管理 / 路由 / Profiles / DNS 配置 / GeoIP 配置 / 订阅 / 设置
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
- `DNS 配置`、`GeoIP 配置` 是顶层入口，作用于当前 Profile 的 Base；与 Profile 编辑器的 Base 子页复用同一编辑器。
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
| `/routing` | 路由列表 | Card / Table / Button / Modal / Tag / Tooltip |
| `/routing/:id` | 路由编辑器 | Tabs / Table / Select / Descriptions / Modal / Alert / Tooltip |
| `/routing/import` | INI 导入向导 | Steps / Upload.Dragger / Form / Table / Tree / Alert / Modal |
| `/profiles` | Profile 列表 | Card / List / Table / Badge / Button / Modal |
| `/profiles/:id` | Profile 编辑器 | Splitter / Tabs / Form / Table / Select / Switch / CodeMirror |
| `/profiles/:id/preview` | 合并预览 | Tabs / Table / Alert / Descriptions / CodeMirror |
| `/profiles/:id/validate` | 配置验证 | Steps / Descriptions / Table / Alert / Collapse / Button |
| `/dns` | DNS 配置（当前 Profile） | Card / Tag / Alert / Empty / Tabs / Form / Select / Switch / Collapse / CodeMirror |
| `/geoip` | GeoIP 配置（当前 Profile） | Card / Tag / Alert / Empty / Tabs / Form / Select / InputNumber / CodeMirror |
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

**列表**：`Table` 展示名称、类型 Tag（订阅链接/固定内容）、位置（URL 源显示 host，固定内容显示“固定内容”与正文大小）、格式、前缀、启用开关、拉取状态、最近拉取与操作。固定内容源不显示刷新按钮，状态列标注“无需刷新”；工具栏使用 `Input.Search`、`Select`、`Button`。

**详情/编辑**：

- Basic：`Form` 顶部用 `Segmented` 选择位置类型“订阅链接 / 固定内容”。
  - 订阅链接：编辑 URL、请求头、超时与刷新按钮；保存只提交 `url`（并清空 `content`）。
  - 固定内容：隐藏 URL、请求头、超时与刷新；用 CodeMirror 编辑正文，保存只提交 `content`（并清空 `url`）。
  - 切换位置类型只改变提交字段，保存时由服务端校验二选一互斥。
- 正文编辑使用 CodeMirror 本地状态 + ref 同步提交值，每次按键不进入 AntD Form 状态、不触发整页重渲染；粘贴 300KB 级正文仍可编辑。
- Preview：`Descriptions` 展示节点统计、节点域名、解析器推导链、hosts、ignored sections、告警。
- Raw：CodeMirror 只读查看源内容。

“测试”在未保存状态下也可执行；结果以 `Descriptions` + `Alert` 呈现。源页不提供节点浏览列表。

## 路由编辑器

`Tabs`：策略组 / 规则集 / 规则 / 原始 YAML。前三者读取路由详情返回的结构化模型摘要（`groups`/`rulesets`/`rules`），不提供结构化增删改；模型编辑在原始 YAML 中完成，保存前由服务端校验。

路由来源与同步：

- 顶部展示来源 `Alert`：可同步的 URL 导入路由用 `Descriptions` 展示来源入口与每个 URL 层的完整安全展示 URL（`scheme://host/path`；原 URL 带查询参数时以 `?<redacted>` 标记），并说明来源取自 INI 导入时提交的 URL/层、要更换来源须重新用 INI URL 导入、URL 的账号/查询参数已隐藏、点击同步会从该来源重新遍历整棵导入树并展示 diff、Profile 刷新/订阅不会自动回拉 INI，以及同步为手动触发、使用当前设置重新拉取、确认后才整体替换且不自动刷新 Profile 当前配置。不可刷新的导入路由同样展示已保存的来源引用（入口、URL 层与其他层文件）与 `import_source.reason`；原生 routing 明确说明没有 INI 同步来源。来源引用只作安全文本展示（AntD `Typography.Text`，不渲染可点击链接），长 URL 在 `Descriptions` 内换行。Header 的“同步 INI”按钮只有 `import_source.refreshable=true` 时可用，禁用时 Tooltip 给出原因。
- 点击“同步 INI”打开居中 `Modal`（宽 1100；窄屏 100%）：显示 loading，随后按结果展示真实错误/解析诊断、与当前 routing 的 diff（桌面端复用 `ImportDiffSection` 的 Table，含手工修改丢失警告）以及“替换后不会自动刷新 Profile 当前配置”的说明。同步只由手动点击触发，不自动轮询。
- 同步 Modal 展示来源与遍历证据：顶部 `Alert` 重申来源取自导入时提交的 URL/层、更换来源须重新导入、账号/查询参数已隐藏、点击同步重新遍历整棵导入树并展示 diff、Profile 刷新/订阅不会自动回拉 INI；来源区用 `Descriptions` 展示入口、URL 层数量与每个 URL 层的完整安全展示 URL（入口 + URL 层，不再只显示 host）并说明当前设置与替换语义；桌面端从本次响应的 `ImportTree` 递归计算并展示节点总数、`entry`/`layer`/`fragment`/`document` 计数与 URL 拉取引用数（`source=url` 的引用节点数），并用 AntD `Collapse` + `Tree` 提供可展开的完整导入层级。来源不可刷新时由顶部 `Alert` 展示已保存的 `reason`（含已保存来源引用）与同步按钮禁用原因。
- 无变化时明确显示“已重新遍历 N 个导入节点，上游内容与当前 routing 一致”，不提供替换；有差异时仍展示 diff 与替换确认。上游/解析失败展示真实诊断且不提供替换。
- 当前设置启用了 GitHub 镜像（前缀非空且范围未显式置空；范围缺失按内置默认启用）时，同步 Modal 以非阻断 `Alert` 提示镜像/CDN 缓存可能延迟上游更新，并说明同步请求已带 `Cache-Control: no-cache` / `Pragma: no-cache`；同步本身不因该提示被阻断。
- 有差异时“确认整体替换”复用 `POST /api/routings` 的 `{import_id, routing_id}`，成功后关闭弹窗、更新详情缓存与编辑器模型/计数；确认失败保留弹窗并展示真实错误，当前 routing 不变。替换后 Profile 当前配置不自动刷新。
- 路由列表的“INI 同步”列用 Tag 标识“可同步/不可同步”；可同步行提供“同步 INI”入口，跳转 `/routing/:id?sync=1` 并自动打开同步预览，不可同步行按钮禁用并提示原因。

**策略组**：

- 顶部 `Select` 选择 Profile，作为组匹配预览的节点池来源（源顺序与节点处理）。
- `Table`：序号、组名、类型、成员选择器、参数、操作。
  - 成员选择器按 `kind：value` 用 `Tag` 展示（all/match 正则/ref/literal/group_id/insert_group_id/source_group/node_type/port/server）。
  - 参数展示 url、interval、timeout、tolerance、strategy、hash_key；select 组没有参数时显示占位。
  - 每行“查看匹配节点”按所选 Profile 调用 `test-group` 真实展开该组，不生成完整配置、不写状态。
- 匹配结果用居中 `Modal`：匹配节点总数、成员明细（类型/匹配值/匹配数/样例）、完整匹配节点列表（分页表格，可滚动）；空展开显示空态。
- 无 Profile 时显示明确空态并给出“去创建 Profile”入口，匹配按钮禁用；未选择 Profile 时提示先选择。

**规则集**：

- 顶部 `Alert` 说明规则集来源是路由中间模型引用：生成最终配置时按已批准内容展开为内联 `rules`，不生成 rule-providers，最终 rules 以 Profile 预览为准。
- `Table`：序号、目标组、类型（URL/GEOSITE/GEOIP/INLINE）、标识（URL/伪规则编码/内联条数）、format、interval；内联规则集可展开查看规则行。
- 待确认规则集的 `Alert` 与 pending `Table` 放在规则集 Tab 内，不放到全局 header。

**规则**：

- `Table`：序号、类型、规则、目标（目标组是逗号分隔的最后一段）。
- 顶部 `Alert` 说明规则按顺序输出、MATCH 唯一且最后；`Descriptions` 展示 `enable_rules` 与 `overwrite_base_rules` 两个编译开关。
- 只展示路由模型的显式规则；规则集展开结果只在 Profile 预览/订阅的最终配置中体现。

**原始 YAML**：

- CodeMirror 编辑完整 routing YAML；保存前服务端校验。

**规则集 pending**：

- `Alert` 显示待确认数量。
- `Table` 列出规则集、URL、approved/pending 大小、拉取时间。
- 点击行打开居中 `Modal`，用 CodeMirror MergeView 展示 diff；`Button` 批准/拒绝。
- 批准后更新 Approved；生成仍由订阅/预览触发。

## INI 导入向导

`Steps` 四步：

1. **Input**：上传 `.ini`、粘贴、URL、zip、多 layer；选择 entrypoint。只填 URL 时第一个 URL 即入口、其余 URL 为层，提交确认页展示实际生效的入口。
2. **Resolve**：`Tree` 展示 ImportTree 层级（`ref`/`kind`/`source`/`items`/`hash`/`warnings`）；`Descriptions` 展示 import_id、入口与组/规则集/显式规则计数；不支持语法（INI013）用 `Alert` 汇总，诊断与重复定义用 `Table` 展示。不展示 `tree`/`report` 原始 JSON。
3. **Preview**：`Alert` 说明这里是路由中间模型——规则集保留 URL/GEOSITE/GEOIP/内联来源；提交后在 Profile 预览或订阅生成时按已批准内容展开为内联 `rules`，不生成 rule-providers，最终配置不含规则集 URL。`Tabs` 用 `Table` 展示组（名称/类型/成员选择器）、规则集（目标组/来源类型/来源/格式）、显式规则、诊断与 routing YAML；重新导入时附 diff。
4. **Commit**：`Modal` 确认，保存原生 routing + import_meta。提交成功的 `notification` 提供“去 Profiles 预览最终配置”入口，因为最终 `rules` 只在 Profile 生成时产生。

向导不生成最终配置，也不把中间模型伪装成最终 rules；最终展开结果以 Profile 预览/订阅为准。

重新导入走同一向导；完成前展示与当前 routing 的 diff，并提示整体替换会丢失手工修改。Commit 页说明 URL 导入会保存可刷新来源（之后可在编辑器“同步 INI”），含上传文件、zip、粘贴层或本地路径的导入保存为不可同步快照。

## Profile 编辑器

`Splitter` 左侧表单，右侧常驻预览。

**Tabs**：

- **Sources**：`Table rowSelection` 选择源；上移/下移调整顺序。顺序决定节点顺序、DNS policy 顺序与 `!!GROUPID`。源参数不在 profile 覆盖。
- **Routing**：`Select` 选择 routing；展示组/规则集/规则计数；跳转编辑。
- **Base**：子 `Tabs` DNS / GeoIP / Raw；同一编辑器在顶层 DNS / GeoIP 配置页复用，默认子 Tab 由入口决定。顶部 `Alert` 明确 `proxy-server-nameserver` 与 `proxy-server-nameserver-policy` 由系统按源自动生成，DNS 页不提供编辑，Raw 也不能覆盖。
  - **DNS**：AntD `Form`/`Switch`/`Select mode="tags"`/`Form.List`/`Collapse` 编辑 `enable`、`listen`、`ipv6`、`enhanced-mode`、`fake-ip-range`、`fake-ip-filter`、`use-hosts`、`respect-rules`、`default-nameserver`、`nameserver`、`fallback`、可展开的 `fallback-filter` 与可增删行的 `nameserver-policy`；`恢复模板默认` 清空覆盖。保存只提交与当前有效值不同的字段，回退默认时发送 `null`。
  - **GeoIP**：`geodata-mode`、`geodata-loader`、`geo-auto-update`、`geo-update-interval` 与 `geox-url` 四个 URL；表单展示 Base 覆盖值，placeholder 展示 mihomo 默认值/“留空使用内核默认”，`恢复内核默认` 清除全部覆盖并发送 `null`。
  - **Raw**：完整 YAML CodeMirror，保留其他段与未知字段；含受管 DNS 的保存展示后端 422 `BASE_MANAGED_DNS`，不静默丢弃文本。Raw 有未保存修改时 DNS/GeoIP 子页只读（可放弃 Raw 修改）；DNS/GeoIP 有未保存修改时 Raw 只读且顶部保存被阻断，避免互相覆盖。结构化保存成功后同步草稿 `base` 与 Raw 页；Raw 保存成功后重新拉取 Base 视图。
  - 结构化的 DNS/GeoIP 保存通过 `PATCH /api/profiles/:id/base` 独立提交；Raw 与其他 Profile 字段由顶部保存（`PATCH /api/profiles/:id`）提交。
- **Output**：inline/providers、provider interval/health-check。
- **Subscription**：订阅 URL 可复制、`QRCode`、stale/pending `Alert`。

右侧预览面板：

- 顶部 `Alert`/`Badge` 显示预览是否过期、校验是否通过、generation/stale。
- 内容用只读 CodeMirror 或 `Descriptions` 摘要。
- 表单改动只标记“预览已过期”；完整生成由显式“刷新预览”或保存触发，避免每次按键都拉取上游与校验。

## 顶层 DNS / GeoIP 配置页

顶层入口“DNS 配置”（`/dns`）与“GeoIP 配置”（`/geoip`）位于 Profiles 与订阅之间，导航、面包屑与页面标题使用同一文案。两者不持有独立数据：编辑对象是顶部 Profile Select 当前选中的 Profile 的 Base；卡片头部展示“当前 Profile：<名称>”，归属 `Alert` 说明这些配置归属于当前 Profile、保存在其 Base 中。

- 无 Profile、未选择 Profile 或选中的 Profile 已不存在时，展示 `Empty` 与“去 Profiles”按钮，不请求 Base、不伪造配置。
- 桌面端复用 `ProfileBaseEditor`：DNS 配置默认打开 DNS 子 Tab，GeoIP 配置默认打开 GeoIP 子 Tab，Raw 仍可编辑。结构化保存、恢复默认、422 `BASE_MANAGED_DNS` 与 Raw/结构化只读互锁沿用 Profile 编辑器的同一实现与 `PATCH /api/profiles/:id/base`。
- Raw 是 Profile 的完整 base 覆盖，由页面“保存 Raw”通过 `PATCH /api/profiles/:id` 提交；保存失败（含受管 DNS 422）展示真实错误并保留 Raw 文本。
- 切换顶部 Profile 时按新 Profile 重新加载 Base 与 Raw 草稿；存在未保存修改时先弹确认，取消则保持当前 Profile，确认后丢弃草稿并加载新 Profile。离开页面继续由 `useUnsavedGuard` 拦截确认。页面提供返回 Profiles、返回 Profile 编辑与打开预览入口。
- 窄屏隐藏编辑器并展示 `Alert`，不请求 Base；仅保留当前 Profile 归属与跳转入口。

### DNS 模型 API 约定（前端后续迁移）

Profile DNS 模型编辑器以后端 `GET/PUT /api/profiles/{id}/dns` 为唯一数据源；当前 Base DNS 表单是遗留学生路径，前端迁移前两者的字段归属约定如下：

- 模型接管 `nameserver`、`fallback`、`default-nameserver`、`direct-nameserver`、`nameserver-policy`；模型编辑器不再把 `nameserver`/`fallback`/`default-nameserver`/`nameserver-policy` 作为 Base 覆盖字段编辑。`direct-nameserver` 只通过模型编辑（旧 Base 可保留该字段，直到首次保存模型时移除）。
- 高级 DNS 字段（`enable`、`prefer-h3`、`ipv6`、`ipv6-timeout`、`use-hosts`、`use-system-hosts`、`respect-rules`、`fallback-filter`、`fallback-lazy-query`、`listen`、`listen-routing-mark`、`enhanced-mode`、`fake-ip-range`、`fake-ip-range6`、`fake-ip-filter`、`fake-ip-filter-mode`、`fake-ip-ttl`、`cache-algorithm`、`cache-max-size`、`direct-nameserver-follow-policy`）与未知 DNS 字段通过 `advanced` 编辑；`null` 删除 Base 覆盖。
- `GET /dns` 的 `source=legacy`/`derived=true` 表示模型由旧 Base 派生，只读；保存后切换为 `source=model`，Base 中模型-owned 字段被移除。`warnings` 必须展示（旧 Base 字段派生、模型-owned 残留、受管 proxy-server 忽略、`rule_set` 缺少 rule-provider 等）。
- 模型编辑：sources（id/name/server）、groups（有序 source id）、policy 角色组与规则（`domain`、`suffix_plus`、`suffix_dot`、`geosite`、`rule_set`）。`rule_set` 需要 Base `rule-providers` 同名项；GeoIP 不能作为 nameserver-policy key，按 GeoIP/GeoSite 区分 DNS 的入口引导到 `fallback-filter`（`geoip`/`geosite`）+ fallback 组。
- 保存错误：`DNS_MODEL_INVALID`（details 的 `location.field` 指向 `model.*`）、`BASE_INVALID`（`advanced.*`）、`BASE_MANAGED_DNS`（advanced 含 proxy-server 字段）；模型存在时 Raw 保存或 Base 表单若包含模型-owned 字段返回 `BASE_DNS_MODEL_MANAGED`，需展示真实错误并提示在 DNS 模型编辑器修改。
- `managed_dns`/`managed.keys` 始终提示 `proxy-server-nameserver` 与 `proxy-server-nameserver-policy` 由系统按源自动生成，模型与 Raw 均不可覆盖。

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

操作：配置验证、重新校验、刷新发布、下载。长操作显示 loading，允许取消；服务端超时返回诊断。

header 的“配置验证”入口跳转 `/profiles/:id/validate`；预览与验证都只生成候选，发布只发生在“刷新发布”或订阅请求。

## 配置验证页

路由 `/profiles/:id/validate`，与 Profile 编辑器、合并预览的“配置验证”入口对应。页面只调用 `POST /api/profiles/:id/preview`，不调用 refresh、不写 `current_configs`。

- 进入页面自动运行一次预览；`Spin`/`LoadingBlock` 展示加载中，请求失败显示 `ErrorAlert` 与重试；“重新验证”复用同一 preview mutation。
- `Steps`（`orientation="vertical"`，固定四步）按服务端 `validation` 渲染真实阶段：
  1. **生成候选**：完成时显示 generation 与配置字节数；校验未运行（`validation` 缺席）时该步显示失败或未运行，后续步骤显示“未运行”。
  2. **内部语义校验**：`validation.internal_ok`；耗时 `internal_ms`。
  3. **mihomo -t**：`validation.mihomo_ok`；说明展示版本、退出码、耗时与超时标记；未执行时显示“未运行（内部校验未通过）”，不显示通过。
  4. **provider 合成校验**：仅 `output_mode=providers` 适用；`provider_mihomo` 存在时按其退出码判定，缺席但前序阶段通过时判定为合成校验失败；inline 模式标注“不适用”。
- 汇总 `Descriptions`：profile、generation、config 字节数、`checked_at`、mihomo 版本/退出码、stale。
- 诊断用 `DiagnosticsTable`；`mihomo.output` 与 provider 输出用 `Collapse` 折叠展示，已由服务端截断。
- 失败时 `Alert` 明确“未发布，当前配置保持不变”；成功时说明“未发布，发布仍在预览/刷新”。
- 操作：重新验证、查看配置预览、返回 Profile；不提供发布按钮。
- 窄屏用 `Grid.useBreakpoint` 隐藏 mihomo 原始输出与折叠输出，保留 Steps、汇总与失败说明。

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
- `github_mirror_prefix`：GitHub 镜像前缀；留空关闭整个功能，仅作用于镜像范围内命中 host 的 GitHub 文件地址，实际请求为「前缀 + 原始地址」，保存时自动补结尾 `/`。
- `github_mirror_targets`：镜像替换范围，`Select mode="tags"` 编辑 host 列表；预填内置默认 host，可删除、回车新增，提供“恢复内置默认”按钮；说明 `github.com` 仅匹配 raw/blob 文件路径、其他 host 匹配全部路径、空列表表示全部不替换。
- 数据目录与保留策略展示；不提供配置历史/回滚。

## 状态与数据流

- **路由**：React Router 7；页面路由即 URL。
- **服务端状态**：TanStack Query 5；查询键按实体划分，mutation 后失效相关键。
- **全局 UI 状态**：Zustand 5，只存主题、当前 profile、少量布局状态。
- **表单**：AntD Form；校验规则与后端校验共用语义；不使用 RHF/Zod。
- **草稿**：编辑页拥有本地草稿；显式保存；离开时拦截未保存修改。
- **预览/验证**：预览请求携带草稿或已保存实体；返回 YAML、generation、诊断、DNS 矩阵、引用、provider 信息与 `validation` 分阶段报告。验证页只读该报告，不发布。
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
| 路由来源同步 | `POST /api/routings/:id/refresh`（预览 + diff；确认复用 `POST /api/routings`） |
| 组试算 | `POST /api/routings/:id/test-group` |
| Profile CRUD | `GET/POST /api/profiles`、`GET/PATCH/DELETE /api/profiles/:id` |
| Profile Base 结构化配置 | `GET/PATCH /api/profiles/:id/base`（DNS/GeoIP 视图与更新；系统生成的 proxy-server DNS 不可编辑/覆盖；geosite 可编辑） |
| Profile DNS 模型 | `GET/PUT /api/profiles/:id/dns`（模型源/组/策略 + 高级 DNS 字段；旧 Profile 派生只读；`DNS_MODEL_INVALID` / `BASE_INVALID` / `BASE_MANAGED_DNS` / `BASE_DNS_MODEL_MANAGED`；前端后续迁移） |
| 预览/验证/刷新 | `POST /api/profiles/:id/preview`（含 `validation`）、`POST /api/profiles/:id/refresh` |
| token 轮换 | `POST /api/subscription-token/rotate`（设置页） |
| 规则集 pending | `GET /api/rulesets/pending`、`POST /api/rulesets/:rulesetId/approve`、`POST /api/rulesets/:rulesetId/reject` |
| 订阅/provider | `GET /sub/{profileId}.yaml?token=...`、`GET /p/{profileId}/{generationId}/{sourceId}.yaml?token=...` |
| 设置 | `GET/PUT /api/settings` |

API 类型由 OpenAPI 生成；前端不手写重复 DTO。

## 移动端

- `Grid.useBreakpoint` 判断窄屏。
- 窄屏隐藏路由、Base（含顶层 DNS / GeoIP 配置页）、导入向导、预览编辑等复杂编辑器，展示 `Alert` 或只读 `Descriptions`/`Table`。
- 路由同步弹窗在窄屏保留居中 `Modal`、来源入口与 URL 层的完整安全展示 URL、层数量、脱敏说明、差异摘要、遍历节点总数和手工修改/不自动刷新警告，隐藏完整 diff 表、导入树明细与逐类统计。
- 保留订阅 URL 复制、二维码、刷新、启停等轻操作。
- 不写自研响应式 CSS；只用 AntD 断点与组件属性。

## 构建与运行

- 构建期：CI/Docker builder 使用 Node + pnpm + Vite 生成 `web/dist`；`dist` 不入库。
- 运行期：Go 以 `--web-dir` 提供静态文件，未知路径回退 `index.html`；API/`/sub`/`/p` 优先。
- 运行镜像：Go 二进制 + `web/` + mihomo + geodata；无 Node 运行时。
- 开发期：Vite dev server 代理 API；Node 只存在于开发环境。

## 测试

- Vitest + Testing Library 覆盖：导入向导、组编辑器、规则集 pending diff、路由 INI 同步（可用性/加载/diff/无变化遍历文案/来源完整展示路径（入口 + URL 层）与层数量/账号与查询参数不泄漏/不渲染假链接/不可刷新 URL 来源仍展示路径与原因/导入树统计与可展开层级/镜像缓存提示/确认替换/错误/窄屏隐藏完整 diff 与树明细/列表入口）、来源展示脱敏与导入树统计/镜像判定工具函数、订阅复制、配置验证页成功/失败/未运行/provider 模式、Profile Base 的 DNS/GeoIP 页面与保存、Raw 同步、`BASE_MANAGED_DNS` 422 展示、Raw 与结构化只读互锁、顶层 DNS/GeoIP 配置页（入口导航、默认子 Tab、保存与恢复默认、422、无 Profile 空态、切换 Profile 与未保存守卫、窄屏隐藏）、入口导航、移动端隐藏编辑器。
- Playwright 冒烟（`web/e2e/profile-base.spec.ts`、`web/e2e/profile-base-pages.spec.ts`）在真实 Chromium 中覆盖 Profile Base 的 DNS/GeoIP 保存、CodeMirror Raw 同步与受管 DNS 422，以及顶层 DNS/GeoIP 页面的侧栏入口、默认子 Tab、DNS/GeoIP 保存、Raw 受管 DNS 422、切换 Profile 确认、无 Profile 空态与窄屏隐藏；Base API、真实生成与 `mihomo -t` 链路由 Go 集成测试与本地真实 server 验证覆盖。
- Playwright 冒烟：登录 → 加源 → 导入 INI → 建 profile → 预览 → 复制订阅。
- 静态约束检查：无自研 CSS 文件、无内联样式、无 `Drawer`、无 ProComponents/Tailwind/拖拽库；组件导入只来自 AntD 与允许的编辑器/基础设施库。
