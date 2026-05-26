#!/usr/bin/env bash
# 08_alert_smtp.sh —— 告警中心：SMTP 渠道（163）创建 + 测试 + 异常任务/节点告警事件。
# 对应文档章节：7 告警中心。
#
# 流程：
#   1) 解析 scripts/test_env/163_smtp.txt 拿 SMTP 凭据（文件不入仓，本机自行维护）
#   2) POST /api/v1/alerts/channels 创建 smtp 渠道
#   3) POST /api/v1/alerts/channels/{id}/test 触发一次测试发送
#   4) 制造异常任务（cmd=exit 1）观察 /api/v1/alerts/events 出现 task.failed 类事件
#   5) 制造节点离线（disable）观察 node.* 类事件
#
# 注意：网络不可达 / 凭据错误时，channel.test 可能 5xx；脚本会把它降级为 WARN，不阻塞后续断言。
set -uo pipefail
HERE="$(cd "$(dirname "$0")" && pwd)"
# shellcheck source=./_lib.sh
source "$HERE/_lib.sh"

CRED="$SECR_ROOT/scripts/test_env/163_smtp.txt"
if [[ ! -f "$CRED" ]]; then
  warn "缺少 $CRED（本机自行维护，不入仓），跳过本场景"
  exit_with_summary
fi
parse() { awk -v k="$1" 'index($0,k": ")==1{sub("^"k": +",""); print; exit}' "$CRED"; }
SMTP_HOST=$(parse "SMTP服务器")
USER=$(parse "mail_user")
PASS=$(parse "mail_pass")
[[ -z "$SMTP_HOST" || -z "$USER" || -z "$PASS" ]] && { fail "scripts/test_env/163_smtp.txt 解析失败（期望字段：SMTP服务器 / mail_user / mail_pass）"; exit_with_summary; }

step "TC-ALERT-001 创建 smtp 渠道"
body=$(SMTP_HOST="$SMTP_HOST" SMTP_USER="$USER" SMTP_PASS="$PASS" RND="$RANDOM" python3 - <<'PY'
import json, os
cfg = {
  "host": os.environ["SMTP_HOST"],
  "port": 465,
  "username": os.environ["SMTP_USER"],
  "password": os.environ["SMTP_PASS"],
  "from": os.environ["SMTP_USER"],
  "to": [os.environ["SMTP_USER"]],
  "use_ssl": True
}
# server 期望 config 为 JSON 字符串（proto 字段为 string，前端 stringify 后回传）
print(json.dumps({
  "name": "qa-smtp-" + os.environ["RND"],
  "type": "smtp",
  "enabled": True,
  "config": json.dumps(cfg)
}))
PY
)
resp=$(api POST "/api/v1/alerts/channels" "$body")
assert_http_ok "POST channels"
ch_id=$(json_get "$resp" id)
assert_neq_empty "channel.id" "$ch_id"

step "TC-ALERT-002 测试发送（test channel）"
resp=$(api POST "/api/v1/alerts/channels/$ch_id/test")
if [[ "$(last_http_code)" =~ ^2[0-9][0-9]$ ]]; then
  record_ok "test channel 200（外发可能成功也可能 SMTP 失败，但 server 应 200）"
else
  warn "test channel HTTP=$(last_http_code)（可能网络受限/凭据失效，降级 WARN）"
fi

step "TC-ALERT-003 制造异常任务，验证 events 出现 task.failed"
nid=$(first_online_node_id || true)
ns_id=$(default_namespace_id || true)
if [[ -n "$nid" && -n "$ns_id" ]]; then
  node_str=$(json_get "$(api GET /api/v1/nodes/$nid)" node_id)
  body=$(NS_ID="$ns_id" NODE_STR="$node_str" RND="$RANDOM" python3 - <<'PY'
import json, os
print(json.dumps({
  "name": "qa-fail-" + os.environ["RND"],
  "cmd": "sh -c 'exit 7'",
  "target_mode": "manual",
  "target_node_id": os.environ["NODE_STR"],
  "namespace_id": int(os.environ["NS_ID"]),
  "draft": False,
  "timeout_sec": 30
}))
PY
  )
  resp=$(api POST "/api/v1/tasks" "$body")
  ftid=$(json_get "$resp" id)

  wait_until "任务到达 failed" 60 \
    '[[ "$(json_get "$(api GET /api/v1/tasks/'"$ftid"')" state)" == "failed" ]]'

  wait_until "events 出现 task.* 事件" 30 \
    'r=$(api GET "/api/v1/alerts/events?event_type=task.failed&page=1&size=5"); [[ "$(json_get "$r" total)" -ge 1 ]]'
else
  warn "无在线节点或命名空间：跳过任务告警"
fi

step "TC-ALERT-004 节点离线告警"
if [[ -n "$nid" ]]; then
  api POST "/api/v1/nodes/$nid/disable" '{"reason":"qa-alert"}' >/dev/null
  wait_until "events 出现 node.* 事件" 60 \
    'r=$(api GET "/api/v1/alerts/events?page=1&size=10"); python3 -c "import sys,json; d=json.loads(sys.stdin.read() or \"{}\"); sys.exit(0 if any(str(e.get(\"event_type\",\"\")).startswith(\"node.\") for e in d.get(\"list\",[])) else 1)" <<<"$r"'
  api POST "/api/v1/nodes/$nid/enable" >/dev/null
fi

step "清理：删除渠道"
api DELETE "/api/v1/alerts/channels/$ch_id" >/dev/null
assert_http_ok "DELETE channel"

exit_with_summary
