#!/usr/bin/env bash
# 09_audit_config.sh —— 审计日志 + 全局配置（含下发到 Agent / 持久化校验）。
# 对应文档章节：8 审计日志、9 全局配置。
set -uo pipefail
HERE="$(cd "$(dirname "$0")" && pwd)"
# shellcheck source=./_lib.sh
source "$HERE/_lib.sh"

step "TC-AUDIT-001 审计日志列表"
resp=$(api GET "/api/v1/audits?page=1&size=20")
assert_http_ok "GET /api/v1/audits"
total=$(json_get "$resp" total)
[[ "$total" -ge 1 ]] && record_ok "audit total=$total" || record_fail "audit total=${total}（应至少 ≥ 1）"

step "TC-AUDIT-002 触发一次写操作并断言审计可查"
nid=$(first_online_node_id || true)
if [[ -n "$nid" ]]; then
  api POST "/api/v1/nodes/$nid/disable" '{"reason":"qa-audit"}' >/dev/null
  api POST "/api/v1/nodes/$nid/enable" >/dev/null
fi
wait_until "找到含 operator=$OPERATOR 的审计行" 10 \
  'r=$(api GET "/api/v1/audits?page=1&size=20"); python3 -c "import sys,json; d=json.loads(sys.stdin.read() or \"{}\"); sys.exit(0 if any(it.get(\"operator\")==\"$OPERATOR\" for it in d.get(\"list\",[])) else 1)" <<<"$r"'

step "TC-CFG-001 读全局配置"
resp=$(api GET "/api/v1/config")
assert_http_ok "GET /api/v1/config"
old_log_dir=$(json_get "$resp" log_dir)
old_max=$(json_get "$resp" max_resource_pct)
old_min=$(json_get "$resp" min_resource_remain_pct)
log "old log_dir=$old_log_dir max=$old_max min=$old_min"

step "TC-CFG-002 更新 log_dir + 校验 max/min 互斥"
# 互斥：max 与 min 同时 >0 应被拒
bad=$(python3 - <<PY
import json
print(json.dumps({
  "report_interval": int("$(json_get "$resp" report_interval)" or "10"),
  "node_disable_after_seconds": int("$(json_get "$resp" node_disable_after_seconds)" or "60"),
  "max_resource_pct": 80,
  "min_resource_remain_pct": 20,
  "max_ws_per_node": int("$(json_get "$resp" max_ws_per_node)" or "32"),
  "log_dir": "$old_log_dir",
  "env_check_cmds": []
}))
PY
)
api PUT "/api/v1/config" "$bad" >/dev/null
if [[ "$(last_http_code)" =~ ^4[0-9][0-9]$ ]]; then
  record_ok "max/min 互斥被拒（HTTP $(last_http_code)）"
else
  record_fail "互斥未被拒，HTTP=$(last_http_code)"
fi

# 合法更新：仅改 log_dir
new_log="/data/secr/logs/qa-$(date +%s)/"
good=$(python3 - <<PY
import json
print(json.dumps({
  "report_interval": int("$(json_get "$resp" report_interval)" or "10"),
  "node_disable_after_seconds": int("$(json_get "$resp" node_disable_after_seconds)" or "60"),
  "max_resource_pct": int("$old_max" or "80"),
  "min_resource_remain_pct": int("$old_min" or "0"),
  "max_ws_per_node": int("$(json_get "$resp" max_ws_per_node)" or "32"),
  "log_dir": "$new_log",
  "env_check_cmds": []
}))
PY
)
api PUT "/api/v1/config" "$good" >/dev/null
assert_http_ok "PUT 合法配置"

resp=$(api GET "/api/v1/config")
got_log=$(json_get "$resp" log_dir)
assert_eq "log_dir 已更新" "$got_log" "$new_log"

step "TC-CFG-003 校验 audit 中包含 config.update"
wait_until "audit 出现 config.update" 5 \
  'r=$(api GET "/api/v1/audits?page=1&size=20"); python3 -c "import sys,json; d=json.loads(sys.stdin.read() or \"{}\"); sys.exit(0 if any(\"config\" in str(it.get(\"action\",\"\")) for it in d.get(\"list\",[])) else 1)" <<<"$r"'

# 还原
restore=$(python3 - <<PY
import json
print(json.dumps({
  "report_interval": int("$(json_get "$resp" report_interval)" or "10"),
  "node_disable_after_seconds": int("$(json_get "$resp" node_disable_after_seconds)" or "60"),
  "max_resource_pct": int("$old_max" or "80"),
  "min_resource_remain_pct": int("$old_min" or "0"),
  "max_ws_per_node": int("$(json_get "$resp" max_ws_per_node)" or "32"),
  "log_dir": "$old_log_dir",
  "env_check_cmds": []
}))
PY
)
api PUT "/api/v1/config" "$restore" >/dev/null

step "TC-CFG-004 持久化校验提示"
warn "停机重启后配置应来自 DB（非 yaml 默认值）。该断言需要外部脚本（停 server → 重启）配合，本脚本仅打印提示。"

exit_with_summary
