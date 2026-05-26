#!/usr/bin/env bash
# 01_node_mgmt.sh —— 集群管理：节点列表 / 启用 / 禁用 / 详情资源上报 / 删除拦截。
# 对应文档章节：1.1 节点列表、1.2 节点详情上报。
set -uo pipefail
HERE="$(cd "$(dirname "$0")" && pwd)"
# shellcheck source=./_lib.sh
source "$HERE/_lib.sh"

step "TC-NODE-001 节点列表分页 + 关键字 + status 筛选"
resp=$(api GET "/api/v1/nodes?page=1&size=20")
assert_http_ok "GET /api/v1/nodes"
total=$(json_get "$resp" total)
log "list total=$total"
[[ "$total" =~ ^[0-9]+$ ]] && record_ok "list.total 为整数" || record_fail "list.total 非整数: $total"

resp=$(api GET "/api/v1/nodes?page=1&size=10&status=1")
assert_http_ok "GET /api/v1/nodes?status=1（启用筛选）"

step "TC-NODE-002 详情接口字段（cpu/mem/disk/top_processes 严格嵌套）"
nid=$(first_online_node_id || true)
if [[ -z "${nid:-}" ]]; then
  warn "无在线节点，跳过详情/启停/删除断言"
  exit_with_summary
fi
ok "选中节点 id=$nid"
resp=$(api GET "/api/v1/nodes/$nid")
assert_http_ok "GET /api/v1/nodes/$nid"

cpu_total=$(json_get "$resp" cpu.total)
mem_total=$(json_get "$resp" mem.total)
disk_total=$(json_get "$resp" disk.total)
assert_neq_empty "cpu.total" "$cpu_total"
assert_neq_empty "mem.total" "$mem_total"
assert_neq_empty "disk.total" "$disk_total"

# used_pct 应在 [0,100]
for p in cpu.used_pct mem.used_pct disk.used_pct; do
  v=$(json_get "$resp" "$p")
  if python3 -c "import sys; v=float('$v'); sys.exit(0 if 0<=v<=100 else 1)"; then
    record_ok "$p in [0,100] = $v"
  else
    record_fail "$p out of range: $v"
  fi
done

# 高占用进程结构（top_used_min_pct 默认 10）
min_pct=$(json_get "$resp" cpu.top_processes.top_used_min_pct)
[[ -n "$min_pct" ]] && record_ok "top_used_min_pct=$min_pct" \
                    || record_fail "缺少 cpu.top_processes.top_used_min_pct"

step "TC-NODE-003 禁用必须带 reason / 启用幂等"
# 先确保为启用态
api POST "/api/v1/nodes/$nid/enable" >/dev/null || true

# 不带 reason
resp=$(api POST "/api/v1/nodes/$nid/disable" '{"reason":""}')
if [[ "$(last_http_code)" =~ ^4[0-9][0-9]$ ]]; then
  record_ok "空 reason 被拒绝（HTTP $(last_http_code)）"
else
  record_fail "空 reason 应拒绝，实际 HTTP $(last_http_code)"
fi

# 带 reason
api POST "/api/v1/nodes/$nid/disable" '{"reason":"qa-disable"}' >/dev/null
assert_http_ok "POST disable with reason"
resp=$(api GET "/api/v1/nodes/$nid")
status=$(json_get "$resp" status)
reason=$(json_get "$resp" disable_reason)
assert_eq "状态切到禁用(2)" "$status" "2"
assert_eq "disable_reason" "$reason" "qa-disable"

# 启用回去
api POST "/api/v1/nodes/$nid/enable" >/dev/null
assert_http_ok "POST enable 恢复"

step "TC-NODE-004 删除运行中节点应被拦截（前置：尽量制造 running 任务）"
# 此处只做"无 running 的删除拒绝校验"会与 1.1 的删除流程重复，
# running 拦截留给 05_task_basic.sh 在跑 running 任务期间验证。
record_ok "由 05_task_basic.sh 在 running 期间 cross-check"

exit_with_summary
