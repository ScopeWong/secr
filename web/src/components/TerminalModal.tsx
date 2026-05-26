import React, { useEffect, useRef, useState } from 'react'
import { Button, Modal, Space, Switch, Tag, Tooltip, message } from 'antd'
import {
  ClearOutlined,
  DisconnectOutlined,
  LinkOutlined,
  ReloadOutlined
} from '@ant-design/icons'
import { useTranslation } from 'react-i18next'
import { FitAddon } from '@xterm/addon-fit'
import { WebLinksAddon } from '@xterm/addon-web-links'
import { Terminal } from '@xterm/xterm'
import '@xterm/xterm/css/xterm.css'

interface Props {
  open: boolean
  /** 节点数据库 id（走 Server 代理 /api/v1/nodes/:id/ws） */
  nodeId: number
  /** 用于显示的主机名/节点ID（提示符前缀） */
  hostLabel?: string
  onClose: () => void
}

/**
 * TerminalModal —— 基于 xterm.js 的命令终端，支持两种会话模式：
 *
 * 1) 行模式（默认，PTY 开关关闭）：
 *    - Agent 端 WS 协议为 "一次性命令执行"（每条 terminal 起一个子进程，输出 stdout/stderr/exit）。
 *    - 前端本地维护输入缓冲、提示符、命令历史；按下回车整行发送。
 *    - 适合临时跑一行命令。注意：cd / export / alias / 函数等 shell 状态在两条命令之间不保留。
 *
 * 2) PTY 模式（PTY 开关打开）：
 *    - Agent 端在节点上 fork 出常驻 bash -i（基于 creack/pty），WS 双向桥接 stdin/stdout。
 *    - 前端不做行编辑，按键直接通过 type=pty_input 透传；Agent 内核回显，cd / vim / top 全部正常。
 *    - resize 通过 type=resize 实时 ioctl 到 PTY。
 *    - 切换开关会断开当前会话，需要用户重新点「连接」。
 *
 * 会话生命周期：
 *   - 打开 Modal 时不自动连接；用户点「连接」按钮才建立 ws；PTY 模式下连接成功后立即发 type=pty。
 *   - 用户点「断开」按钮 → 发 stop + close(1000) 主动关闭。
 *   - 关闭 Modal / 页面刷新 / 路由跳转 → 主动关闭 ws，避免 Agent 端句柄泄漏。
 */
const TerminalModal: React.FC<Props> = ({ open, nodeId, hostLabel, onClose }) => {
  const { t } = useTranslation()
  const containerRef = useRef<HTMLDivElement>(null)
  const termRef = useRef<Terminal | null>(null)
  const fitRef = useRef<FitAddon | null>(null)
  const wsRef = useRef<WebSocket | null>(null)

  // 行编辑状态（仅行模式使用；用 ref 在 xterm 回调里直接读写）
  const inputBufRef = useRef<string>('')
  const runningRef = useRef<boolean>(false)
  const historyRef = useRef<string[]>([])
  const historyIdxRef = useRef<number>(-1)

  // 是否启用 PTY 模式（用 ref 让 xterm 输入回调和 ws 回调里能拿到最新值）
  const [ptyEnabled, setPtyEnabled] = useState(false)
  const ptyEnabledRef = useRef<boolean>(false)
  // 远端 PTY 是否已就绪（收到 pty_ready 后置 true）
  const ptyReadyRef = useRef<boolean>(false)

  const [connected, setConnected] = useState(false)
  const [connecting, setConnecting] = useState(false)

  // 当前页面是否运行在 https 下；PTY 模式只在 https 下允许（强制 wss）。
  const isHttpsPage =
    typeof window !== 'undefined' && window.location.protocol === 'https:'
  const ptyBlockedByHttp = ptyEnabled && !isHttpsPage

  const promptText = () => {
    const host = hostLabel || `node#${nodeId}`
    return `\x1b[32m${host}\x1b[0m:\x1b[36m~\x1b[0m$ `
  }

  const writePrompt = () => {
    termRef.current?.write('\r\n' + promptText())
  }

  /** 行模式：把字符串里的 \n 都正规化为 \r\n，避免阶梯错位 */
  const writeData = (s: string) => {
    termRef.current?.write(s.replace(/\r?\n/g, '\r\n'))
  }

  /** PTY 模式下直接写原始字节（不做 \n 转换，因为 PTY 会输出真实终端控制序列） */
  const writeRaw = (s: string) => {
    termRef.current?.write(s)
  }

  /**
   * 构造 WS URL。
   *
   * 安全策略：
   * - 行模式：跟随当前页面 protocol（http→ws，https→wss），与原有行为一致。
   * - PTY 模式：**强制使用 wss://**。PTY 是一个持久、可交互、可执行任意命令的通道，
   *   明文传输等于把宿主机暴露给中间人；因此 PTY 必须建立在 TLS 之上。
   *   如果当前页面是 http://，则视为环境不安全，调用方应直接拒绝建立连接，
   *   而不是把 ws:// 升级为 wss:// 给一个不存在的端口（那只会得到莫名其妙的握手失败）。
   *
   * 当 forcePty=true 但页面不是 https 时，本函数会返回 null，由上层提示用户。
   */
  const buildWSUrl = (forcePty: boolean): string | null => {
    const isHttps = window.location.protocol === 'https:'
    if (forcePty && !isHttps) {
      return null
    }
    const protocol = forcePty || isHttps ? 'wss:' : 'ws:'
    const host = window.location.host
    return `${protocol}//${host}/api/v1/nodes/${nodeId}/ws`
  }

  /**
   * 主动关闭 ws：先发 stop（让 Agent 立即取消正在跑的子进程 / 关闭 PTY），再 close 1000。
   * 不重置终端内容，便于用户查看历史输出。
   */
  const closeWS = (reason: string) => {
    const ws = wsRef.current
    if (!ws) return
    wsRef.current = null
    ptyReadyRef.current = false
    try {
      if (ws.readyState === WebSocket.OPEN) {
        try {
          ws.send(JSON.stringify({ type: 'stop' }))
        } catch {
          // ignore
        }
      }
    } finally {
      try {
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

  /** 行模式：发送一条整行命令 */
  const sendTerminal = (cmd: string) => {
    const ws = wsRef.current
    if (!ws || ws.readyState !== WebSocket.OPEN) {
      writeData(`\r\n\x1b[31m[secr] websocket not connected\x1b[0m\r\n`)
      writePrompt()
      return
    }
    runningRef.current = true
    ws.send(
      JSON.stringify({
        type: 'terminal',
        payload: {
          cmd,
          cols: termRef.current?.cols || 80,
          rows: termRef.current?.rows || 24
        }
      })
    )
  }

  /** PTY 模式：把一段输入（按键 / 粘贴 / 控制字符）原样透传给 PTY 主端 */
  const sendPTYInput = (data: string) => {
    const ws = wsRef.current
    if (!ws || ws.readyState !== WebSocket.OPEN || !ptyReadyRef.current) return
    ws.send(JSON.stringify({ type: 'pty_input', payload: { data } }))
  }

  /** PTY 模式：连接成功后发起 PTY 会话 */
  const startPTY = () => {
    const ws = wsRef.current
    if (!ws || ws.readyState !== WebSocket.OPEN) return
    ws.send(
      JSON.stringify({
        type: 'pty',
        payload: {
          cols: termRef.current?.cols || 80,
          rows: termRef.current?.rows || 24
        }
      })
    )
  }

  const connectWS = () => {
    if (
      wsRef.current &&
      (wsRef.current.readyState === WebSocket.OPEN ||
        wsRef.current.readyState === WebSocket.CONNECTING)
    ) {
      return
    }
    closeWS('reconnect')

    // 安全门禁：PTY 模式必须运行在 https 页面上（这样浏览器才会建立 wss）。
    // 在 http 页面上启用 PTY 是一个明确的安全降级，必须阻断。
    const url = buildWSUrl(ptyEnabledRef.current)
    if (url === null) {
      writeData(
        `\r\n\x1b[31m[secr]\x1b[0m ${t('node.ptyRequiresHttps')}\r\n`
      )
      void message.error(t('node.ptyRequiresHttps'))
      return
    }

    setConnecting(true)
    const scheme = url.startsWith('wss:') ? 'wss' : 'ws'
    writeData(`\x1b[36m[secr]\x1b[0m connecting websocket (${scheme}) ...\r\n`)

    const ws = new WebSocket(url)
    wsRef.current = ws

    ws.onopen = () => {
      setConnected(true)
      setConnecting(false)
      if (ptyEnabledRef.current) {
        writeData(`\x1b[32m[secr]\x1b[0m connected. Starting PTY session...\r\n`)
        startPTY()
      } else {
        writeData(
          `\x1b[32m[secr]\x1b[0m connected (line mode). Type a command and press Enter. ` +
            `Ctrl+C cancels current input, Ctrl+L clears the screen.`
        )
        writePrompt()
      }
    }

    ws.onmessage = (event) => {
      const handle = (raw: string) => {
        try {
          const msg = JSON.parse(raw)
          switch (msg.type) {
            case 'pty_ready': {
              ptyReadyRef.current = true
              writeData(
                `\x1b[32m[secr]\x1b[0m PTY ready (shell=${msg.data || 'sh'}). ` +
                  `cd / vim / top 等交互命令均可用。\r\n`
              )
              break
            }
            case 'stdout': {
              if (ptyEnabledRef.current) {
                // PTY 输出含真实终端控制序列，不能再做 \n→\r\n 替换
                writeRaw(String(msg.data ?? ''))
              } else {
                writeData(String(msg.data ?? '') + '\r\n')
              }
              break
            }
            case 'stderr': {
              writeData(String(msg.data ?? '') + '\r\n')
              break
            }
            case 'exit': {
              runningRef.current = false
              ptyReadyRef.current = false
              const code = typeof msg.exit_code === 'number' ? msg.exit_code : 0
              const tag =
                code === 0
                  ? `\x1b[32m[exit ${code}]\x1b[0m`
                  : `\x1b[31m[exit ${code}]\x1b[0m`
              if (ptyEnabledRef.current) {
                writeData(`\r\n${tag} pty session ended.\r\n`)
              } else {
                writeData(tag)
                writePrompt()
              }
              break
            }
            case 'error': {
              runningRef.current = false
              writeData(`\r\n\x1b[31m[ERROR]\x1b[0m ${msg.data}`)
              if (!ptyEnabledRef.current) writePrompt()
              break
            }
            case 'stopped': {
              writeData(`\r\n\x1b[33m[secr]\x1b[0m ${msg.data || 'stopped'}\r\n`)
              break
            }
            default:
              break
          }
        } catch {
          writeData(raw)
        }
      }
      if (typeof event.data === 'string') {
        handle(event.data)
      } else if (event.data instanceof Blob) {
        event.data.text().then(handle).catch(() => {
          writeData('[secr] failed to decode blob frame\r\n')
        })
      } else if (event.data instanceof ArrayBuffer) {
        handle(new TextDecoder().decode(event.data))
      } else {
        writeData(String(event.data))
      }
    }

    ws.onclose = () => {
      setConnected(false)
      setConnecting(false)
      runningRef.current = false
      ptyReadyRef.current = false
      writeData(`\r\n\x1b[33m[secr]\x1b[0m connection closed\r\n`)
    }

    ws.onerror = () => {
      void message.error(t('node.wsConnectFailed'))
      setConnected(false)
      setConnecting(false)
      runningRef.current = false
      ptyReadyRef.current = false
    }
  }

  const disconnectWS = () => {
    closeWS('user disconnect')
    setConnected(false)
    setConnecting(false)
  }

  const clearScreen = () => {
    termRef.current?.clear()
    if (ptyEnabledRef.current) {
      // PTY 模式下让远端 shell 重绘提示符（送 ^L）
      sendPTYInput('\x0c')
    } else {
      termRef.current?.write(promptText() + inputBufRef.current)
    }
  }

  /** 处理 xterm 的输入流（按键已经被编码为 ANSI/控制字符） */
  const handleInput = (data: string) => {
    const term = termRef.current
    if (!term) return

    // PTY 模式：所有输入直接透传；不做本地回显（PTY 内核会回显）
    if (ptyEnabledRef.current) {
      sendPTYInput(data)
      return
    }

    // === 以下是行模式 ===

    if (runningRef.current) {
      if (data === '\x03') {
        writeData('^C')
      }
      return
    }

    for (const ch of data) {
      const code = ch.charCodeAt(0)

      if (ch === '\r') {
        const cmd = inputBufRef.current
        writeData('\r\n')
        if (cmd.trim().length === 0) {
          writePrompt()
        } else {
          historyRef.current.push(cmd)
          historyIdxRef.current = historyRef.current.length
          inputBufRef.current = ''
          sendTerminal(cmd)
        }
        continue
      }

      if (ch === '\x03') {
        writeData('^C')
        inputBufRef.current = ''
        writePrompt()
        continue
      }

      if (ch === '\x0c') {
        term.clear()
        term.write(promptText() + inputBufRef.current)
        continue
      }

      if (code === 127 || ch === '\b') {
        if (inputBufRef.current.length > 0) {
          inputBufRef.current = inputBufRef.current.slice(0, -1)
          term.write('\b \b')
        }
        continue
      }

      if (ch === '\x1b') {
        break
      }

      if (code >= 32 && code !== 127) {
        inputBufRef.current += ch
        term.write(ch)
      }
    }

    if (data.startsWith('\x1b[')) {
      const seq = data.slice(2)
      if (seq.startsWith('A')) {
        if (historyRef.current.length === 0) return
        if (historyIdxRef.current > 0) historyIdxRef.current--
        const cmd = historyRef.current[historyIdxRef.current] ?? ''
        for (let i = 0; i < inputBufRef.current.length; i++) term.write('\b \b')
        inputBufRef.current = cmd
        term.write(cmd)
      } else if (seq.startsWith('B')) {
        if (historyIdxRef.current < historyRef.current.length - 1) {
          historyIdxRef.current++
          const cmd = historyRef.current[historyIdxRef.current] ?? ''
          for (let i = 0; i < inputBufRef.current.length; i++)
            term.write('\b \b')
          inputBufRef.current = cmd
          term.write(cmd)
        } else {
          historyIdxRef.current = historyRef.current.length
          for (let i = 0; i < inputBufRef.current.length; i++)
            term.write('\b \b')
          inputBufRef.current = ''
        }
      }
    }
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

  // 切换 PTY 开关时同步 ref；如果当前已连接，断开等用户重连。
  useEffect(() => {
    ptyEnabledRef.current = ptyEnabled
    // 安全提示：开 PTY 但页面不是 https，立刻告知用户。
    if (ptyEnabled && !isHttpsPage) {
      void message.warning(t('node.ptyRequiresHttps'))
    }
    if (
      wsRef.current &&
      wsRef.current.readyState === WebSocket.OPEN
    ) {
      closeWS('mode changed')
      writeData(
        `\r\n\x1b[33m[secr]\x1b[0m mode switched to ${
          ptyEnabled ? 'PTY' : 'line'
        }, please click 「${t('node.connect')}」 to reconnect.\r\n`
      )
    }
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [ptyEnabled])

  // 初始化 xterm（延迟到容器布局完成）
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
      if (!el || el.offsetWidth === 0 || el.offsetHeight === 0) {
        rafId = window.requestAnimationFrame(init)
        return
      }

      term = new Terminal({
        cursorBlink: true,
        fontSize: 14,
        fontFamily:
          'Menlo, Monaco, Consolas, "Liberation Mono", "Courier New", monospace',
        scrollback: 5000,
        // PTY 模式后端会发送真正的 \r\n；关掉 convertEol 以免双倍换行。
        // 行模式我们在 writeData 中已手工把 \n 替换为 \r\n，关掉也安全。
        convertEol: false,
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

      term.onData(handleInput)

      term.onResize(({ cols, rows }) => {
        const ws = wsRef.current
        if (ws && ws.readyState === WebSocket.OPEN) {
          ws.send(JSON.stringify({ type: 'resize', payload: { cols, rows } }))
        }
      })

      ro = new ResizeObserver(() => {
        try {
          fit?.fit()
        } catch {
          // ignore
        }
      })
      ro.observe(el)

      term.focus()
      writeData(
        '\x1b[90m# secr terminal ready. 选择会话模式后点击「连接」。\x1b[0m\r\n'
      )
    }

    init()

    return () => {
      disposed = true
      if (rafId) window.cancelAnimationFrame(rafId)
      ro?.disconnect()
      closeWS('modal closed')
      term?.dispose()
      termRef.current = null
      fitRef.current = null
      inputBufRef.current = ''
      runningRef.current = false
      historyRef.current = []
      historyIdxRef.current = -1
      ptyReadyRef.current = false
      setConnected(false)
      setConnecting(false)
    }
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [open, nodeId])

  return (
    <Modal
      title={
        <Space>
          <span>{t('node.terminalTitle')}</span>
          {connected ? (
            <Tag color="green">connected</Tag>
          ) : connecting ? (
            <Tag color="blue">{t('node.connectWS')}</Tag>
          ) : (
            <Tag>{t('node.wsDisconnected')}</Tag>
          )}
          <Tag color={ptyEnabled ? 'purple' : 'default'}>
            {ptyEnabled ? 'PTY' : 'line'}
          </Tag>
        </Space>
      }
      open={open}
      onCancel={() => {
        closeWS('modal cancel')
        onClose()
      }}
      width={1000}
      footer={null}
      destroyOnClose
    >
      <Space style={{ marginBottom: 12 }} wrap>
        <Tooltip
          title={ptyBlockedByHttp ? t('node.ptyRequiresHttps') : ''}
        >
          <Button
            type="primary"
            icon={<LinkOutlined />}
            onClick={connectWS}
            disabled={connected || connecting || ptyBlockedByHttp}
          >
            {t('node.connect')}
          </Button>
        </Tooltip>
        <Button
          icon={<DisconnectOutlined />}
          onClick={disconnectWS}
          disabled={!connected && !connecting}
          danger
        >
          {t('node.disconnect')}
        </Button>
        <Tooltip title={t('node.reconnect')}>
          <Button
            icon={<ReloadOutlined />}
            onClick={() => {
              disconnectWS()
              setTimeout(connectWS, 100)
            }}
          />
        </Tooltip>
        <Tooltip title={t('node.clearScreen')}>
          <Button icon={<ClearOutlined />} onClick={clearScreen} />
        </Tooltip>
        <Tooltip title={t('node.ptyHint')}>
          <Space size={4}>
            <span style={{ color: '#888' }}>{t('node.ptyMode')}</span>
            <Switch
              checked={ptyEnabled}
              onChange={setPtyEnabled}
              checkedChildren="PTY"
              unCheckedChildren="line"
            />
          </Space>
        </Tooltip>
      </Space>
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
    </Modal>
  )
}

export default TerminalModal
