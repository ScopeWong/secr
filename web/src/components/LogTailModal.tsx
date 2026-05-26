import React, { useEffect, useRef, useState } from 'react'
import {
  Button,
  Input,
  InputNumber,
  Modal,
  Select,
  Space,
  Tag,
  Tooltip,
  message
} from 'antd'
import { ClearOutlined, ReloadOutlined } from '@ant-design/icons'
import { useTranslation } from 'react-i18next'
import { FitAddon } from '@xterm/addon-fit'
import { WebLinksAddon } from '@xterm/addon-web-links'
import { Terminal } from '@xterm/xterm'
import '@xterm/xterm/css/xterm.css'

interface Props {
  open: boolean
  /** 节点数据库 id（走 Server 代理 /api/v1/nodes/:id/ws） */
  nodeId: number
  onClose: () => void
}

/** Tail 起始位置模式 */
type TailMode = 'default' | 'from_line' | 'last_lines'

/**
 * LogTailModal —— 基于 xterm.js 的实时日志查看器。
 *
 * 通过 Server 代理建立 WebSocket，向 Agent 发送 tail 指令，并把
 * tail_data / error 写入 xterm 终端。终端为只读模式（disableStdin）。
 *
 * 支持三种起始位置模式：
 *   - default     : Agent 默认（约末尾 4KB）
 *   - from_line   : 从文件第 N 行开始打印（tail -n +N）
 *   - last_lines  : 打印末尾 N 行（tail -n N）
 */
const LogTailModal: React.FC<Props> = ({ open, nodeId, onClose }) => {
  const { t } = useTranslation()
  const containerRef = useRef<HTMLDivElement>(null)
  const termRef = useRef<Terminal | null>(null)
  const fitRef = useRef<FitAddon | null>(null)
  const wsRef = useRef<WebSocket | null>(null)
  const [filePath, setFilePath] = useState('/var/log/secr/agent.log')
  // 默认改为 last_lines=200：日志查看器进来就先看末尾 200 行，避免一次拉满整个文件
  const [tailMode, setTailMode] = useState<TailMode>('last_lines')
  const [tailLines, setTailLines] = useState<number>(200)
  const [tailing, setTailing] = useState(false)
  const [connected, setConnected] = useState(false)
  // 关键字过滤：仅命中关键字的行会被写入终端；为空则全部写入
  // 用 ref 同步给 onmessage 回调，避免闭包捕获到旧值导致输入后还要重连才生效
  const [filterKeyword, setFilterKeyword] = useState<string>('')
  const filterKeywordRef = useRef<string>('')
  useEffect(() => {
    filterKeywordRef.current = filterKeyword
  }, [filterKeyword])

  /** 颜色规则：ERROR/FATAL/PANIC → 红色；WARN/WARNING → 黄色；其他原样 */
  const colorize = (line: string): string => {
    // 用 \b 词边界避免误伤 "errors" 之外的常见英文单词；同时大小写不敏感
    if (/\b(error|fatal|panic|err)\b/i.test(line)) {
      return `\x1b[31m${line}\x1b[0m`
    }
    if (/\b(warn|warning)\b/i.test(line)) {
      return `\x1b[33m${line}\x1b[0m`
    }
    return line
  }

  /**
   * 写入一行（确保 \r\n 换行，xterm 需要 CR）。
   * @param line 日志原始内容（不含换行）
   * @param applyFilter 是否走关键字过滤+着色（仅 tail_data 走 true，状态/错误信息走 false）
   */
  const writeLine = (line: string, applyFilter = false) => {
    if (applyFilter) {
      const kw = filterKeywordRef.current.trim()
      // 关键字大小写不敏感的纯文本匹配（这里不做正则，避免用户误输非法正则导致整页失败）
      if (kw && !line.toLowerCase().includes(kw.toLowerCase())) {
        return
      }
      termRef.current?.write(colorize(line.replace(/\r?\n/g, '\r\n')) + '\r\n')
      return
    }
    termRef.current?.write(line.replace(/\r?\n/g, '\r\n') + '\r\n')
  }

  const buildWSUrl = () => {
    const protocol = window.location.protocol === 'https:' ? 'wss:' : 'ws:'
    const host = window.location.host
    return `${protocol}//${host}/api/v1/nodes/${nodeId}/ws`
  }

  const startTail = () => {
    const path = filePath.trim()
    if (!path) {
      void message.warning(t('node.filePathRequired'))
      return
    }

    // 关闭已有连接（若有），保证只有一个活跃 ws
    closeWS('restart')

    termRef.current?.write('\x1b[2J\x1b[H') // 清屏 + 光标回 home
    writeLine(`\x1b[36m[secr]\x1b[0m connecting websocket ...`)

    const ws = new WebSocket(buildWSUrl())
    wsRef.current = ws

    ws.onopen = () => {
      setConnected(true)
      setTailing(true)
      // 构造 tail payload：根据 tailMode 决定附带 from_line / last_lines
      const payload: {
        path: string
        from_line?: number
        last_lines?: number
      } = { path }
      if (tailMode === 'from_line' && tailLines > 0) {
        payload.from_line = tailLines
        writeLine(
          `\x1b[32m[secr]\x1b[0m connected, tailing: ${path} (from line ${tailLines})`
        )
      } else if (tailMode === 'last_lines' && tailLines > 0) {
        payload.last_lines = tailLines
        writeLine(
          `\x1b[32m[secr]\x1b[0m connected, tailing: ${path} (last ${tailLines} lines)`
        )
      } else {
        writeLine(`\x1b[32m[secr]\x1b[0m connected, tailing: ${path}`)
      }
      ws.send(JSON.stringify({ type: 'tail', payload }))
    }

    ws.onmessage = (event) => {
      const handle = (raw: string) => {
        try {
          const msg = JSON.parse(raw)
          switch (msg.type) {
            case 'tail_data':
              // 走过滤 + ERROR/WARN 高亮
              writeLine(String(msg.data ?? ''), true)
              break
            case 'error':
              writeLine(`\x1b[31m[ERROR]\x1b[0m ${msg.data}`)
              setTailing(false)
              break
            default:
              // 忽略其他类型
              break
          }
        } catch {
          // 非 JSON，直接写入
          writeLine(raw)
        }
      }
      // event.data 可能是 string / Blob / ArrayBuffer
      if (typeof event.data === 'string') {
        handle(event.data)
      } else if (event.data instanceof Blob) {
        event.data.text().then(handle).catch(() => {
          writeLine('[secr] failed to decode blob frame')
        })
      } else if (event.data instanceof ArrayBuffer) {
        handle(new TextDecoder().decode(event.data))
      } else {
        writeLine(String(event.data))
      }
    }

    ws.onclose = () => {
      setConnected(false)
      setTailing(false)
      writeLine(`\x1b[33m[secr]\x1b[0m connection closed`)
    }

    ws.onerror = () => {
      void message.error(t('node.wsConnectFailed'))
      setConnected(false)
      setTailing(false)
    }
  }

  /**
   * 主动关闭 ws：先尝试发 stop（让 Agent 主动取消 tail goroutine、释放文件句柄），
   * 再 close ws（code=1000 正常关闭）。
   */
  const closeWS = (reason: string) => {
    const ws = wsRef.current
    if (!ws) return
    wsRef.current = null
    try {
      // OPEN=1：还在握手中或已断开都不发 stop
      if (ws.readyState === WebSocket.OPEN) {
        try {
          ws.send(JSON.stringify({ type: 'stop' }))
        } catch {
          // ignore
        }
      }
    } finally {
      try {
        // 仅 OPEN/CONNECTING 可调用 close，已 CLOSING/CLOSED 直接忽略
        if (
          ws.readyState === WebSocket.OPEN ||
          ws.readyState === WebSocket.CONNECTING
        ) {
          ws.close(1000, reason)
        }
      } catch {
        // ignore
      }
    }
  }

  const stopTail = () => {
    closeWS('user stop')
    setTailing(false)
  }

  const clearScreen = () => {
    termRef.current?.clear()
  }

  // 页面刷新 / 关闭 / 路由跳转时主动关闭 ws，避免 Agent 端句柄/goroutine 泄漏
  useEffect(() => {
    const handler = () => {
      closeWS('page unload')
    }
    window.addEventListener('beforeunload', handler)
    window.addEventListener('pagehide', handler)
    return () => {
      window.removeEventListener('beforeunload', handler)
      window.removeEventListener('pagehide', handler)
    }
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [])

  // 初始化 xterm
  useEffect(() => {
    if (!open) return
    let disposed = false
    let term: Terminal | null = null
    let fit: FitAddon | null = null
    let ro: ResizeObserver | null = null
    let rafId = 0

    const init = () => {
      if (disposed) return
      const el = containerRef.current
      // 等容器布局完成（Modal 动画后 offsetWidth/Height 才有值）
      if (!el || el.offsetWidth === 0 || el.offsetHeight === 0) {
        rafId = window.requestAnimationFrame(init)
        return
      }

      term = new Terminal({
        cursorBlink: false,
        fontSize: 13,
        fontFamily:
          'Menlo, Monaco, Consolas, "Liberation Mono", "Courier New", monospace',
        scrollback: 5000,
        disableStdin: true,
        convertEol: true,
        theme: {
          background: '#1e1e1e',
          foreground: '#d4d4d4',
          cursor: '#d4d4d4'
        }
      })
      fit = new FitAddon()
      term.loadAddon(fit)
      term.loadAddon(new WebLinksAddon())
      term.open(el)
      try {
        fit.fit()
      } catch {
        // ignore
      }
      termRef.current = term
      fitRef.current = fit

      ro = new ResizeObserver(() => {
        try {
          fit?.fit()
        } catch {
          // ignore
        }
      })
      ro.observe(el)

      term.focus()
      // 友好提示
      term.write(
        '\x1b[90m# secr log viewer ready. 输入文件路径后点击「开始」。\x1b[0m\r\n'
      )
    }

    init()

    return () => {
      disposed = true
      if (rafId) window.cancelAnimationFrame(rafId)
      ro?.disconnect()
      // 主动关闭 ws（发送 stop + close 1000）
      closeWS('modal closed')
      term?.dispose()
      termRef.current = null
      fitRef.current = null
      setConnected(false)
      setTailing(false)
    }
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [open])

  return (
    <Modal
      title={
        <Space>
          <span>{t('node.logTailTitle')}</span>
          {connected ? (
            <Tag color="green">{tailing ? 'tailing' : 'connected'}</Tag>
          ) : (
            <Tag>{t('node.wsDisconnected')}</Tag>
          )}
        </Space>
      }
      open={open}
      onCancel={() => {
        stopTail()
        onClose()
      }}
      width={1000}
      footer={null}
      destroyOnClose
    >
      <Space style={{ marginBottom: 12, width: '100%' }} direction="vertical">
        <Space.Compact style={{ width: '100%' }}>
          <Input
            value={filePath}
            onChange={(e) => setFilePath(e.target.value)}
            placeholder={t('node.filePathPlaceholder')}
            onPressEnter={startTail}
            disabled={tailing}
          />
          <Tooltip
            title={
              tailMode === 'from_line'
                ? t('node.tailFromLineHint')
                : tailMode === 'last_lines'
                ? t('node.tailLastLinesHint')
                : ''
            }
          >
            <Select<TailMode>
              value={tailMode}
              onChange={setTailMode}
              disabled={tailing}
              style={{ width: 150 }}
              options={[
                { value: 'default', label: t('node.tailModeDefault') },
                { value: 'from_line', label: t('node.tailModeFromLine') },
                { value: 'last_lines', label: t('node.tailModeLastLines') }
              ]}
            />
          </Tooltip>
          {tailMode !== 'default' && (
            <InputNumber
              min={1}
              value={tailLines}
              onChange={(v) => setTailLines(Number(v) || 1)}
              placeholder={t('node.tailLinesPlaceholder')}
              disabled={tailing}
              style={{ width: 120 }}
            />
          )}
          <Button type="primary" onClick={startTail} disabled={tailing}>
            {t('node.startTail')}
          </Button>
          <Button onClick={stopTail} disabled={!tailing}>
            {t('node.stopTail')}
          </Button>
          <Tooltip title={t('node.reconnect')}>
            <Button
              icon={<ReloadOutlined />}
              onClick={() => {
                stopTail()
                setTimeout(startTail, 100)
              }}
              disabled={!filePath.trim()}
            />
          </Tooltip>
          <Tooltip title={t('node.clearScreen')}>
            <Button icon={<ClearOutlined />} onClick={clearScreen} />
          </Tooltip>
        </Space.Compact>
        <Space.Compact style={{ width: '100%' }}>
          <Input
            value={filterKeyword}
            onChange={(e) => setFilterKeyword(e.target.value)}
            placeholder={t('node.logFilterPlaceholder')}
            allowClear
            // 过滤是纯前端逻辑，连接中也可以实时调整，无需 disabled
          />
          {filterKeyword && (
            <Tooltip title={t('node.logFilterHint')}>
              <Tag color="blue" style={{ alignSelf: 'center', marginLeft: 8 }}>
                {t('node.logFilterActive')}
              </Tag>
            </Tooltip>
          )}
        </Space.Compact>
        <div
          ref={containerRef}
          style={{
            height: 520,
            minHeight: 520,
            width: '100%',
            backgroundColor: '#1e1e1e',
            padding: 6,
            borderRadius: 4,
            overflow: 'hidden'
          }}
        />
      </Space>
    </Modal>
  )
}

export default LogTailModal
