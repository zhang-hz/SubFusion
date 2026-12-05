import { Alert, Button, Space, Typography } from 'antd'
import { errorDetails, errorMessage } from '../utils/errors'

interface ErrorAlertProps {
  error: unknown
  title?: string
  onRetry?: () => void
}

/** 统一展示管理 API 的真实错误与诊断细节；不掩盖失败。 */
export function ErrorAlert({ error, title = '请求失败', onRetry }: ErrorAlertProps) {
  const diagnostics = errorDetails(error)
  return (
    <Alert
      type="error"
      showIcon
      title={title}
      description={
        <Space orientation="vertical" size={4}>
          <Typography.Text>{errorMessage(error)}</Typography.Text>
          {diagnostics.map((diagnostic, index) => (
            <Typography.Text type="secondary" key={`${diagnostic.code}-${index}`}>
              {diagnostic.code}: {diagnostic.message}
              {diagnostic.hint ? `（${diagnostic.hint}）` : ''}
            </Typography.Text>
          ))}
        </Space>
      }
      action={
        onRetry ? (
          <Button size="small" onClick={onRetry}>
            重试
          </Button>
        ) : undefined
      }
    />
  )
}
