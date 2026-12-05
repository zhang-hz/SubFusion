import { App as AntdApp, Form, Input, Modal } from 'antd'
import { useNavigate } from 'react-router'
import { useLogout, usePasswordChange } from '../api/auth'
import { ErrorAlert } from '../components/ErrorAlert'

interface PasswordFormValues {
  current_password: string
  new_password: string
  confirm_password: string
}

interface PasswordModalProps {
  open: boolean
  onClose: () => void
}

/** 修改管理员密码；成功后所有会话失效，需要重新登录。 */
export function PasswordModal({ open, onClose }: PasswordModalProps) {
  const [form] = Form.useForm<PasswordFormValues>()
  const { message } = AntdApp.useApp()
  const navigate = useNavigate()
  const passwordChange = usePasswordChange()
  const logout = useLogout()

  const handleCancel = () => {
    form.resetFields()
    passwordChange.reset()
    onClose()
  }

  const handleSubmit = async () => {
    let values: PasswordFormValues
    try {
      values = await form.validateFields()
    } catch {
      return
    }
    try {
      await passwordChange.mutateAsync({
        current_password: values.current_password,
        new_password: values.new_password,
      })
    } catch {
      // 错误通过下方 ErrorAlert 展示，保留弹窗让用户修正。
      return
    }
    message.success('密码已修改，请使用新密码重新登录')
    form.resetFields()
    onClose()
    try {
      await logout.mutateAsync()
    } catch {
      // 改密后服务端已使会话失效，登出失败不影响跳转登录页。
    }
    navigate('/login', { replace: true })
  }

  return (
    <Modal
      open={open}
      title="修改管理员密码"
      okText="保存"
      cancelText="取消"
      confirmLoading={passwordChange.isPending}
      onOk={() => {
        void handleSubmit()
      }}
      onCancel={handleCancel}
      destroyOnHidden
    >
      {passwordChange.isError ? <ErrorAlert error={passwordChange.error} title="修改密码失败" /> : null}
      <Form form={form} layout="vertical" preserve={false}>
        <Form.Item
          name="current_password"
          label="当前密码"
          rules={[{ required: true, message: '请输入当前密码' }]}
        >
          <Input.Password autoComplete="current-password" />
        </Form.Item>
        <Form.Item
          name="new_password"
          label="新密码"
          rules={[{ required: true, message: '请输入新密码' }]}
        >
          <Input.Password autoComplete="new-password" />
        </Form.Item>
        <Form.Item
          name="confirm_password"
          label="确认新密码"
          dependencies={['new_password']}
          rules={[
            { required: true, message: '请再次输入新密码' },
            ({ getFieldValue }) => ({
              validator(_rule, value: string) {
                if (!value || getFieldValue('new_password') === value) {
                  return Promise.resolve()
                }
                return Promise.reject(new Error('两次输入的密码不一致'))
              },
            }),
          ]}
        >
          <Input.Password autoComplete="new-password" />
        </Form.Item>
      </Form>
    </Modal>
  )
}
