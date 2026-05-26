#!/usr/bin/env bash
# 06_task_callback.sh —— 任务回调（终态回调 + metadata 透传）。
# 对应文档章节：4-4) 配置回调，python http server 验证回调是否带 metadata。
#
# 实现：
#   1) 启动一个本地 python http server（把 POST 请求体落盘）
#   2) 创建带 callback_url + metadata 的任务并提交
#   3) 等到任务终态后，校验 mock 文件里出现 metadata 字段
set -uo pipefail
HERE="$(cd "$(dirname "$0")" && pwd)"
# shellcheck source=./_lib.sh
source "$HERE/_lib.sh"

nid=$(first_online_node_id || true)
if [[ -z "${nid:-}" ]]; then
  fail "无在线节点，跳过本场景"
  exit_with_summary
fi
node_str=$(json_get "$(api GET /api/v1/nodes/$nid)" node_id)

ns_id=$(default_namespace_id || true)
if [[ -z "${ns_id:-}" ]]; then
  fail "无法获取 default namespace（创建失败），跳过本场景"
  exit_with_summary
fi

step "启动 mock callback server"
PORT=$(free_port)
LOG="$TEST_TMP/cb.log"; : > "$LOG"
cat > "$TEST_TMP/cb_server.py" <<'PY'
import http.server, json, os
LOG = os.environ["LOG"]
class H(http.server.BaseHTTPRequestHandler):
    def log_message(self, *a, **kw): pass
    def do_POST(self):
        n = int(self.headers.get("Content-Length", 0))
        body = self.rfile.read(n).decode("utf-8") if n else ""
        with open(LOG, "a") as f:
            f.write(json.dumps({"path": self.path, "auth": self.headers.get("Authorization",""), "body": body}) + "\n")
        self.send_response(200); self.send_header("Content-Type","application/json"); self.end_headers()
        self.wfile.write(b'{"ok":true}')
http.server.HTTPServer(("127.0.0.1", int(os.environ["PORT"])), H).serve_forever()
PY
LOG="$LOG" PORT="$PORT" python3 "$TEST_TMP/cb_server.py" >/dev/null 2>&1 &
MOCK_PID=$!
trap 'kill $MOCK_PID 2>/dev/null || true' EXIT
sleep 1
ok "mock 监听 127.0.0.1:$PORT"

step "提交带 callback + metadata 的任务"
# metadata 在 server proto 中是 string 类型（前端 stringify 后回传），
# 因此这里通过 python 先把 dict json.dumps 一次，再作为字符串放进外层 JSON。
body=$(NS_ID="$ns_id" NODE_STR="$node_str" PORT="$PORT" RND="$RANDOM" python3 - <<'PY'
import json, os
meta = {"qa": "yes", "run_id": os.environ["RND"]}
print(json.dumps({
  "name": "qa-cb-" + os.environ["RND"],
  "cmd": "echo qa-cb-ok",
  "target_mode": "manual",
  "target_node_id": os.environ["NODE_STR"],
  "namespace_id": int(os.environ["NS_ID"]),
  "draft": False,
  "timeout_sec": 30,
  "callback_url": "http://127.0.0.1:" + os.environ["PORT"] + "/cb",
  "callback_auth": "",
  "metadata": json.dumps(meta)
}))
PY
)
resp=$(api POST "/api/v1/tasks" "$body")
assert_http_ok "提交带回调任务"
tid=$(json_get "$resp" id)

wait_until "任务到达 succeeded" 60 \
  '[[ "$(json_get "$(api GET /api/v1/tasks/'"$tid"')" state)" == "succeeded" ]]'

step "等待 mock 收到回调"
wait_until "mock 收到 ≥ 1 条 POST" 30 '[[ -s "'"$LOG"'" ]]'

# 校验回调 body 中带 metadata
hit=$(python3 -c '
import sys, json
ok = 0
for line in sys.stdin.read().splitlines():
    try:
        rec = json.loads(line); body = json.loads(rec.get("body","null"))
    except Exception:
        continue
    md = body.get("metadata") if isinstance(body, dict) else None
    if isinstance(md, str):
        try: md = json.loads(md)
        except: pass
    if isinstance(md, dict) and md.get("qa") == "yes":
        ok = 1; break
print(ok)
' < "$LOG")
[[ "$hit" == "1" ]] && record_ok "回调 body 透传 metadata.qa=yes" \
                    || record_fail "回调未透传 metadata（log: ${LOG}）"

step "审计回调列表"
cb_list=$(api GET "/api/v1/tasks/$tid/callbacks")
assert_http_ok "GET /api/v1/tasks/$tid/callbacks"
cb_total=$(json_get "$cb_list" total)
[[ "$cb_total" -ge 1 ]] && record_ok "callbacks total=$cb_total" \
                        || record_fail "callbacks total=$cb_total"

exit_with_summary
