import { useState } from 'react'
import { useNavigate } from 'react-router'
import { useMutation, useQueryClient } from '@tanstack/react-query'
import {
  App as AntdApp,
  Badge,
  Button,
  Card,
  Flex,
  Form,
  Input,
  Modal,
  Popconfirm,
  Select,
  Space,
  Table,
  Tag,
  Typography,
  type TableProps,
} from 'antd'
import { EyeOutlined, PlusOutlined } from '@ant-design/icons'
import {
  refreshProfileRequest,
  useCreateProfile,
  useDeleteProfile,
  useProfiles,
} from '../api/profiles'
import { queryKeys } from '../api/keys'
import { useRoutings } from '../api/routings'
import { useSources } from '../api/sources'
import type { ProfileInput, ProfileSummary } from '../api/types'
import { LoadingBlock } from '../components/DiagnosticsTable'
import { ErrorAlert } from '../components/ErrorAlert'
import { useIsMobile } from '../hooks/useIsMobile'
import { useAppStore } from '../store/app'
import { errorMessage } from '../utils/errors'
import { formatDateTime } from '../utils/format'
import { profileStatusMeta } from '../utils/status'

interface CreateProfileValues {
  name: string
  routing_id: string
  source_ids: string[]
  output_mode: 'inline' | 'providers'
}

function CreateProfileModal({ open, onClose }: { open: boolean; onClose: () => void }) {
  const [form] = Form.useForm<CreateProfileValues>()
  const navigate = useNavigate()
  const isMobile = useIsMobile()
  const sources = useSources()
  const routings = useRoutings()
  const createProfile = useCreateProfile()
  const setCurrentProfileId = useAppStore((state) => state.setCurrentProfileId)

  const handleCreate = async () => {
    let values: CreateProfileValues
    try {
      values = await form.validateFields()
    } catch {
      return
    }
    const input: ProfileInput = {
      name: values.name,
      routing_id: values.routing_id,
      source_ids: values.source_ids ?? [],
      output: { mode: values.output_mode },
      enabled: true,
    }
    try {
      const created = await createProfile.mutateAsync(input)
      if (!created.id) {
        throw new Error('服务未返回新 profile id，无法进入编辑器')
      }
      form.resetFields()
      createProfile.reset()
      setCurrentProfileId(created.id)
      onClose()
      navigate(`/profiles/${created.id}`)
    } catch {
      // 创建失败保留弹窗并展示服务端错误。
    }
  }

  return (
    <Modal
      title="新建 Profile"
      open={open}
      centered
      destroyOnHidden
      width={isMobile ? '100%' : 720}
      onCancel={() => {
        form.resetFields()
        createProfile.reset()
        onClose()
      }}
      footer={
        <Space>
          <Button
            onClick={() => {
              form.resetFields()
              createProfile.reset()
              onClose()
            }}
          >
            取消
          </Button>
          <Button
            type="primary"
            loading={createProfile.isPending}
            onClick={() => {
              void handleCreate()
            }}
          >
            创建并编辑
          </Button>
        </Space>
      }
    >
      {createProfile.isError ? <ErrorAlert error={createProfile.error} title="创建 Profile 失败" /> : null}
      {sources.isError ? <ErrorAlert error={sources.error} title="源列表加载失败" /> : null}
      {routings.isError ? <ErrorAlert error={routings.error} title="路由列表加载失败" /> : null}
      <Form form={form} layout="vertical" initialValues={{ source_ids: [], output_mode: 'inline' }}>
        <Form.Item name="name" label="名称" rules={[{ required: true, message: '请输入 Profile 名称' }]}>
          <Input placeholder="例如 路由器" />
        </Form.Item>
        <Form.Item
          name="routing_id"
          label="Routing"
          rules={[{ required: true, message: '请选择 Routing' }]}
        >
          <Select
            loading={routings.isPending}
            placeholder="选择原生 routing"
            options={(routings.data ?? [])
              .filter((routing) => Boolean(routing.id))
              .map((routing) => ({
                value: routing.id as string,
                label: routing.name ?? routing.id ?? '',
              }))}
          />
        </Form.Item>
        <Form.Item name="source_ids" label="源子集与顺序">
          <Select
            mode="multiple"
            loading={sources.isPending}
            placeholder="选择源；顺序在编辑器中调整"
            options={(sources.data ?? [])
              .filter((source) => Boolean(source.id))
              .map((source) => ({
                value: source.id as string,
                label: source.name ?? source.id ?? '',
              }))}
          />
        </Form.Item>
        <Form.Item name="output_mode" label="输出模式" rules={[{ required: true }]}>
          <Select
            options={[
              { value: 'inline', label: '内联（inline）' },
              { value: 'providers', label: 'Provider 模式' },
            ]}
          />
        </Form.Item>
      </Form>
    </Modal>
  )
}

/** Profile 列表：源顺序、routing、当前 generation/状态与快捷操作。 */
export function ProfilesPage() {
  const navigate = useNavigate()
  const { message } = AntdApp.useApp()
  const queryClient = useQueryClient()
  const profiles = useProfiles()
  const deleteProfile = useDeleteProfile()
  const refreshProfile = useMutation({
    mutationFn: refreshProfileRequest,
    onSuccess: () => {
      void queryClient.invalidateQueries({ queryKey: queryKeys.profiles })
    },
  })
  const [createOpen, setCreateOpen] = useState(false)

  const handleDelete = async (profile: ProfileSummary) => {
    if (!profile.id) {
      return
    }
    try {
      await deleteProfile.mutateAsync(profile.id)
      message.success('Profile 已删除')
    } catch (error) {
      message.error(`删除失败：${errorMessage(error)}`)
    }
  }

  const handleRefresh = async (profile: ProfileSummary) => {
    if (!profile.id) {
      return
    }
    try {
      const result = await refreshProfile.mutateAsync(profile.id)
      if (result.status === 'published') {
        message.success('刷新成功，当前配置已发布')
      } else {
        message.warning(
          result.status === 'stale' ? '刷新失败，继续使用当前配置' : '生成或校验失败',
        )
      }
    } catch (error) {
      message.error(`刷新失败：${errorMessage(error)}`)
    }
  }

  const columns: TableProps<ProfileSummary>['columns'] = [
    {
      title: '名称',
      dataIndex: 'name',
      render: (_value, record) => (
        <Button type="link" onClick={() => navigate(`/profiles/${record.id ?? ''}`)} disabled={!record.id}>
          {record.name ?? record.id ?? '未命名 Profile'}
        </Button>
      ),
    },
    {
      title: '启用',
      dataIndex: 'enabled',
      width: 90,
      render: (_value, record) => (
        <Badge
          status={record.enabled ? 'success' : 'default'}
          text={record.enabled ? '已启用' : '已停用'}
        />
      ),
    },
    {
      title: '源数量',
      dataIndex: 'source_count',
      width: 100,
      render: (value: number | undefined) => value ?? 0,
    },
    {
      title: 'Routing',
      dataIndex: 'routing_id',
      render: (value: string | undefined) =>
        value ? (
          <Button type="link" size="small" onClick={() => navigate(`/routing/${value}`)}>
            {value}
          </Button>
        ) : (
          '—'
        ),
    },
    {
      title: '当前状态',
      key: 'status',
      render: (_value, record) => {
        const meta = profileStatusMeta(record.current?.status, record.current?.stale ?? false)
        return <Badge status={meta.status} text={meta.text} />
      },
    },
    {
      title: 'Generation',
      key: 'generation',
      render: (_value, record) =>
        record.current?.generation ? (
          <Typography.Text code ellipsis>
            {record.current.generation}
          </Typography.Text>
        ) : (
          '—'
        ),
    },
    {
      title: '更新时间',
      key: 'updated_at',
      render: (_value, record) => formatDateTime(record.current?.updated_at),
    },
    {
      title: '操作',
      key: 'actions',
      render: (_value, record) => (
        <Space size="small" wrap>
          <Button size="small" onClick={() => navigate(`/profiles/${record.id ?? ''}`)} disabled={!record.id}>
            编辑
          </Button>
          <Button
            size="small"
            icon={<EyeOutlined />}
            onClick={() => navigate(`/profiles/${record.id ?? ''}/preview`)}
            disabled={!record.id}
          >
            预览
          </Button>
          <Button
            size="small"
            onClick={() => {
              void handleRefresh(record)
            }}
            disabled={!record.id}
          >
            刷新
          </Button>
          <Popconfirm
            title="删除 Profile"
            description="将同时清理当前配置与 provider 内容。"
            okText="删除"
            cancelText="取消"
            onConfirm={() => {
              void handleDelete(record)
            }}
          >
            <Button size="small" danger disabled={!record.id}>
              删除
            </Button>
          </Popconfirm>
        </Space>
      ),
    },
  ]

  return (
    <Flex vertical gap="middle">
      <Typography.Title level={4}>Profiles</Typography.Title>
      <Card
        title="Profile 列表"
        extra={
          <Button
            type="primary"
            icon={<PlusOutlined />}
            onClick={() => {
              setCreateOpen(true)
            }}
          >
            新建 Profile
          </Button>
        }
      >
        <Flex vertical gap="middle">
          {profiles.isError ? (
            <ErrorAlert
              error={profiles.error}
              title="Profile 列表加载失败"
              onRetry={() => {
                void profiles.refetch()
              }}
            />
          ) : profiles.isPending ? (
            <LoadingBlock />
          ) : (
            <Table<ProfileSummary>
              rowKey={(record) => record.id ?? record.name ?? ''}
              loading={profiles.isFetching}
              columns={columns}
              dataSource={profiles.data ?? []}
              scroll={{ x: 'max-content' }}
              pagination={{ pageSize: 10, showSizeChanger: false }}
              locale={{ emptyText: '尚无 Profile；新建后即可生成订阅配置' }}
            />
          )}
          <Tag color="blue">删除被引用的源/路由时服务端返回 409，需要先调整 Profile。</Tag>
        </Flex>
      </Card>
      <CreateProfileModal
        open={createOpen}
        onClose={() => {
          setCreateOpen(false)
        }}
      />
    </Flex>
  )
}
