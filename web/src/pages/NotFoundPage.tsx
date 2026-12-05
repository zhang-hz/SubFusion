import { Button, Result } from 'antd'
import { useNavigate } from 'react-router'

/** 未知路由的 AntD Result；不伪造内容。 */
export function NotFoundPage() {
  const navigate = useNavigate()
  return (
    <Result
      status="404"
      title="页面不存在"
      subTitle="该路由未在管理台中定义。"
      extra={
        <Button type="primary" onClick={() => navigate('/')}>
          返回概览
        </Button>
      }
    />
  )
}
