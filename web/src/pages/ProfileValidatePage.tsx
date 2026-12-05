import { useEffect, useRef, type ReactNode } from 'react'
import { useNavigate, useParams } from 'react-router'
import {
  Alert,
  Button,
  Card,
  Collapse,
  Descriptions,
  Flex,
  Space,
  Steps,
  Tag,
  Typography,
} from 'antd'
import { EyeOutlined, ReloadOutlined, SafetyCertificateOutlined } from '@ant-design/icons'
import { useProfile, usePreviewProfile } from '../api/profiles'
import type { MihomoCheck, PreviewResult, Validation } from '../api/types'
import { DiagnosticsTable, LoadingBlock } from '../components/DiagnosticsTable'
import { ErrorAlert } from '../components/ErrorAlert'
import { useIsMobile } from '../hooks/useIsMobile'
import { formatBytes, formatDateTime } from '../utils/format'

type StepStatus = 'wait' | 'process' | 'finish' | 'error'

interface StageItem {
  key: string
  title: string
  status: StepStatus
  content: ReactNode
}

/** 配置文本的字节数；未生成配置时返回空值，不猜测大小。 */
function configBytes(config: string | undefined): number | undefined {
  if (!config) {
    return undefined
  }
  return new TextEncoder().encode(config).length
}

/** 毫秒耗时；亚毫秒的阶段显示 <1 ms，避免把真实耗时显示成 0。 */
function elapsedText(milliseconds: number): string {
  return milliseconds === 0 ? '<1 ms' : `${milliseconds} ms`
}

/** 一个外部检查的耗时说明；未执行时不给耗时。 */
function durationText(check: MihomoCheck | undefined): string {
  if (!check || check.duration_ms === undefined) {
    return '未执行'
  }
  return elapsedText(check.duration_ms)
}

/** mihomo 阶段的一句话结果；未执行时不写成通过。 */
function mihomoSummary(check: MihomoCheck, ok: boolean): string {
  const parts = [
    check.version ? `版本 ${check.version}` : '版本未知',
    `退出码 ${check.exit_code}`,
    check.timed_out ? '超时' : undefined,
    durationText(check),
  ].filter(Boolean)
  return `${ok ? '通过' : '失败'}：${parts.join(' · ')}`
}

/** 诊断里是否有 provider 合成阶段的错误。 */
function hasProviderDiagnostics(validation: Validation): boolean {
  return (validation.diagnostics ?? []).some(
    (diagnostic) => diagnostic.severity === 'error' && diagnostic.code.startsWith('PROV_'),
  )
}

/** 把服务端 validation 映射成四步真实状态；未执行阶段不渲染为通过或失败。 */
function validationStages(preview: PreviewResult): StageItem[] {
  const validation = preview.validation
  const diagnostics = preview.diagnostics
  const generationFailed = !validation && !preview.ok && diagnostics.some((d) => d.severity === 'error')
  const bytes = configBytes(preview.config)

  const generationContent = validation
    ? [
        preview.generation ? `generation ${preview.generation}` : 'generation 未返回',
        bytes === undefined ? undefined : `配置 ${formatBytes(bytes)}`,
        `耗时 ${elapsedText(validation.generation_ms)}`,
      ]
        .filter(Boolean)
        .join(' · ')
    : generationFailed
      ? '生成阶段失败，未进入配置校验；失败原因见下方诊断。'
      : '生成阶段未完成。'

  const internalContent = validation
    ? `${validation.internal_ok ? '通过' : '失败'} · 内部耗时 ${elapsedText(validation.internal_ms)}`
    : '未运行（生成未进入校验）'

  let mihomoContent: string
  let mihomoStatus: StepStatus
  if (!validation) {
    mihomoStatus = 'wait'
    mihomoContent = '未运行（生成未进入校验）'
  } else if (!validation.internal_ok) {
    mihomoStatus = 'wait'
    mihomoContent = '未运行（内部语义校验未通过）'
  } else {
    mihomoStatus = validation.mihomo_ok ? 'finish' : 'error'
    mihomoContent = mihomoSummary(validation.mihomo, validation.mihomo_ok)
  }

  let providerStatus: StepStatus
  let providerContent: string
  if (!validation) {
    providerStatus = 'wait'
    providerContent = '未运行（生成未进入校验）'
  } else if (validation.output_mode !== 'providers') {
    providerStatus = 'wait'
    providerContent = '不适用（内联模式不执行 provider 合成校验）'
  } else if (validation.provider_mihomo) {
    const check = validation.provider_mihomo
    providerStatus = check.exit_code === 0 && !check.timed_out ? 'finish' : 'error'
    providerContent = mihomoSummary(check, providerStatus === 'finish')
  } else if (validation.internal_ok && validation.mihomo_ok) {
    providerStatus = 'error'
    providerContent = hasProviderDiagnostics(validation)
      ? 'provider 合成校验未通过（合成配置阶段失败，未运行 mihomo）'
      : 'provider 合成校验未运行，且没有可展示的 provider 结果'
  } else {
    providerStatus = 'wait'
    providerContent = '未运行（前序校验阶段未通过）'
  }

  return [
    {
      key: 'generate',
      title: '生成候选',
      status: generationFailed ? 'error' : 'finish',
      content: generationContent,
    },
    {
      key: 'internal',
      title: '内部语义校验',
      status: validation ? (validation.internal_ok ? 'finish' : 'error') : 'wait',
      content: internalContent,
    },
    {
      key: 'mihomo',
      title: 'mihomo -t',
      status: mihomoStatus,
      content: mihomoContent,
    },
    {
      key: 'provider',
      title: 'provider 合成校验',
      status: providerStatus,
      content: providerContent,
    },
  ]
}

/** 折叠显示的原始输出；输出已由服务端截断。 */
function OutputBlock({ output }: { output: string }) {
  const lines = output.split('\n')
  return (
    <Flex vertical gap="small">
      <Typography.Text type="secondary">
        服务端已截断原始输出（上限约 8 KiB）；完整退出码与诊断见上方步骤。
      </Typography.Text>
      <Flex vertical>
        {lines.map((line, index) => (
          <Typography.Text code key={`${index}-${line}`}>
            {line === '' ? ' ' : line}
          </Typography.Text>
        ))}
      </Flex>
    </Flex>
  )
}

function ValidationSummary({ preview, profileName }: { preview: PreviewResult; profileName: string }) {
  const validation = preview.validation
  const providers = validation?.output_mode === 'providers'
  const bytes = configBytes(preview.config)
  return (
    <Descriptions
      size="small"
      bordered
      column={{ xs: 1, sm: 2, lg: 3 }}
      items={[
        { key: 'profile', label: 'Profile', children: profileName },
        { key: 'generation', label: 'Generation', children: preview.generation ?? '—' },
        {
          key: 'bytes',
          label: '配置字节数',
          children: bytes === undefined ? '—' : `${bytes} 字节`,
        },
        {
          key: 'checked',
          label: '校验时间',
          children: formatDateTime(validation?.checked_at),
        },
        {
          key: 'mode',
          label: '输出模式',
          children: validation ? validation.output_mode : '—',
        },
        {
          key: 'version',
          label: 'mihomo 版本',
          children: validation
            ? validation.mihomo.version || (validation.internal_ok ? '—' : '未运行')
            : '—',
        },
        {
          key: 'exit',
          label: 'mihomo 退出码',
          children: validation
            ? validation.internal_ok
              ? String(validation.mihomo.exit_code)
              : '未运行'
            : '—',
        },
        {
          key: 'provider-exit',
          label: 'provider 退出码',
          children: providers
            ? (validation?.provider_mihomo?.exit_code ?? '未运行')
            : validation
              ? '不适用'
              : '—',
        },
        {
          key: 'stale',
          label: 'stale',
          children: preview.stale ? <Tag color="gold">stale</Tag> : '否',
        },
      ]}
    />
  )
}

/** 配置验证页：自动运行一次 preview，用 Steps 展示真实校验阶段；不发布。 */
export function ProfileValidatePage() {
  const { id } = useParams<{ id: string }>()
  const navigate = useNavigate()
  const isMobile = useIsMobile()
  const profile = useProfile(id)
  const preview = usePreviewProfile(id)
  const autoStartedRef = useRef(false)

  useEffect(() => {
    if (!id || autoStartedRef.current) {
      return
    }
    autoStartedRef.current = true
    void preview.mutateAsync({}).catch(() => {
      // 请求失败由 ErrorAlert 展示；验证页不伪造结果。
    })
  }, [id, preview])

  if (!id) {
    return (
      <Alert
        type="error"
        showIcon
        title="缺少 Profile ID"
        action={
          <Button size="small" onClick={() => navigate('/profiles')}>
            返回列表
          </Button>
        }
      />
    )
  }

  const runValidation = () => {
    void preview.mutateAsync({}).catch(() => {
      // 失败通过 ErrorAlert 展示。
    })
  }

  const data = preview.data
  const validation = data?.validation
  const stages = data ? validationStages(data) : []
  const outputPanels = []
  if (!isMobile && validation) {
    if (validation.mihomo.output) {
      outputPanels.push({
        key: 'mihomo-output',
        label: `mihomo -t 输出（退出码 ${validation.mihomo.exit_code}）`,
        children: <OutputBlock output={validation.mihomo.output} />,
      })
    }
    if (validation.provider_mihomo?.output) {
      outputPanels.push({
        key: 'provider-output',
        label: `provider 合成校验输出（退出码 ${validation.provider_mihomo.exit_code}）`,
        children: <OutputBlock output={validation.provider_mihomo.output} />,
      })
    }
  }

  return (
    <Flex vertical gap="middle">
      <Flex align="center" justify="space-between" wrap gap="small">
        <Space align="center" wrap>
          <Typography.Title level={4}>
            配置验证{profile.data?.name ? `：${profile.data.name}` : ''}
          </Typography.Title>
          {profile.data?.current?.stale ? <Tag color="gold">当前配置 stale</Tag> : null}
        </Space>
        <Space wrap>
          <Button onClick={() => navigate(`/profiles/${id}`)}>返回 Profile</Button>
          <Button icon={<EyeOutlined />} onClick={() => navigate(`/profiles/${id}/preview`)}>
            查看配置预览
          </Button>
          <Button
            type="primary"
            icon={<ReloadOutlined />}
            loading={preview.isPending}
            onClick={runValidation}
          >
            重新验证
          </Button>
        </Space>
      </Flex>

      {profile.isError ? (
        <ErrorAlert
          error={profile.error}
          title="Profile 详情加载失败"
          onRetry={() => {
            void profile.refetch()
          }}
        />
      ) : null}
      {preview.isError ? (
        <ErrorAlert error={preview.error} title="配置验证请求失败" onRetry={runValidation} />
      ) : null}

      {preview.isPending ? (
        <Card>
          <LoadingBlock tip="正在生成候选并运行内部校验、mihomo -t 与 provider 合成校验" />
        </Card>
      ) : !data ? (
        <Card>
          <Alert
            type="info"
            showIcon
            title="尚未运行验证"
            description="点击“重新验证”生成候选并依次执行内部语义校验、mihomo -t 与 provider 合成校验。"
          />
        </Card>
      ) : (
        <Flex vertical gap="middle">
          {!validation ? (
            <Alert
              type="warning"
              showIcon
              title="未运行配置验证"
              description="生成在进入校验前失败，因此没有内部语义校验、mihomo -t 与 provider 合成校验结果。本次未发布，当前配置保持不变；下方诊断是已收集到的真实原因。"
            />
          ) : !data.ok ? (
            <Alert
              type="error"
              showIcon
              title="验证未通过：未发布，当前配置保持不变"
              description="配置验证只运行生成与校验，不写 current_configs；当前订阅继续使用已发布的 generation。失败原因见验证步骤与诊断。"
            />
          ) : (
            <Alert
              type="success"
              showIcon
              title="验证通过（未发布）"
              description="本次只运行生成与校验，没有发布；需要发布时请到合并预览执行“刷新发布”，或等待订阅请求触发生成。"
            />
          )}
          <ValidationSummary preview={data} profileName={profile.data?.name ?? id} />
          <Card title="验证步骤">
            <Steps orientation="vertical" items={stages} />
          </Card>
          {data.diagnostics.length > 0 ? (
            <Card title={`诊断（${data.diagnostics.length}）`}>
              <DiagnosticsTable diagnostics={data.diagnostics} />
            </Card>
          ) : (
            <Card title="诊断">
              <Alert type="success" showIcon title="没有错误或警告诊断" />
            </Card>
          )}
          {isMobile ? (
            <Alert
              type="info"
              showIcon
              title="窄屏隐藏 mihomo 原始输出"
              description="结果摘要、验证步骤与诊断在窄屏可见；完整原始输出请在桌面端查看。"
            />
          ) : outputPanels.length > 0 ? (
            <Card title="原始输出">
              <Collapse items={outputPanels} />
            </Card>
          ) : null}
        </Flex>
      )}
      <Typography.Text type="secondary">
        <SafetyCertificateOutlined /> 配置验证与合并预览共用同一 preview 管线；发布仍由合并预览的“刷新发布”或订阅请求触发。
      </Typography.Text>
    </Flex>
  )
}
