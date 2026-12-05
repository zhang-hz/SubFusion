import type { ReactNode } from 'react'
import { Space, Tag, Typography } from 'antd'
import type { RoutingGroupMember } from '../api/types'
import { memberKindLabels, type RulesetSourceLike } from '../utils/routingLabels'

/** GroupMemberTags 把成员选择器渲染为“类型：值”的 Tag 列表。 */
export function GroupMemberTags({ members }: { members?: RoutingGroupMember[] }) {
  if (!members?.length) {
    return <>—</>
  }
  return (
    <Space wrap size="small">
      {members.map((member, index) => (
        <Tag key={`${member.kind ?? ''}-${member.value ?? ''}-${index}`}>
          {memberKindLabels[member.kind ?? ''] ?? member.kind ?? '—'}：{member.value ?? ''}
        </Tag>
      ))}
    </Space>
  )
}

/** RulesetSourceText 渲染规则集来源：URL、GEOSITE/GEOIP 编码或内联条数。 */
export function RulesetSourceText({ ruleset }: { ruleset: RulesetSourceLike }): ReactNode {
  switch (ruleset.kind) {
    case 'url':
      return (
        <Typography.Text copyable ellipsis>
          {ruleset.url ?? '—'}
        </Typography.Text>
      )
    case 'geosite':
      return <Typography.Text code>{ruleset.geosite ?? '—'}</Typography.Text>
    case 'geoip':
      return <Typography.Text code>{ruleset.geoip ?? '—'}</Typography.Text>
    default:
      return <Typography.Text>{ruleset.inline?.length ?? ruleset.items ?? 0} 条内联规则</Typography.Text>
  }
}
