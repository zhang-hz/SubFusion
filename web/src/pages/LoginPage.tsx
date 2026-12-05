import { App as AntdApp, Button, Card, Col, Form, Input, Layout, Row, Space, Tag, Typography } from 'antd'
import { LockOutlined } from '@ant-design/icons'
import { Navigate, useLocation, useNavigate } from 'react-router'
import { useLogin, useSession } from '../api/auth'
import { LoadingBlock } from '../components/DiagnosticsTable'
import { errorMessage } from '../utils/errors'

const { Header, Content } = Layout

interface LoginFormValues {
  password: string
}

interface LoginLocationState {
  from?: string
}

/** 登录页只使用 AntD 组件；已登录时直接回到目标页。 */
export function LoginPage() {
  const session = useSession()
  const login = useLogin()
  const navigate = useNavigate()
  const location = useLocation()
  const { message } = AntdApp.useApp()
  const [form] = Form.useForm<LoginFormValues>()

  const locationState = location.state as LoginLocationState | null
  const target = locationState?.from ?? '/'

  if (session.isPending) {
    return <LoadingBlock tip="正在确认登录状态" />
  }
  if (session.data) {
    return <Navigate to={target} replace />
  }

  const handleFinish = async (values: LoginFormValues) => {
    try {
      await login.mutateAsync({ password: values.password })
    } catch {
      // 登录失败由表单上方的错误文案展示真实原因（401/429/网络）。
      return
    }
    message.success('登录成功')
    navigate(target, { replace: true })
  }

  return (
    <Layout>
      <Header>
        <Space size="middle" align="center">
          <Tag color="blue">SubFusion</Tag>
        </Space>
      </Header>
      <Content>
        <Card variant="borderless">
          <Row justify="center">
            <Col xs={22} sm={16} md={12} lg={8}>
              <Card>
                <Space orientation="vertical" size="large">
                  <Space align="center">
                    <LockOutlined />
                    <Typography.Title level={4}>管理员登录</Typography.Title>
                  </Space>
                  {login.isError ? (
                    <Typography.Text type="danger">{errorMessage(login.error)}</Typography.Text>
                  ) : null}
                  <Form
                    form={form}
                    layout="vertical"
                    requiredMark={false}
                    onFinish={(values) => {
                      void handleFinish(values)
                    }}
                  >
                    <Form.Item
                      name="password"
                      label="密码"
                      rules={[{ required: true, message: '请输入管理员密码' }]}
                    >
                      <Input.Password
                        prefix={<LockOutlined />}
                        autoComplete="current-password"
                        placeholder="管理员密码"
                      />
                    </Form.Item>
                    <Form.Item>
                      <Button type="primary" htmlType="submit" block loading={login.isPending}>
                        登录
                      </Button>
                    </Form.Item>
                  </Form>
                </Space>
              </Card>
            </Col>
          </Row>
        </Card>
      </Content>
    </Layout>
  )
}
