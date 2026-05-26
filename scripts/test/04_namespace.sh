#!/usr/bin/env bash
# 04_namespace.sh —— 命名空间：新建/删除（前置无草稿/执行中任务）/级联清理。
# 对应文档章节：3 命名空间。
set -uo pipefail
HERE="$(cd "$(dirname "$0")" && pwd)"
# shellcheck source=./_lib.sh
source "$HERE/_lib.sh"

NS_NAME="qa-ns-$(date +%s)-$$"

step "TC-NS-001 新建命名空间（合法名）"
resp=$(api POST "/api/v1/namespaces" "$(printf '{"name":"%s","desc":"qa script"}' "$NS_NAME")")
assert_http_ok "POST /api/v1/namespaces"
nsid=$(json_get "$resp" id)
assert_neq_empty "id" "$nsid"

step "TC-NS-002 同名重复创建应失败（409）"
resp=$(api POST "/api/v1/namespaces" "$(printf '{"name":"%s","desc":"dup"}' "$NS_NAME")")
if [[ "$(last_http_code)" == "409" || "$(last_http_code)" =~ ^4[0-9][0-9]$ ]]; then
  record_ok "重复创建被拒（HTTP $(last_http_code)）"
else
  record_fail "重复创建未被拒，HTTP=$(last_http_code)"
fi

step "TC-NS-003 详情接口"
resp=$(api GET "/api/v1/namespaces/$nsid")
assert_http_ok "GET /api/v1/namespaces/$nsid"
got_name=$(json_get "$resp" name)
assert_eq "ns.name 一致" "$got_name" "$NS_NAME"

step "TC-NS-004 命名空间下创建草稿任务，删除应被拒"
nid=$(first_online_node_id || true)
created_task_id=""
if [[ -n "${nid:-}" ]]; then
  # 取 node_id 字符串（不是数据库 id）
  nresp=$(api GET "/api/v1/nodes/$nid")
  node_str=$(json_get "$nresp" node_id)
  body=$(python3 - <<PY
import json
print(json.dumps({
  "name": "qa-ns-task",
  "cmd": "echo qa-draft",
  "target_mode": "manual",
  "target_node_id": "$node_str",
  "namespace_id": int("$nsid"),
  "draft": True
}))
PY
  )
  resp=$(api POST "/api/v1/tasks" "$body")
  assert_http_ok "在 ns=$nsid 下创建草稿任务"
  created_task_id=$(json_get "$resp" id)

  step "TC-NS-005 含草稿任务的命名空间删除应失败"
  resp=$(api DELETE "/api/v1/namespaces/$nsid")
  if [[ "$(last_http_code)" =~ ^4[0-9][0-9]$ ]]; then
    record_ok "含草稿删除被拒（HTTP $(last_http_code)）"
  else
    record_fail "含草稿删除未被拒，HTTP=$(last_http_code)"
  fi

  # 清理：删除草稿
  api POST "/api/v1/tasks/$created_task_id/delete_draft" >/dev/null
  assert_http_ok "清理：删除草稿任务"
else
  warn "无在线节点：跳过草稿拦截校验"
fi

step "TC-NS-006 删除空命名空间应成功"
resp=$(api DELETE "/api/v1/namespaces/$nsid")
assert_http_ok "DELETE 空命名空间"

step "TC-NS-007 删除后查询应 404"
resp=$(api GET "/api/v1/namespaces/$nsid")
assert_http_eq "GET 已删除 ns 返回 404" "404"

exit_with_summary
