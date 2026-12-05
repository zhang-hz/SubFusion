import { Flex, Spin, Table, Tag, Typography, type TableProps } from 'antd'
import type { Diagnostic } from '../api/types'
import { severityTagColor } from '../utils/status'

function locationText(location: Diagnostic['location']): string {
  if (!location) {
    return '—'
  }
  const entries = Object.entries(location).map(([key, value]) => `${key}: ${String(value)}`)
  return entries.length > 0 ? entries.join(', ') : '—'
}

interface DiagnosticsTableProps {
  diagnostics: Diagnostic[]
}

/** 校验/生成/导入诊断的只读表格：severity、code、来源、位置、提示。 */
export function DiagnosticsTable({ diagnostics }: DiagnosticsTableProps) {
  const columns: TableProps<Diagnostic>['columns'] = [
    {
      title: '级别',
      dataIndex: 'severity',
      width: 90,
      render: (_value, record) => (
        <Tag color={severityTagColor[record.severity] ?? 'default'}>
          {record.severity === 'warning' ? '警告' : '错误'}
        </Tag>
      ),
    },
    {
      title: '错误码',
      dataIndex: 'code',
      width: 160,
      render: (value: string) => <Typography.Text code>{value}</Typography.Text>,
    },
    { title: '来源', dataIndex: 'scope', width: 140, render: (value: string | undefined) => value ?? '—' },
    {
      title: '位置',
      dataIndex: 'location',
      width: 200,
      render: (_value, record) => locationText(record.location),
    },
    { title: '消息', dataIndex: 'message' },
    { title: '提示', dataIndex: 'hint', render: (value: string | undefined) => value ?? '—' },
  ]

  return (
    <Table<Diagnostic>
      size="small"
      rowKey={(record) => `${record.code}-${record.message}`}
      pagination={diagnostics.length > 20 ? { pageSize: 20 } : false}
      columns={columns}
      dataSource={diagnostics}
      locale={{ emptyText: '没有诊断信息' }}
    />
  )
}

interface LoadingBlockProps {
  tip?: string
}

export function LoadingBlock({ tip = '加载中' }: LoadingBlockProps) {
  return (
    <Flex justify="center" align="center" gap="middle">
      <Spin />
      <Typography.Text type="secondary">{tip}</Typography.Text>
    </Flex>
  )
}
