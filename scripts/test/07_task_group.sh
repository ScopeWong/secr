#!/usr/bin/env bash
# 07_task_group.sh —— 任务组：CRUD + 关联草稿 + 提交 → 生成提交实例。
# 对应文档章节：5 任务组、6 提交实例。
set -uo pipefail
HERE="$(cd "$(dirname "$0")" && pwd)"
# shellcheck source=./_lib.sh
source "$HERE/_lib.sh"

nid=$(first_online_node_id || true)
if [[ -z "${nid:-}" ]]; then
  fail "无在线节点，跳过本场景"; exit_with_summary
fi
node_str=$(json_get "$(api GET /api/v1/nodes/$nid)" node_id)

ns_id=$(default_namespace_id || true)
if [[ -z "${ns_id:-}" ]]; then
  fail "无法获取 default namespace（创建失败），跳过本场景"; exit_with_summary
fi

step "TC-GROUP-001 新建任务组"
GNAME="qa-grp-$(date +%s)-$$"
body=$(printf '{"name":"%s","desc":"qa"}' "$GNAME")
resp=$(api POST "/api/v1/task_groups" "$body")
assert_http_ok "POST /api/v1/task_groups"
gid=$(json_get "$resp" id)
assert_neq_empty "group.id" "$gid"

step "TC-GROUP-002 任务组内新建任务"
# 注：组内任务通过 group_id 已经满足 service.ConsoleTaskService.Create 的校验
# （`req.GroupID == 0 && req.NamespaceID <= 0` 才报错），仍带上 namespace_id
# 让用例语义更明确，统一行为。
b1=$(NS_ID="$ns_id" NODE_STR="$node_str" RND="$RANDOM" python3 - <<'PY'
import json, os
print(json.dumps({
  "name": "qa-grp-task1-" + os.environ["RND"],
  "cmd": "echo grp-1",
  "target_mode": "manual",
  "target_node_id": os.environ["NODE_STR"],
  "namespace_id": int(os.environ["NS_ID"]),
  "draft": True,
  "timeout_sec": 30
}))
PY
)
resp=$(api POST "/api/v1/task_groups/$gid/tasks" "$b1")
assert_http_ok "task_groups/$gid/tasks"
gtid=$(json_get "$resp" id)
assert_neq_empty "组内任务 id" "$gtid"

step "TC-GROUP-003 关联游离草稿任务"
df=$(NS_ID="$ns_id" NODE_STR="$node_str" RND="$RANDOM" python3 - <<'PY'
import json, os
print(json.dumps({
  "name": "qa-detached-" + os.environ["RND"],
  "cmd": "echo detached",
  "target_mode": "manual",
  "target_node_id": os.environ["NODE_STR"],
  "namespace_id": int(os.environ["NS_ID"]),
  "draft": True
}))
PY
)
resp=$(api POST "/api/v1/tasks" "$df")
detached_id=$(json_get "$resp" id)

resp=$(api POST "/api/v1/task_groups/$gid/attach" "$(printf '{"task_ids":[%s]}' "$detached_id")")
assert_http_ok "attach 草稿"
attached=$(json_get "$resp" attached)
assert_eq "attached count" "$attached" "1"

# 校验任务列表里 group_name 注入
list=$(api GET "/api/v1/tasks?keyword=qa-detached")
hit_grp=$(printf '%s' "$list" | python3 -c '
import sys, json
target_id = str(sys.argv[1])
d=json.loads(sys.stdin.read() or "{}")
for it in d.get("list", []):
    if str(it.get("id")) == target_id:
        print(it.get("group_name","")); break
' "$detached_id")
assert_eq "task.group_name 透出" "$hit_grp" "$GNAME"

step "TC-GROUP-004 任务组提交 → instance 列表能查到 source=group"
resp=$(api POST "/api/v1/task_groups/$gid/submit")
assert_http_ok "submit group"

# 等任意一条组内任务到达终态
wait_until "组内任务进入终态" 90 \
  's1=$(json_get "$(api GET /api/v1/tasks/'"$gtid"')" state); s2=$(json_get "$(api GET /api/v1/tasks/'"$detached_id"')" state); [[ "$s1" =~ ^(succeeded|failed|timeout|canceled)$ && "$s2" =~ ^(succeeded|failed|timeout|canceled)$ ]]'

inst=$(api GET "/api/v1/instances?source=group&group_id=$gid&page=1&size=10")
assert_http_ok "instances?source=group"
total=$(json_get "$inst" total)
[[ "$total" -ge 1 ]] && record_ok "组级 instance total=$total" \
                     || record_fail "组级 instance 缺失 total=$total"

step "清理：删除任务组（已 submitted，应返回 409 - 设计内拒绝非草稿态删除）"
api DELETE "/api/v1/task_groups/$gid" >/dev/null
code="$(last_http_code)"
if [[ "$code" == "409" ]]; then
  record_ok "DELETE submitted group 正确拒绝 (HTTP 409)"
else
  record_fail "DELETE submitted group expected 409, got HTTP $code"
fi

# 再建一个 draft group 验证可删
step "DELETE draft group 应成功"
GNAME2="qa-grp-del-$(date +%s)-$$"
resp=$(api POST "/api/v1/task_groups" "$(printf '{"name":"%s","desc":"qa"}' "$GNAME2")")
gid2=$(json_get "$resp" id)
api DELETE "/api/v1/task_groups/$gid2" >/dev/null
assert_http_ok "DELETE draft 任务组"

exit_with_summary
