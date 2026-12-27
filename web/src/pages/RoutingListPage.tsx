import { useState } from 'react'
import { useNavigate } from 'react-router'
import {
  App as AntdApp,
  Button,
  Card,
  Flex,
  Form,
  Input,
  Modal,
  Popconfirm,
  Space,
  Table,
  Tag,
  Tooltip,
  Typography,
  type TableProps,
} from 'antd'
import { ImportOutlined, PlusOutlined, SyncOutlined } from '@ant-design/icons'
import { useCreateRouting, useDeleteRouting, useRoutings } from '../api/routings'
import type { RoutingSummary } from '../api/types'
import { LoadingBlock } from '../components/DiagnosticsTable'
import { ErrorAlert } from '../components/ErrorAlert'
import { useIsMobile } from '../hooks/useIsMobile'
import { errorMessage } from '../utils/errors'
import { formatDateTime } from '../utils/format'

interface CreateRoutingValues {
  name: string
}

// 新建路由的最小 native routing：一个 select 组与终端 MATCH，服务端 routing.Parse
// 与编辑器都接受；完整内容由用户在编辑器的原始 YAML 中维护。
const blankRoutingModel = `version: 1
groups:
  - name: Proxy
    type: select
    members:
      - all: true
rules:
  - "MATCH,Proxy"
`

/** 路由列表：查看/创建/删除原生 routing；INI 导入进入独立向导。 */
export function RoutingListPage() {
  const navigate = useNavigate()
  const isMobile = useIsMobile()
  const { message } = AntdApp.useApp()
  const routings = useRoutings()
  const createRouting = useCreateRouting()
  const deleteRouting = useDeleteRouting()
  const [createOpen, setCreateOpen] = useState(false)
  const [form] = Form.useForm<CreateRoutingValues>()

  const handleCreate = async () => {
    let values: CreateRoutingValues
    try {
      values = await form.validateFields()
    } catch {
      return
    }
    try {
      const created = await createRouting.mutateAsync({
        name: values.name,
        model: blankRoutingModel,
      })
      if (!created.id) {
        throw new Error('服务未返回新路由 id，无法进入编辑器')
      }
      form.resetFields()
      createRouting.reset()
      setCreateOpen(false)
      navigate(`/routing/${created.id}`)
    } catch {
      // 创建失败保留弹窗并展示服务端错误。
    }
  }

  const handleDelete = async (routing: RoutingSummary) => {
    if (!routing.id) {
      return
    }
    try {
      await deleteRouting.mutateAsync(routing.id)
      message.success('路由已删除')
    } catch (error) {
      message.error(`删除失败：${errorMessage(error)}`)
    }
  }

  const columns: TableProps<RoutingSummary>['columns'] = [
    {
      title: '名称',
      dataIndex: 'name',
      render: (_value, record) => (
        <Button type="link" onClick={() => navigate(`/routing/${record.id ?? ''}`)} disabled={!record.id}>
          {record.name ?? record.id ?? '未命名路由'}
        </Button>
      ),
    },
    {
      title: '组',
      dataIndex: ['counts', 'groups'],
      width: 90,
      render: (value: number | undefined) => value ?? '—',
    },
    {
      title: '规则集',
      dataIndex: ['counts', 'rulesets'],
      width: 100,
      render: (value: number | undefined) => value ?? '—',
    },
    {
      title: '规则',
      dataIndex: ['counts', 'rules'],
      width: 90,
      render: (value: number | undefined) => value ?? '—',
    },
    {
      title: '更新时间',
      dataIndex: 'updated_at',
      render: (value: string | undefined) => formatDateTime(value),
    },
    {
      title: 'INI 同步',
      key: 'sync',
      width: 110,
      render: (_value, record) =>
        record.refreshable ? <Tag color="blue">可同步</Tag> : <Tag>不可同步</Tag>,
    },
    {
      title: '操作',
      key: 'actions',
      render: (_value, record) => (
        <Space size="small">
          <Tooltip
            title={
              record.refreshable
                ? '打开编辑器并同步保存的 INI URL 来源'
                : '该路由没有可同步的 URL 来源；打开编辑器查看原因'
            }
          >
            <span>
              <Button
                size="small"
                icon={<SyncOutlined />}
                disabled={!record.refreshable}
                onClick={() => navigate(`/routing/${record.id ?? ''}?sync=1`)}
              >
                同步 INI
              </Button>
            </span>
          </Tooltip>
          <Button size="small" onClick={() => navigate(`/routing/${record.id ?? ''}`)} disabled={!record.id}>
            编辑
          </Button>
          <Popconfirm
            title="删除路由"
            description="被 Profile 引用时服务端会拒绝删除（409）。"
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
      <Typography.Title level={4}>路由</Typography.Title>
      <Card
        title="路由列表"
        extra={
          <Space>
            <Button
              icon={<ImportOutlined />}
              onClick={() => navigate('/routing/import')}
            >
              INI 导入
            </Button>
            <Button
              type="primary"
              icon={<PlusOutlined />}
              onClick={() => {
                setCreateOpen(true)
              }}
            >
              新建路由
            </Button>
          </Space>
        }
      >
        <Flex vertical gap="middle">
          {routings.isError ? (
            <ErrorAlert
              error={routings.error}
              title="路由列表加载失败"
              onRetry={() => {
                void routings.refetch()
              }}
            />
          ) : routings.isPending ? (
            <LoadingBlock />
          ) : (
            <Table<RoutingSummary>
              rowKey={(record) => record.id ?? record.name ?? ''}
              loading={routings.isFetching}
              columns={columns}
              dataSource={routings.data ?? []}
              scroll={{ x: 'max-content' }}
              pagination={{ pageSize: 10, showSizeChanger: false }}
              locale={{ emptyText: '尚无路由；可新建或从 INI 导入' }}
            />
          )}
        </Flex>
      </Card>
      <Modal
        title="新建路由"
        open={createOpen}
        centered
        destroyOnHidden
        width={isMobile ? '100%' : 720}
        onCancel={() => {
          form.resetFields()
          createRouting.reset()
          setCreateOpen(false)
        }}
        footer={
          <Space>
            <Button
              onClick={() => {
                form.resetFields()
                createRouting.reset()
                setCreateOpen(false)
              }}
            >
              取消
            </Button>
            <Button
              type="primary"
              loading={createRouting.isPending}
              onClick={() => {
                void handleCreate()
              }}
            >
              创建
            </Button>
          </Space>
        }
      >
        {createRouting.isError ? <ErrorAlert error={createRouting.error} title="创建路由失败" /> : null}
        <Form form={form} layout="vertical">
          <Form.Item
            name="name"
            label="路由名称"
            rules={[{ required: true, message: '请输入路由名称' }]}
          >
            <Input placeholder="例如 ACL4SSR DIY" />
          </Form.Item>
          <Tag color="blue">
            创建时写入最小原生 routing 模板（version、一个 select 组与 MATCH 规则）；完整内容在编辑器的原始
            YAML 中维护
          </Tag>
        </Form>
      </Modal>
    </Flex>
  )
}
