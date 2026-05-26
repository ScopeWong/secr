#!/usr/bin/env bash
# 05_task_basic.sh —— 任务管理基础流程。
# 对应文档章节：4 任务管理 1)~3)、5)、6)、7)。
#   1) 新建 + 草稿存储
#   2) 草稿删除
#   3) 任务取消执行
#   5) 验证任务启动只占用一次（同一任务的 running 实例数=1）
#   6) 启动超时（timeout_sec 极小） → state=timeout（或 failed）
#   7) 任务提交 → 生成提交实例（instance）
set -uo pipefail
HERE="$(cd "$(dirname "$0")" && pwd)"
# shellcheck source=./_lib.sh
source "$HERE/_lib.sh"

nid=$(first_online_node_id || true)
if [[ -z "${nid:-}" ]]; then
  fail "无在线节点，跳过本场景"
  exit_with_summary
fi
nresp=$(api GET "/api/v1/nodes/$nid")
node_str=$(json_get "$nresp" node_id)
log "选用 node=$node_str"

# 控制台任务必须指定 namespace（service.ConsoleTaskService.Create 校验）。
# 通过 default_namespace_id 懒加载/创建 qa-default 并把在线节点绑定进去。
ns_id=$(default_namespace_id || true)
if [[ -z "${ns_id:-}" ]]; then
  fail "无法获取 default namespace（创建失败），跳过本场景"
  exit_with_summary
fi
log "使用 namespace_id=$ns_id"

# ---------- 1) 新建草稿 + 删除 ----------
step "TC-TASK-001 新建草稿任务"
body=$(NS_ID="$ns_id" NODE_STR="$node_str" RND="$RANDOM" python3 - <<'PY'
import json, os
print(json.dumps({
  "name": "qa-draft-" + os.environ["RND"],
  "cmd": "echo qa-draft",
  "target_mode": "manual",
  "target_node_id": os.environ["NODE_STR"],
  "namespace_id": int(os.environ["NS_ID"]),
  "draft": True
}))
PY
)
resp=$(api POST "/api/v1/tasks" "$body")
assert_http_ok "POST 草稿任务"
draft_id=$(json_get "$resp" id)
state=$(json_get "$resp" state)
assert_eq "新建即 draft" "$state" "draft"

step "TC-TASK-002 删除草稿"
api POST "/api/v1/tasks/$draft_id/delete_draft" >/dev/null
assert_http_ok "delete_draft"
resp=$(api GET "/api/v1/tasks/$draft_id")
assert_http_eq "草稿已不存在 (404)" "404"

# ---------- 7) 提交 → 生成提交实例 ----------
step "TC-TASK-007 草稿提交 → 任务进入调度 → 终态后产生 instance"
body=$(NS_ID="$ns_id" NODE_STR="$node_str" RND="$RANDOM" python3 - <<'PY'
import json, os
print(json.dumps({
  "name": "qa-submit-" + os.environ["RND"],
  "cmd": "sleep 2 && echo qa-done",
  "target_mode": "manual",
  "target_node_id": os.environ["NODE_STR"],
  "namespace_id": int(os.environ["NS_ID"]),
  "draft": True,
  "timeout_sec": 60
}))
PY
)
resp=$(api POST "/api/v1/tasks" "$body")
draft2=$(json_get "$resp" id)
assert_neq_empty "draft2.id" "$draft2"

api POST "/api/v1/tasks/$draft2/submit" >/dev/null
assert_http_ok "submit 草稿"

wait_until "TC-TASK-007 任务到达终态(succeeded)" 60 \
  '[[ "$(json_get "$(api GET /api/v1/tasks/'"$draft2"')" state)" == "succeeded" ]]'

# instance 列表里能看到该任务的 run（用 task 业务 id 作 keyword 而非数字主键 id）
draft2_resp=$(api GET "/api/v1/tasks/$draft2")
draft2_bizid=$(json_get "$draft2_resp" task_id)
inst=$(api GET "/api/v1/instances?source=task&keyword=${draft2_bizid}&page=1&size=5")
assert_http_ok "GET /api/v1/instances?source=task"
inst_total=$(json_get "$inst" total)
[[ "$inst_total" -ge 1 ]] && record_ok "提交实例数 ≥ 1（total=${inst_total}）" \
                          || record_fail "未生成提交实例（total=${inst_total}）"

# ---------- 3) 取消执行 ----------
step "TC-TASK-003 取消正在执行的任务"
body=$(NS_ID="$ns_id" NODE_STR="$node_str" RND="$RANDOM" python3 - <<'PY'
import json, os
print(json.dumps({
  "name": "qa-cancel-" + os.environ["RND"],
  "cmd": "sleep 30",
  "target_mode": "manual",
  "target_node_id": os.environ["NODE_STR"],
  "namespace_id": int(os.environ["NS_ID"]),
  "draft": False,
  "timeout_sec": 120
}))
PY
)
resp=$(api POST "/api/v1/tasks" "$body")
assert_http_ok "提交常驻任务"
tid=$(json_get "$resp" id)

# 等到 running 再 cancel
wait_until "等待 running" 30 \
  '[[ "$(json_get "$(api GET /api/v1/tasks/'"$tid"')" state)" == "running" ]]'

# 5) 验证 running 期间该任务在节点 running_tasks 里只占 1 个
# 注意时序：server 把 task state=running 是在 FetchPending 时切的（agent 心跳到时），
# 但 RunningRegistry（/running_tasks 接口数据源）要等 agent **下一次** 心跳上报 running
# 列表才更新。给最多 ~2 个心跳周期（≈12s）的等待时间。
trresp=$(api GET "/api/v1/tasks/$tid")
biz_tid=$(json_get "$trresp" task_id)
occ_final=0
for _ in 1 2 3 4 5 6; do
  rt=$(api GET "/api/v1/nodes/$nid/running_tasks")
  occ=$(printf '%s' "$rt" | python3 -c '
import sys, json
target = sys.argv[1]
d=json.loads(sys.stdin.read() or "{}")
print(sum(1 for it in d.get("list",[]) if str(it.get("task_id"))==target))
' "$biz_tid")
  if [[ "$occ" == "1" ]]; then
    occ_final=1
    break
  fi
  sleep 3
done
[[ "$occ_final" == "1" ]] && record_ok "running_tasks 中该任务出现 1 次" \
                          || record_fail "running 中重复占用或未出现：${occ}"

# 此期间删除节点应失败（与 01 协同验证）
del=$(api DELETE "/api/v1/nodes/$nid")
delcode=$(last_http_code)
if [[ "$delcode" =~ ^4[0-9][0-9]$ ]]; then
  record_ok "running 期间删除节点被拒（HTTP ${delcode}）"
else
  record_fail "running 期间删除未被拒，HTTP=$delcode"
fi

api POST "/api/v1/tasks/$tid/cancel" >/dev/null
assert_http_ok "cancel"
wait_until "任务变 canceled" 30 \
  '[[ "$(json_get "$(api GET /api/v1/tasks/'"$tid"')" state)" == "canceled" ]]'

# ---------- 6) 启动超时 ----------
step "TC-TASK-006 启动超时（timeout_sec=1，cmd=sleep 30）"
body=$(NS_ID="$ns_id" NODE_STR="$node_str" RND="$RANDOM" python3 - <<'PY'
import json, os
print(json.dumps({
  "name": "qa-timeout-" + os.environ["RND"],
  "cmd": "sleep 30",
  "target_mode": "manual",
  "target_node_id": os.environ["NODE_STR"],
  "namespace_id": int(os.environ["NS_ID"]),
  "draft": False,
  "timeout_sec": 1
}))
PY
)
resp=$(api POST "/api/v1/tasks" "$body")
to_tid=$(json_get "$resp" id)
wait_until "进入 timeout/failed 终态" 30 \
  'st=$(json_get "$(api GET /api/v1/tasks/'"$to_tid"')" state); [[ "$st" == "timeout" || "$st" == "failed" ]]'

exit_with_summary
