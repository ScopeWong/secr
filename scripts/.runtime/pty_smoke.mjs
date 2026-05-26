// PTY 冒烟测试：通过 server 反代到 agent 的 PTY handler。
// 步骤：
//   1) 连接 ws -> 等待 onopen
//   2) 发 {type:"pty"} -> 等待 pty_ready
//   3) 发 cd /tmp\n -> pwd\n -> exit\n（每个都通过 pty_input 透传）
//   4) 收齐若干输出后断言 stdout 中含 "/tmp"
//
// 不引入第三方依赖，使用 node 内置的 ws 客户端通过 WHATWG WebSocket（node 22+）。
import { setTimeout as delay } from 'node:timers/promises'

const url = process.env.WS_URL || 'ws://127.0.0.1:8080/api/v1/nodes/8/ws'
const ws = new WebSocket(url)

let stdoutBuf = ''
let ptyReady = false
let exitSeen = false

ws.addEventListener('open', () => {
  console.log('[smoke] ws opened, sending pty start')
  ws.send(JSON.stringify({ type: 'pty', payload: { cols: 100, rows: 30 } }))
})

ws.addEventListener('message', (ev) => {
  const raw = typeof ev.data === 'string' ? ev.data : ''
  try {
    const msg = JSON.parse(raw)
    if (msg.type === 'pty_ready') {
      ptyReady = true
      console.log('[smoke] pty_ready, shell=', msg.data)
      ;(async () => {
        // 等 shell 把欢迎/提示符吐完
        await delay(400)
        const send = (data) =>
          ws.send(JSON.stringify({ type: 'pty_input', payload: { data } }))
        send('cd /tmp\n')
        await delay(300)
        send('pwd\n')
        await delay(400)
        send('exit\n')
      })()
    } else if (msg.type === 'stdout') {
      stdoutBuf += String(msg.data ?? '')
      process.stdout.write(String(msg.data ?? ''))
    } else if (msg.type === 'exit') {
      exitSeen = true
      console.log(`\n[smoke] pty exit code=${msg.exit_code}`)
      ws.close(1000, 'done')
    } else if (msg.type === 'error') {
      console.error('[smoke] error frame:', msg.data)
    } else {
      console.log('[smoke] frame:', msg.type, msg.data ?? '')
    }
  } catch (e) {
    console.log('[smoke] non-json:', raw)
  }
})

ws.addEventListener('close', (ev) => {
  console.log(`\n[smoke] ws closed code=${ev.code}`)
  const ok =
    ptyReady &&
    exitSeen &&
    /\/tmp\b/.test(stdoutBuf)
  if (!ok) {
    console.error('\n[smoke] FAIL', { ptyReady, exitSeen, hasTmp: /\/tmp\b/.test(stdoutBuf) })
    process.exit(1)
  }
  console.log('\n[smoke] OK: pty session works, cd /tmp persisted across pwd')
})

ws.addEventListener('error', (ev) => {
  console.error('[smoke] ws error', ev.message || ev)
})

// 整体超时兜底
setTimeout(() => {
  console.error('[smoke] timeout')
  try { ws.close() } catch {}
  process.exit(2)
}, 8000).unref()
