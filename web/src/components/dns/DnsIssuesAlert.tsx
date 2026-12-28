import { Alert, Flex, Typography } from 'antd'
import type { DnsValidationIssue } from '../../utils/dnsDraft'

interface DnsIssuesAlertProps {
  title: string
  issues: readonly DnsValidationIssue[]
}

/** 各 DNS 子页的保存前校验问题列表；无问题时不渲染。 */
export function DnsIssuesAlert({ title, issues }: DnsIssuesAlertProps) {
  if (issues.length === 0) {
    return null
  }
  return (
    <Alert
      type="error"
      showIcon
      title={title}
      description={
        <Flex vertical gap={4}>
          {issues.map((issue, index) => (
            <Typography.Text key={`${issue.section}-${index}`}>{issue.message}</Typography.Text>
          ))}
        </Flex>
      }
    />
  )
}
