#!/usr/bin/env bash
# 02_node_ws_logtail_terminal.sh —— 节点 WebSocket 开关 + 日志查看 + 行模式终端。
# 对应文档章节：1.2 节点详情 WS、日志查看、命令行。
#
# 流程：
#   1) ws_toggle 打开 ws + allow_exec
#   2) 通过 server 反向代理 wss/ws 拨入 /api/v1/nodes/{id}/ws
#   3) 测试日志查看：发送 {type:"tail", payload:{path,...}}，期待至少 1 帧 tail_data
#   4) 测试行模式终端：发送 {type:"terminal", payload:{cmd:"echo hi"}}，期待 stdout="hi" + exit
set -uo pipefail
HERE="$(cd "$(dirname "$0")" && pwd)"
# shellcheck source=./_lib.sh
source "$HERE/_lib.sh"

require_cmd python3

nid=$(first_online_node_id || true)
if [[ -z "${nid:-}" ]]; then
  fail "无在线节点，跳过本场景"
  exit_with_summary
fi

step "打开 WebSocket + 允许命令执行"
api POST "/api/v1/nodes/$nid/ws_toggle" '{"ws_enabled":true,"ws_allow_exec":true}' >/dev/null
assert_http_ok "ws_toggle on/on"

# 等 agent 心跳带回 ws_addr
wait_until "节点 ws_addr 已注册" 20 \
  '[[ -n "$(json_get "$(api GET /api/v1/nodes/'"$nid"')" ws_addr)" ]]'

resp=$(api GET "/api/v1/nodes/$nid")
ws_addr=$(json_get "$resp" ws_addr)
log "ws_addr=$ws_addr"

# 准备一个临时日志文件给 agent tail（agent 与脚本同主机时，本地文件即可读）
LOG_PATH="$TEST_TMP/agent-mock.log"
: > "$LOG_PATH"
for i in 1 2 3 4 5; do
  echo "qa-tail line $i $(date +%T)" >> "$LOG_PATH"
done

step "测试 1：日志查看（tail 指令）"
WS_URL="${SERVER_HTTP/http/ws}/api/v1/nodes/$nid/ws"
log "WS_URL=$WS_URL"
python3 - "$WS_URL" "$LOG_PATH" "$AUTH_TOKEN" >"$TEST_TMP/tail.out" 2>"$TEST_TMP/tail.err" <<'PY' || true
import json, sys, base64, hashlib, os, socket, ssl
from urllib.parse import urlparse
url, path, token = sys.argv[1], sys.argv[2], sys.argv[3]
u = urlparse(url)
host = u.hostname; port = u.port or (443 if u.scheme == "wss" else 80)
sock = socket.create_connection((host, port), timeout=5)
if u.scheme == "wss":
    ctx = ssl.create_default_context(); ctx.check_hostname=False; ctx.verify_mode=ssl.CERT_NONE
    sock = ctx.wrap_socket(sock, server_hostname=host)
key = base64.b64encode(os.urandom(16)).decode()
req  = f"GET {u.path} HTTP/1.1\r\nHost: {u.netloc}\r\nUpgrade: websocket\r\nConnection: Upgrade\r\n"
req += f"Sec-WebSocket-Key: {key}\r\nSec-WebSocket-Version: 13\r\nAuthorization: Bearer {token}\r\n\r\n"
sock.sendall(req.encode())
# 简单读握手响应直到 \r\n\r\n
buf = b""
while b"\r\n\r\n" not in buf:
    buf += sock.recv(4096)
print("[ws] handshake:", buf.split(b"\r\n",1)[0].decode())

def send_text(payload: bytes):
    # 客户端 mask=1
    import os, struct
    header = bytearray([0x81])  # FIN + text
    n = len(payload)
    mask_key = os.urandom(4)
    if n < 126:
        header.append(0x80 | n)
    elif n < 65536:
        header.append(0x80 | 126); header += struct.pack("!H", n)
    else:
        header.append(0x80 | 127); header += struct.pack("!Q", n)
    header += mask_key
    masked = bytes(b ^ mask_key[i % 4] for i, b in enumerate(payload))
    sock.sendall(bytes(header) + masked)

def recv_frame():
    h = sock.recv(2)
    if len(h) < 2: return None
    op = h[0] & 0x0f
    n = h[1] & 0x7f
    if n == 126:
        n = int.from_bytes(sock.recv(2), "big")
    elif n == 127:
        n = int.from_bytes(sock.recv(8), "big")
    data = b""
    while len(data) < n:
        data += sock.recv(n - len(data))
    return op, data

send_text(json.dumps({"type":"tail","payload":{"path": path, "last_lines": 5}}).encode())
import time
end = time.time() + 6
got = 0
while time.time() < end:
    sock.settimeout(2)
    try:
        fr = recv_frame()
    except Exception:
        break
    if fr is None: break
    op, data = fr
    if op == 0x1:
        try:
            msg = json.loads(data.decode())
        except Exception:
            continue
        if msg.get("type") == "tail_data":
            got += 1
            print("[ws] tail_data:", msg.get("data","")[:80])
            if got >= 1:
                break
        elif msg.get("type") == "error":
            print("[ws] ERROR:", msg.get("data"))
            break
print("RESULT:", "ok" if got >= 1 else "fail")
PY
if grep -q '^RESULT: ok$' "$TEST_TMP/tail.out"; then
  record_ok "WS tail_data 收到至少 1 帧"
else
  warn "tail.out:"
  sed 's/^/  /' "$TEST_TMP/tail.out"
  warn "tail.err:"
  sed 's/^/  /' "$TEST_TMP/tail.err"
  record_fail "WS tail 未拿到 tail_data"
fi

step "测试 2：行模式终端（echo hi）"
python3 - "$WS_URL" "$AUTH_TOKEN" >"$TEST_TMP/term.out" 2>"$TEST_TMP/term.err" <<'PY' || true
import json, sys, base64, os, socket, ssl, time, struct
from urllib.parse import urlparse
url, token = sys.argv[1], sys.argv[2]
u = urlparse(url)
host = u.hostname; port = u.port or (443 if u.scheme == "wss" else 80)
sock = socket.create_connection((host, port), timeout=5)
if u.scheme == "wss":
    ctx = ssl.create_default_context(); ctx.check_hostname=False; ctx.verify_mode=ssl.CERT_NONE
    sock = ctx.wrap_socket(sock, server_hostname=host)
key = base64.b64encode(os.urandom(16)).decode()
req  = f"GET {u.path} HTTP/1.1\r\nHost: {u.netloc}\r\nUpgrade: websocket\r\nConnection: Upgrade\r\n"
req += f"Sec-WebSocket-Key: {key}\r\nSec-WebSocket-Version: 13\r\nAuthorization: Bearer {token}\r\n\r\n"
sock.sendall(req.encode())
buf = b""
while b"\r\n\r\n" not in buf:
    buf += sock.recv(4096)

def send_text(payload: bytes):
    header = bytearray([0x81])
    n = len(payload); mask_key = os.urandom(4)
    if n < 126:
        header.append(0x80 | n)
    elif n < 65536:
        header.append(0x80 | 126); header += struct.pack("!H", n)
    else:
        header.append(0x80 | 127); header += struct.pack("!Q", n)
    header += mask_key
    masked = bytes(b ^ mask_key[i % 4] for i, b in enumerate(payload))
    sock.sendall(bytes(header) + masked)

def recv_frame():
    h = sock.recv(2)
    if len(h) < 2: return None
    op = h[0] & 0x0f
    n = h[1] & 0x7f
    if n == 126: n = int.from_bytes(sock.recv(2), "big")
    elif n == 127: n = int.from_bytes(sock.recv(8), "big")
    data = b""
    while len(data) < n:
        data += sock.recv(n - len(data))
    return op, data

send_text(json.dumps({"type":"terminal","payload":{"cmd":"echo qa-hi","cols":80,"rows":24}}).encode())
end = time.time() + 6
got_stdout = False; got_exit = False
while time.time() < end and not (got_stdout and got_exit):
    sock.settimeout(2)
    try:
        fr = recv_frame()
    except Exception:
        break
    if fr is None: break
    op, data = fr
    if op == 0x1:
        try: msg = json.loads(data.decode())
        except: continue
        if msg.get("type") == "stdout":
            print("[ws] stdout:", msg.get("data"))
            if "qa-hi" in str(msg.get("data","")): got_stdout = True
        elif msg.get("type") == "exit":
            print("[ws] exit:", msg.get("exit_code"))
            got_exit = True
print("RESULT:", "ok" if (got_stdout and got_exit) else "fail")
PY
if grep -q '^RESULT: ok$' "$TEST_TMP/term.out"; then
  record_ok "终端 echo qa-hi 收到 stdout + exit"
else
  warn "term.out:"; sed 's/^/  /' "$TEST_TMP/term.out"
  warn "term.err:"; sed 's/^/  /' "$TEST_TMP/term.err"
  record_fail "终端命令执行未达预期"
fi

step "回收：关闭 WS 开关"
api POST "/api/v1/nodes/$nid/ws_toggle" '{"ws_enabled":false,"ws_allow_exec":false}' >/dev/null
assert_http_ok "ws_toggle off/off"

exit_with_summary
