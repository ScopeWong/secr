/**
 * ConfirmAction —— M8.2 通用"危险/二次确认"封装。
 *
 * 目的：把分散在各业务页面的 `Modal.confirm({...})` 调用收敛到一个工具上，
 * 统一 UI 文案（OK / Cancel）、危险态 (`danger`) 行为，以及"确认前需要输入特定文本"
 * 的强校验交互（参考 GitHub 的"Type the repository name to confirm"）。
 *
 * 设计取舍：
 *   - 选择"命令式工具函数"而非"声明式组件"：避免每个调用点都要 useState
 *     维护 open 状态；与现有 `Modal.confirm` 用法（按钮 onClick 内调用）对齐。
 *   - i18n key 通过参数传入，本组件不直接 `t(...)`，保持纯函数无副作用。
 *
 * 典型用法：
 *   confirmDanger({
 *     title: t('task.confirmDeleteDraft'),
 *     content: row.name,
 *     onOk: async () => { await taskApi.removeDraft(row.id) }
 *   })
 */
import { Modal, Input, Typography, message } from 'antd'
import React, { useState } from 'react'

const { Paragraph, Text } = Typography

/** 二次确认参数（普通确认场景） */
export interface ConfirmActionOptions {
  /** 弹窗标题（已 i18n 后的纯文本） */
  title: React.ReactNode
  /** 弹窗内主体描述（可选，可传 React 节点） */
  content?: React.ReactNode
  /** 确认按钮文案；默认 "确认" */
  okText?: string
  /** 取消按钮文案；默认 "取消" */
  cancelText?: string
  /** 是否走危险样式（红色按钮），用于删除/清理类操作 */
  danger?: boolean
  /** 点击 OK 后执行；抛错会被 Modal.confirm 捕获并保留弹窗，无需自行 catch */
  onOk: () => Promise<unknown> | void
  /** 关闭后的回调（可选） */
  onCancel?: () => void
}

/**
 * confirmAction —— 普通二次确认。
 *
 * 与直接调用 `Modal.confirm` 相比：
 *   - 默认在 danger=true 时设置 okType='danger' + okText 红色样式；
 *   - 默认使用项目通用的 OK / Cancel 文案，调用方只需关心业务文案。
 */
export function confirmAction(opts: ConfirmActionOptions): void {
  const {
    title,
    content,
    okText = '确认',
    cancelText = '取消',
    danger = false,
    onOk,
    onCancel
  } = opts
  Modal.confirm({
    title,
    content,
    okText,
    cancelText,
    okType: danger ? 'danger' : 'primary',
    onOk: async () => {
      await onOk()
    },
    onCancel: () => {
      onCancel?.()
    }
  })
}

/**
 * StrongConfirmProps —— 强校验确认（需输入校验文本后才允许 OK）。
 *
 * 适用场景：
 *   - 批量清理 / 不可逆删除（用户必须输入具体名称或关键字"DELETE"）
 *   - 跨命名空间的破坏性操作
 *
 * 用法（声明式组件）：
 *   const [open, setOpen] = useState(false)
 *   <StrongConfirmModal
 *     open={open}
 *     title="确认清理"
 *     phrase="DELETE"
 *     onOk={async () => { ... }}
 *     onCancel={() => setOpen(false)}
 *   />
 */
export interface StrongConfirmProps {
  open: boolean
  title: React.ReactNode
  content?: React.ReactNode
  /** 用户必须精确输入的校验文本（区分大小写） */
  phrase: string
  okText?: string
  cancelText?: string
  /** 输入框前的提示文案，例如 "请输入 ${phrase} 以确认" */
  promptText?: React.ReactNode
  onOk: () => Promise<unknown> | void
  onCancel: () => void
}

export const StrongConfirmModal: React.FC<StrongConfirmProps> = ({
  open,
  title,
  content,
  phrase,
  okText = '确认',
  cancelText = '取消',
  promptText,
  onOk,
  onCancel
}) => {
  const [input, setInput] = useState('')
  const [loading, setLoading] = useState(false)
  const matched = input === phrase

  const handleOk = async () => {
    if (!matched) {
      void message.warning(`请输入 "${phrase}" 以确认`)
      return
    }
    setLoading(true)
    try {
      await onOk()
      setInput('')
    } finally {
      setLoading(false)
    }
  }

  return (
    <Modal
      open={open}
      title={title}
      okText={okText}
      cancelText={cancelText}
      okType="danger"
      okButtonProps={{ disabled: !matched, loading }}
      onOk={() => void handleOk()}
      onCancel={() => {
        setInput('')
        onCancel()
      }}
      destroyOnClose
      maskClosable={false}
    >
      {content && <Paragraph>{content}</Paragraph>}
      <Paragraph>
        {promptText ?? (
          <>
            该操作不可恢复，请输入 <Text code>{phrase}</Text> 以确认：
          </>
        )}
      </Paragraph>
      <Input
        value={input}
        onChange={(e) => setInput(e.target.value)}
        placeholder={phrase}
        autoFocus
      />
    </Modal>
  )
}

export default confirmAction
