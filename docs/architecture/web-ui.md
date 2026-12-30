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
- `DNS 配置`、`GeoIP 配置` 是顶层入口，作用于当前 Profile：DNS 使用独立的 per-profile DNS 模型编辑器，GeoIP 复用 Profile 编辑器的 Base 子页。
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
| `/dns` | DNS 配置（当前 Profile DNS 模型） | Card / Tag / Alert / Empty / Tabs / Table / Modal / Form / Select / Input / InputNumber / Switch / Segmented / Tooltip |
| `/geoip` | GeoIP 配置（当前 Profile Base） | Card / Tag / Alert / Empty / Tabs / Form / Select / InputNumber / CodeMirror |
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
- **Base**：子 `Tabs` GeoIP / Raw；同一编辑器在顶层 GeoIP 配置页复用，默认打开 GeoIP 子 Tab。DNS 不在此编辑：`nameserver` / `fallback` / `default-nameserver` / `direct-nameserver` / `nameserver-policy` 由当前 Profile 的 DNS 模型编译生成，高级 DNS 字段在 DNS 配置页的「高级」子页编辑；顶层 GeoIP 配置页顶部提供“DNS 配置”按钮直达 `/dns`。`proxy-server-nameserver` 与 `proxy-server-nameserver-policy` 由系统按源自动生成，DNS 配置页与 Raw 都不提供编辑，Raw 写入返回 422 `BASE_MANAGED_DNS`。Base 不展示固定的 DNS 归属、管理入口或受管 DNS `Alert`。
  - **GeoIP**：`geodata-mode`、`geodata-loader`、`geo-auto-update`、`geo-update-interval` 与 `geox-url` 四个 URL；表单展示 Base 覆盖值，placeholder 展示 mihomo 默认值，留空保存会删除 Base 覆盖并回退到内核默认，`恢复内核默认` 清除全部覆盖并发送 `null`。
  - **Raw**：完整 YAML CodeMirror，保留其他段与未知字段；保存含受管 DNS 的 Raw 展示后端 422 `BASE_MANAGED_DNS`，Profile 已启用 DNS 模型时写入 `nameserver` / `fallback` / `default-nameserver` / `direct-nameserver` / `nameserver-policy` 展示 422 `BASE_DNS_MODEL_MANAGED`，均不静默丢弃文本。Raw 有未保存修改时 GeoIP 子页只读（可放弃 Raw 修改）；GeoIP 有未保存修改时 Raw 只读且顶部保存被阻断，避免互相覆盖。GeoIP 保存成功后同步草稿 `base` 与 Raw 页；Raw 保存成功后重新拉取 Base 视图。
  - 结构化 GeoIP 保存通过 `PATCH /api/profiles/:id/base` 独立提交；Raw 与其他 Profile 字段由顶部保存（`PATCH /api/profiles/:id`）提交。顶部保存同样受后端模型约束：Base 写入模型-owned 字段返回 422 `BASE_DNS_MODEL_MANAGED`。
- **Output**：inline/providers、provider interval/health-check。
- **Subscription**：订阅 URL 可复制、`QRCode`、stale/pending `Alert`。

右侧预览面板：

- 顶部 `Alert`/`Badge` 显示预览是否过期、校验是否通过、generation/stale。
- 内容用只读 CodeMirror 或 `Descriptions` 摘要。
- 表单改动只标记“预览已过期”；完整生成由显式“刷新预览”或保存触发，避免每次按键都拉取上游与校验。

## 顶层 DNS / GeoIP 配置页

顶层入口“DNS 配置”（`/dns`）与“GeoIP 配置”（`/geoip`）位于 Profiles 与订阅之间，导航、面包屑与页面标题使用同一文案。两者都以顶部 Profile Select 当前选中的 Profile 为对象；卡片头部展示“当前 Profile：<名称>”，不展示固定的页面级归属、受管 DNS 或保存刷新 `Alert`。保留的 info/warning `Alert` 均带 AntD 关闭按钮，关闭后本页/本弹窗内不再显示；校验错误汇总 `DnsIssuesAlert`、字段错误与 API `ErrorAlert` 保持不可关闭。

无 Profile、未选择 Profile 或选中的 Profile 已不存在时，`CurrentProfileGate` 展示 `Empty` 与“去 Profiles”按钮，不挂载编辑器、不请求该 Profile 的配置。桌面端提供返回 Profiles、返回 Profile 编辑与打开预览入口，GeoIP 页另提供“DNS 配置”按钮；切换 Profile 时按新 Profile 重新加载并重建草稿，存在未保存修改或保存进行中时先弹确认，取消则保持当前 Profile。离开页面由 `useUnsavedGuard` 拦截确认。窄屏隐藏编辑器并展示可关闭的 `Alert`，不请求配置，仅保留跳转入口。

### DNS 配置页

`/dns` 是当前 Profile 的 DNS 模型编辑器，唯一数据源为 `GET/PUT /api/profiles/{id}/dns`；模型接管 `nameserver`、`fallback`、`default-nameserver`、`direct-nameserver`、`nameserver-policy`，其余高级 DNS 字段仍存 Base。页面不展示固定的归属、`proxy-server-nameserver` 自动生成或保存刷新 `Alert`；保存成功消息注明“当前配置未自动刷新”，需预览页“刷新发布”或订阅触发重新生成。`source=legacy`/`derived=true` 时仅显示 `来源：Base DNS 派生` 标记与后端真实 `warnings`（`服务端提示` 可关闭；无独立的派生 `Alert`，后端不再发出 `DNS_MODEL_DERIVED`）；模型模式显示 `来源：DNS 模型`。

四个子页共享同一份页面草稿（源 / 分组 / 策略 / 高级）与顶部唯一的“保存 DNS”按钮：

- **DNS 源**：`Table` 展示名称（含源 ID）、协议、地址、参数摘要、引用分组与操作；添加/编辑用居中 `Modal`。编辑器从 mihomo server 字符串解析出受支持协议（`https`/`http`/`tls`/`quic`/`udp`/`tcp`/纯 IP/`system`/`dhcp`/`rcode`/`ts`/`et`）、主机/IP、端口、DoH 路径与常用参数（`h3`、`skip-cert-verify`、`name-cert-verify`、`ecs`、`proxy`）；`proxy` 按 mihomo 语义写作裸片段（`#组名`/`#en0`/`#RULES`），其余参数写作 `key=value`。片段中的未知参数、裸片段与当前协议未展示的参数按原顺序保留，界面列出“已保留的片段”；未知协议、带用户名/密码或无法表示的 URL 形态回退到“原始 server 字符串”模式，保存前用与后端一致的语法校验。预览区实时展示最终 server 字符串；源 ID 自动生成（`sN`）且不可修改，源名称必须唯一。被分组引用的源不能直接删除，删除入口提示引用分组。
- **DNS 分组**：`Table` 展示名称、成员数、有序成员标签、策略角色/规则引用与操作；添加/编辑 `Modal` 提供名称、有序成员表与“添加源到分组”`Select`，成员用上移/下移/移除调整（禁止拖拽）；成员不能为空或重复。被策略角色或规则引用的分组不能删除并提示引用位置；分组 ID 自动生成（`gN`），名称唯一。
- **DNS 策略**：角色组 `Select` 将分组分配给 `nameserver`（必填）、`fallback`、`default-nameserver`、`direct-nameserver`（可空，不选即编译省略对应字段）；`default-nameserver` 组内包含非纯 IP/`system` 源时由校验错误汇总提示并阻断保存。规则 `Table` 展示顺序、`domain`/`suffix_plus`/`suffix_dot`/`geosite`/`rule_set`、规则值、编译后的 policy key、目标组与上移/下移/删除；同一 `Modal` 完成新增/编辑，`rule_set` 需对应 Base `rule-providers`（由后端校验）。规则值、目标组与重复 key 在编辑器和页面中前端预检；GeoIP 不是 mihomo `nameserver-policy` 的合法 key：规则表以 `geoip 不合法` 标记，规则编辑器保留可关闭的上下文警告，并引导到 `fallback 组 + fallback-filter`（`geoip`/`geoip-code`/`geosite`/`ipcidr`/`domain`）或 `geosite` 规则；策略页不再重复展示固定大提示。`fallback-filter` 在本页与 `fallback` 组一起编辑，仅在选中 fallback 组时生效；卡片说明区分“解析结果 IP 不属于 `geoip-code` 地区或命中 IP 段时改用 fallback 组”与“域名 / GeoSite 命中时只查 fallback 组”。表单用 AntD 2×2 栅格（`Row align="top"`、统一 gutter、移动端 `xs=24`）：首行“GeoIP 结果判断” + “IP 段命中（改用 fallback）”，次行“GeoSite 命中（只查 fallback）” + “域名命中（只查 fallback）”，四项均 `md=12`，两行半宽边界与各行标签/控件基线对齐。GeoIP 结果判断为 `Switch` + `Input` 组合控件（`addonBefore="不在"`、`addonAfter="地区时改用 fallback"`），保留 `fallback-filter geoip` / `fallback-filter geoip-code` 的 `aria-label` 与 `geoip` / `geoip-code` 语义：`required` 与字段错误只随 `geoip` 开关，关闭时 `geoip-code` 禁用并忽略其值（允许为空），开启且为空时就地报错；`ipcidr` / `geosite` / `domain` 的原始字段名与行为放入 tooltip。未选择 fallback 组时字段仍可编辑，仅由卡片说明提示生效条件，不弹出固定 `Alert`，也不使用独立 `Alert` 解释。`fallback-filter` 的本地校验问题归入 DNS 策略子页，保存失败时停留在本页并展示校验汇总。
- **高级**：编辑其余高级 DNS 字段：`enable`、`prefer-h3`、`ipv6`、`ipv6-timeout`、`use-hosts`、`use-system-hosts`、`respect-rules`、`fallback-lazy-query`、`listen`、`listen-routing-mark`、`enhanced-mode`、`fake-ip-range`、`fake-ip-range6`、`fake-ip-filter`、`fake-ip-filter-mode`、`fake-ip-ttl`、`cache-algorithm`、`cache-max-size`、`direct-nameserver-follow-policy`。卡片分为 `基础开关`、`监听与解析`、`fake-ip`、`缓存`：`监听与解析` 的 `listen` / `listen-routing-mark` / `ipv6-timeout` 为 8/8/8；`fake-ip` 六字段按三行 12/12 成对排列（`enhanced-mode` + `fake-ip-range`、`fake-ip-range6` + `fake-ip-ttl`、`fake-ip-filter` + `fake-ip-filter-mode`）；`缓存` 的 `cache-algorithm` / `cache-max-size` 为 12/12。所有栅格行使用 `align="top"` 与统一 gutter，移动端 `xs=24`；`listen`、`fake-ip-filter` 等长说明迁入 tooltip，必要的 placeholder 保留。`fallback-filter` 不在本页重复编辑，也不展示 fallback-filter 位置或保存字段范围等固定 info 提示；Base 中保留的未知 DNS 字段只读展示（可关闭警告），保存时不发送、不删除。

保存提交完整 `{model, advanced}`（全部 20 个已知高级字段）到 `PUT /api/profiles/{id}/dns`：保存前先做本地模型/高级字段校验，失败时切到首个问题子页并提示；保存中禁用保存与编辑入口；失败保留草稿并展示后端真实错误与诊断（`DNS_MODEL_INVALID`、`BASE_INVALID`、`BASE_MANAGED_DNS` 等），按 `details[].location.field` 自动切到对应子页。成功后以响应重建草稿与基线、`source` 切为 `model`，更新 DNS 视图缓存并丢弃旧 Profile/Base 缓存，使 Profile 编辑器与 Raw 立即读到移除模型-owned 字段后的新 Base。保存不自动刷新当前已发布配置。

### GeoIP 配置页

`/geoip` 复用 `ProfileBaseEditor`（GeoIP / Raw，默认 GeoIP 子 Tab），编辑当前 Profile Base 中的 GeoIP/GeoSite 字段；`保存 GeoIP` 通过 `PATCH /api/profiles/:id/base` 只提交发生变化的覆盖字段，回退默认时发送 `null`。Raw 是完整 Base 覆盖，由页面“保存 Raw”通过 `PATCH /api/profiles/:id` 提交，失败（含 422）展示真实错误并保留文本。DNS 不在此页编辑，页面顶部操作区提供“DNS 配置”按钮跳转 `/dns`；不展示归属、DNS 管理说明或受管 DNS 固定提示。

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
| Profile Base 结构化配置 | `GET/PATCH /api/profiles/:id/base`（GeoIP 视图与更新；DNS 模型-owned 字段由模型接管；系统生成的 proxy-server DNS 不可编辑/覆盖；模型存在时写入模型-owned 字段返回 `BASE_DNS_MODEL_MANAGED`） |
| Profile DNS 模型 | `GET/PUT /api/profiles/:id/dns`（源/分组/策略 + 高级 DNS 字段；无模型时从 Base 派生并展示 `warnings`；`DNS_MODEL_INVALID` / `BASE_INVALID` / `BASE_MANAGED_DNS`；保存成功同步 Profile/Base 缓存） |
| 预览/验证/刷新 | `POST /api/profiles/:id/preview`（含 `validation`）、`POST /api/profiles/:id/refresh` |
| token 轮换 | `POST /api/subscription-token/rotate`（设置页） |
| 规则集 pending | `GET /api/rulesets/pending`、`POST /api/rulesets/:rulesetId/approve`、`POST /api/rulesets/:rulesetId/reject` |
| 订阅/provider | `GET /sub/{profileId}.yaml?token=...`、`GET /p/{profileId}/{generationId}/{sourceId}.yaml?token=...` |
| 设置 | `GET/PUT /api/settings` |

API 类型由 OpenAPI 生成；前端不手写重复 DTO。

## 移动端

- `Grid.useBreakpoint` 判断窄屏。
- 窄屏隐藏路由、Base、顶层 DNS / GeoIP 配置页、导入向导、预览编辑等复杂编辑器，展示 `Alert` 或只读 `Descriptions`/`Table`；顶层配置页不请求 `base`/`dns` 配置，仅保留跳转入口，隐藏编辑器提示可关闭。
- 路由同步弹窗在窄屏保留居中 `Modal`、来源入口与 URL 层的完整安全展示 URL、层数量、脱敏说明、差异摘要、遍历节点总数和手工修改/不自动刷新警告，隐藏完整 diff 表、导入树明细与逐类统计。
- 保留订阅 URL 复制、二维码、刷新、启停等轻操作。
- 不写自研响应式 CSS；只用 AntD 断点与组件属性。

## 构建与运行

- 构建期：CI/Docker builder 使用 Node + pnpm + Vite 生成 `web/dist`；`dist` 不入库。
- 运行期：Go 以 `--web-dir` 提供静态文件，未知路径回退 `index.html`；API/`/sub`/`/p` 优先。
- 运行镜像：Go 二进制 + `web/` + mihomo + geodata；无 Node 运行时。
- 开发期：Vite dev server 代理 API；Node 只存在于开发环境。

## 测试

- Vitest + Testing Library 覆盖：导入向导、组编辑器、规则集 pending diff、路由 INI 同步（可用性/加载/diff/无变化遍历文案/来源完整展示路径（入口 + URL 层）与层数量/账号与查询参数不泄漏/不渲染假链接/不可刷新 URL 来源仍展示路径与原因/导入树统计与可展开层级/镜像缓存提示/确认替换/错误/窄屏隐藏完整 diff 与树明细/列表入口）、来源展示脱敏与导入树统计/镜像判定工具函数、订阅复制、配置验证页成功/失败/未运行/provider 模式、Profile Base 的 GeoIP 保存、Raw 同步、`BASE_MANAGED_DNS`/`BASE_DNS_MODEL_MANAGED` 422 展示、Raw 与结构化只读互锁、被删固定提示不再出现、保留 info/warning 的关闭按钮与关闭行为（含错误仍展示）、DNS 源/分组/策略/高级四子页（协议构建与 raw 兜底、未知参数保留、成员/规则上移下移、角色与 default-nameserver 校验、GeoIP 非法 key 规则编辑器上下文警告与关闭、重复 key、保存完整 `{model, advanced}`、422 诊断与子页定位、旧 Base 派生来源标记与切换模型、fallback-filter 2×2 栅格与字段顺序、GeoIP 组合控件关闭禁用 code、required 仅随开关、开启为空报错、关闭后允许空值保存、高级三卡片栅格与成对布局、长提示迁入 tooltip、Profile 切换与未保存守卫、保存中禁用、Raw/Profile 缓存同步）、GeoIP 顶层页（默认子 Tab、顶部 DNS 配置入口、保存与恢复内核默认、Raw 422、切换 Profile 与未保存守卫）、无 Profile 空态、入口导航、移动端隐藏编辑器与可关闭提示。
- Playwright 冒烟（`web/e2e/profile-base.spec.ts`、`web/e2e/profile-base-pages.spec.ts`）在真实 Chromium 中覆盖 Profile Base 的 GeoIP 保存、CodeMirror Raw 同步、受管 DNS 与模型-owned DNS 422；顶层 DNS 页的侧栏入口、四子页、源/分组/策略新增与保存、固定提示移除、保留 warning 关闭、高级三卡片与 fallback-filter 2×2 栅格对齐、标签/输入基线与半宽边界、tooltip 迁移、GeoIP 开关禁用/报错/payload、旧 Base 派生来源标记与 422 诊断；GeoIP 页保存与 Raw 422、顶部 DNS 配置入口、切换 Profile 确认、无 Profile 空态与窄屏隐藏；Base API、真实生成与 `mihomo -t` 链路由 Go 集成测试与本地真实 server 验证覆盖。
- Playwright 冒烟：登录 → 加源 → 导入 INI → 建 profile → 预览 → 复制订阅。
- 静态约束检查：无自研 CSS 文件、无内联样式、无 `Drawer`、无 ProComponents/Tailwind/拖拽库；组件导入只来自 AntD 与允许的编辑器/基础设施库。
