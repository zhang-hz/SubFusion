import { Fragment } from 'react'
import {
  Alert,
  Button,
  Collapse,
  Descriptions,
  Flex,
  Modal,
  Space,
  Tag,
  Typography,
  type DescriptionsProps,
} from 'antd'
import type { ImportPreview, Routing, RoutingImportSource } from '../api/types'
import { useSettings } from '../api/settings'
import { DiagnosticsTable, LoadingBlock } from './DiagnosticsTable'
import { ErrorAlert } from './ErrorAlert'
import { ImportDiagnostics, ImportDiffSection, ImportTreeView } from './ImportPreview'
import { summarizeDiff } from '../utils/importDiff'
import {
  displayImportSourceReference,
  mirrorMayCacheUpdates,
  summarizeImportTree,
  treeTraversalHeadline,
} from '../utils/routingSync'

const sourceOriginNotice = '同步来源取自 INI 导入时提交的 URL/层；要更换来源请重新用 INI URL 导入。'
const sourceRedactionNotice = 'URL 的账号/查询参数已隐藏。'
const sourceSyncNotice =
  '点击同步 INI 会从该来源重新遍历导入树并展示 diff；Profile 刷新/订阅不会自动回拉 INI。'

/** SourceReference 展示一条安全来源引用：保留可辨认路径，不渲染可点击链接。 */
function SourceReference({ value }: { value: string | undefined }) {
  const display = displayImportSourceReference(value)
  if (!display) {
    return <>—</>
  }
  return <Typography.Text code>{display}</Typography.Text>
}

/** SourceReferenceList 逐行展示一组来源引用；空列表明确显示“无”。 */
function SourceReferenceList({ values }: { values: string[] | undefined }) {
  const displays = (values ?? []).map(displayImportSourceReference).filter(Boolean)
  if (displays.length === 0) {
    return <>无</>
  }
  return (
    <>
      {displays.map((display, index) => (
        <Fragment key={`${index}-${display}`}>
          {index > 0 ? <br /> : null}
          <Typography.Text code>{display}</Typography.Text>
        </Fragment>
      ))}
    </>
  )
}

/** sourceItems 生成来源 Descriptions 条目：入口、URL 层数量与完整 URL 层。 */
function sourceItems(source: RoutingImportSource | undefined): NonNullable<DescriptionsProps['items']> {
  const urls = source?.urls ?? []
  const layers = source?.layers ?? []
  const items: NonNullable<DescriptionsProps['items']> = [
    { key: 'entry', label: '来源入口', children: <SourceReference value={source?.entry} /> },
    { key: 'url-layer-count', label: 'URL 层数量', children: `${urls.length} 层` },
    { key: 'url-layers', label: 'URL 层', children: <SourceReferenceList values={urls} /> },
  ]
  if (layers.length > 0) {
    items.push({
      key: 'layers',
      label: '其他层（上传/粘贴/本地）',
      children: <SourceReferenceList values={layers} />,
    })
  }
  return items
}

/** hasSourceReferences 判断来源摘要是否还有可展示的引用（入口、URL 层或其他层）。 */
function hasSourceReferences(source: RoutingImportSource): boolean {
  return Boolean(source.entry) || (source.urls?.length ?? 0) > 0 || (source.layers?.length ?? 0) > 0
}

/**
 * RoutingSourceAlert 展示当前 routing 的 INI 来源状态：可同步时说明来源与
 * 替换语义；不可同步或原生路由时展示真实原因。
 */
export function RoutingSourceAlert({ routing }: { routing: Routing }) {
  const source = routing.import_source
  if (!source) {
    return (
      <Alert
        type="info"
        showIcon
        title="原生 routing，没有 INI 同步来源"
        description="该路由不是从 INI 导入的，没有保存的可拉取来源；请手工编辑 YAML，或通过 INI 导入创建可从 URL 同步的路由。"
      />
    )
  }
  if (!source.refreshable) {
    return (
      <Alert
        type="info"
        showIcon
        title="此路由不可同步 INI"
        description={
          <Flex vertical gap="small">
            {hasSourceReferences(source) ? (
              <Descriptions size="small" column={{ xs: 1, md: 2 }} items={sourceItems(source)} />
            ) : null}
            <Typography.Text>
              {source.reason || '保存的导入来源不是可刷新的 URL 来源'}。如需同步，请重新用 INI URL 导入。
            </Typography.Text>
            <Typography.Text>{sourceOriginNotice}</Typography.Text>
            <Typography.Text type="secondary">
              {sourceRedactionNotice}Profile 刷新/订阅不会自动回拉 INI；不可刷新来源只能按保存快照使用。
            </Typography.Text>
          </Flex>
        }
      />
    )
  }
  return (
    <Alert
      type="info"
      showIcon
      title="此路由可从保存的 INI URL 来源同步"
      description={
        <Flex vertical gap="small">
          {hasSourceReferences(source) ? (
            <Descriptions size="small" column={{ xs: 1, md: 2 }} items={sourceItems(source)} />
          ) : null}
          <Typography.Text>{sourceOriginNotice}</Typography.Text>
          <Typography.Text>{sourceRedactionNotice}</Typography.Text>
          <Typography.Text>{sourceSyncNotice}</Typography.Text>
          <Typography.Text type="secondary">
            同步为手动触发，使用当前设置（GitHub 镜像、allow_private_sources）重新拉取入口与整棵导入树（整文件
            import、!!import: 片段与 YAML imports），先展示 diff、确认后才整体替换；替换不会自动刷新 Profile
            当前配置，需在 Profile 预览或订阅时重新生成。
          </Typography.Text>
        </Flex>
      }
    />
  )
}

interface RoutingSyncModalProps {
  open: boolean
  routing: Routing
  isMobile: boolean
  preview: ImportPreview | undefined
  loading: boolean
  error: unknown
  commitError: unknown
  confirming: boolean
  onRetry: () => void
  onClose: () => void
  onConfirm: () => void
}

/**
 * RoutingSyncModal 展示一次“同步 INI”的结果：加载、真实错误/诊断、来源与
 * 本次重新遍历的导入树统计、与当前 routing 的 diff（桌面端复用
 * ImportDiffSection；窄屏只展示摘要）和确认整体替换。
 */
export function RoutingSyncModal({
  open,
  routing,
  isMobile,
  preview,
  loading,
  error,
  commitError,
  confirming,
  onRetry,
  onClose,
  onConfirm,
}: RoutingSyncModalProps) {
  const diff = preview?.diff
  const failed = Boolean(preview && !preview.import_id)
  const changed = diff?.changed === true
  const diagnostics = preview?.diagnostics ?? []
  const duplicates = preview?.report?.duplicates?.length ?? 0
  const busy = loading || (!preview && !error)
  // A failed confirmation consumes the one-shot import_id; retrying requires a
  // fresh sync, so the modal stops offering replacement until it is reopened.
  const confirmable = changed && !failed && !commitError
  const stats = summarizeImportTree(preview?.tree)
  const settings = useSettings({ enabled: open })
  const mirrorConfigured = mirrorMayCacheUpdates(settings.data)
  const source = routing.import_source

  return (
    <Modal
      title="同步 INI 来源"
      open={open}
      centered
      destroyOnHidden
      width={isMobile ? '100%' : 1100}
      onCancel={onClose}
      mask={{ closable: !confirming }}
      footer={
        confirmable ? (
          <Space>
            <Button onClick={onClose} disabled={confirming}>
              取消
            </Button>
            <Button type="primary" danger loading={confirming} onClick={onConfirm}>
              确认整体替换
            </Button>
          </Space>
        ) : (
          <Button onClick={onClose} disabled={confirming}>
            关闭
          </Button>
        )
      }
    >
      <Flex vertical gap="middle">
        <Alert
          type="info"
          showIcon
          title="同步会重新遍历整棵导入树，只生成预览"
          description={
            <Flex vertical gap="small">
              <Typography.Text>{sourceSyncNotice}</Typography.Text>
              <Typography.Text>{sourceOriginNotice}</Typography.Text>
              <Typography.Text>{sourceRedactionNotice}</Typography.Text>
              <Typography.Text>
                使用当前设置（GitHub 镜像、allow_private_sources）重新拉取保存的 URL 入口、层与全部导入引用（整文件
                import、!!import: 片段与 YAML imports），并复用导入时的同一套 INI 解析；确认替换前当前 routing
                保持不变。
              </Typography.Text>
            </Flex>
          }
        />
        {mirrorConfigured ? (
          <Alert
            type="warning"
            showIcon
            title="已启用 GitHub 镜像，镜像缓存可能延迟上游更新"
            description="同步请求已带 Cache-Control: no-cache 与 Pragma: no-cache，但镜像或 CDN 仍可能返回旧缓存；若未看到预期变更，请稍后重试或检查镜像设置。"
          />
        ) : null}
        {source ? (
          <Flex vertical gap="small">
            <Typography.Title level={5}>同步来源</Typography.Title>
            <Descriptions size="small" column={{ xs: 1, md: 2 }} items={sourceItems(source)} />
          </Flex>
        ) : null}
        {!busy && !error && preview && !failed && preview.tree && !isMobile ? (
          <Flex vertical gap="small">
            <Typography.Title level={5}>本次重新遍历的导入树</Typography.Title>
            <Space wrap>
              <Tag>节点总数 {stats.total}</Tag>
              <Tag>入口 {stats.entry}</Tag>
              <Tag>层 {stats.layer}</Tag>
              <Tag>片段 {stats.fragment}</Tag>
              <Tag>文档 {stats.document}</Tag>
              <Tag>URL 拉取 {stats.fetched}</Tag>
            </Space>
            <Collapse
              items={[
                {
                  key: 'import-tree',
                  label: `查看导入层级（${stats.total} 个节点）`,
                  children: <ImportTreeView tree={preview.tree} />,
                },
              ]}
            />
          </Flex>
        ) : null}
        {commitError ? (
          <Flex vertical gap="small">
            <ErrorAlert error={commitError} title="确认替换失败，当前 routing 未修改" />
            <Typography.Text type="secondary">
              本次预览可能已无法再次提交；请关闭弹窗后重新点击“同步 INI”再试。
            </Typography.Text>
          </Flex>
        ) : null}
        {busy ? (
          <LoadingBlock tip="正在从保存的 INI 来源拉取并解析" />
        ) : error ? (
          <ErrorAlert error={error} title="同步失败" onRetry={onRetry} />
        ) : preview ? (
          failed ? (
            <Flex vertical gap="middle">
              <Alert
                type="error"
                showIcon
                title="同步失败：未生成可提交的 routing"
                description="上游不可达或 INI 非法时不会产生可提交的半成品；当前 routing 保持不变，请按下方诊断修复来源。"
              />
              <Typography.Title level={5}>诊断（{diagnostics.length}）</Typography.Title>
              <DiagnosticsTable diagnostics={diagnostics} />
            </Flex>
          ) : (
            <Flex vertical gap="middle">
              {changed ? (
                <>
                  {isMobile ? (
                    <Alert
                      type="warning"
                      showIcon
                      title="上游 INI 与当前 routing 有差异"
                      description={`${
                        stats.total > 0
                          ? `本次重新遍历 ${stats.total} 个导入节点（入口 ${stats.entry}、层 ${stats.layer}、片段 ${stats.fragment}、文档 ${stats.document}）。`
                          : ''
                      }差异摘要：${summarizeDiff(diff!)}。确认后当前模型与所有手工修改（含未保存编辑）都会被上游解析结果替换，且不保留历史版本；窄屏不展示完整差异表与导入树明细，请在桌面端查看。`}
                    />
                  ) : (
                    <ImportDiffSection diff={diff!} target={routing} />
                  )}
                  <Alert
                    type="info"
                    showIcon
                    title="替换后不会自动刷新 Profile 当前配置"
                    description="routing 模型整体替换后，已发布的 Profile 当前配置保持不变；需要在 Profile 预览或订阅请求时重新生成。页面中尚未保存的 YAML 编辑也会丢失。"
                  />
                </>
              ) : (
                <Flex vertical gap="middle">
                  <Alert
                    type="success"
                    showIcon
                    title={treeTraversalHeadline(stats)}
                    description="本次同步重新拉取了 URL 入口与整棵导入树（整文件 import、!!import: 片段与 YAML imports）；上游解析结果与当前 routing 模型完全一致，无需替换；当前 routing 保持不变。"
                  />
                  {preview.routing ? (
                    <Space wrap>
                      <Tag>组 {preview.routing.counts.groups}</Tag>
                      <Tag>规则集 {preview.routing.counts.rulesets}</Tag>
                      <Tag>规则 {preview.routing.counts.rules}</Tag>
                    </Space>
                  ) : null}
                </Flex>
              )}
              {diagnostics.length > 0 || duplicates > 0 ? (
                <>
                  <Typography.Title level={5}>诊断（{diagnostics.length}）</Typography.Title>
                  <ImportDiagnostics preview={preview} />
                </>
              ) : null}
            </Flex>
          )
        ) : null}
      </Flex>
    </Modal>
  )
}
