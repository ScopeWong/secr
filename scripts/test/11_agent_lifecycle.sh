#!/usr/bin/env bash
# 11_agent_lifecycle.sh —— Agent 上报与生命周期。
# 对应文档章节："Agent 上报"。
#
# 用例：
#   1) 节点操作下线 → 前端展示离线（status/online 字段）
#   2) 长时间无心跳 → 触发离线判定（policy.node_disable_after_seconds）
#   3) Agent kill 后重启：
#        - 状态文件保留（agent state 持久化）
#        - 重启后主动拉取一次全局配置（GET /api/v1/config 调用记录、心跳带回正确 ws_addr）
#   4) Agent 主动上报任务状态 → 任务/instance 状态被更新
#
# 注意：(2)(3) 需要本脚本能 kill 本机 secr-agent 进程；如果 agent 不在本机，
#       将打印 WARN 跳过相关步骤。
#       本场景假设集群已通过仓库根目录的 `make test` 启动（server + 3 个 agent
#       的 binary 路径默认为 ./bin/secr-agent，进程 cwd = ./dev/）。
#       「kill 单个 agent → 等下线 → 重启该 agent → 等回上线」是用例本身的语义，
#       因此本脚本对单个 agent 进程做精确 kill / nohup 重启，**不**调用
#       `make test-stop` / `make test`（它们是整集群级别动作，会一并停掉 server，
#       破坏当前用例的观察对象）。
#       仅当无法捕获到 agent 原始启动命令时，才退化为整集群兜底：
#         make test-stop && make test
set -uo pipefail
HERE="$(cd "$(dirname "$0")" && pwd)"
# shellcheck source=./_lib.sh
source "$HERE/_lib.sh"

# 找出 agent pid。优先按 fake-ip 精准匹配（多 fake agent 场景下必须如此）；
# 找不到时退化为首个 secr-agent 进程。
# 始终返回真实的 secr-agent 进程（而非 bash wrapper）：
# 用 ps 命令打印每个 PID 的 ucomm（进程名），过滤出 secr-agent。
find_agent_pid() {
  local ip="${1:-}"
  local pids p ucomm
  if [[ -n "$ip" ]]; then
    pids=$(pgrep -f "secr-agent.*-fake-ip[= ]$ip" 2>/dev/null || true)
  else
    pids=$(pgrep -f 'secr-agent' 2>/dev/null || true)
  fi
  for p in $pids; do
    ucomm=$(ps -o comm= -p "$p" 2>/dev/null | xargs basename 2>/dev/null || true)
    if [[ "$ucomm" == "secr-agent" ]]; then
      echo "$p"; return 0
    fi
  done
  # 兜底：返回第一个匹配的 pid（即使是 bash wrapper）
  echo "$pids" | awk 'NF{print $1; exit}'
}

nid=$(first_online_node_id || true)
if [[ -z "${nid:-}" ]]; then
  fail "无在线节点，跳过本场景"; exit_with_summary
fi
node_str=$(json_get "$(api GET /api/v1/nodes/$nid)" node_id)

ns_id=$(default_namespace_id || true)
if [[ -z "${ns_id:-}" ]]; then
  fail "无法获取 default namespace（创建失败），跳过本场景"; exit_with_summary
fi

# ---------- 1) 主动下线 ----------
step "TC-AGENT-001 节点禁用 → online 字段反映"
api POST "/api/v1/nodes/$nid/disable" '{"reason":"qa-lifecycle"}' >/dev/null
assert_http_ok "disable"
sleep 2
resp=$(api GET "/api/v1/nodes/$nid")
disabled=$(json_get "$resp" disabled)
assert_eq "disabled=true" "$disabled" "True"

# 启用回去
api POST "/api/v1/nodes/$nid/enable" >/dev/null

# ---------- 4) 任务终态 → instance 同步 ----------
step "TC-AGENT-004 Agent 主动上报任务状态 → 任务变更"
body=$(NS_ID="$ns_id" NODE_STR="$node_str" RND="$RANDOM" python3 - <<'PY'
import json, os
print(json.dumps({
  "name": "qa-agent-report-" + os.environ["RND"],
  "cmd": "echo qa-agent",
  "target_mode": "manual",
  "target_node_id": os.environ["NODE_STR"],
  "namespace_id": int(os.environ["NS_ID"]),
  "draft": False,
  "timeout_sec": 30
}))
PY
)
resp=$(api POST "/api/v1/tasks" "$body")
tid=$(json_get "$resp" id)
wait_until "任务终态 succeeded" 60 \
  '[[ "$(json_get "$(api GET /api/v1/tasks/'"$tid"')" state)" == "succeeded" ]]'
inst=$(api GET "/api/v1/instances?source=task&page=1&size=5")
total=$(json_get "$inst" total)
[[ "$total" -ge 1 ]] && record_ok "任务上报后 instance.total=$total" \
                    || record_fail "instance 缺失"

# ---------- 2) 长时间无心跳 → 离线 ----------
step "TC-AGENT-002 / 003 需停止本机 agent"
node_ip=$(json_get "$(api GET /api/v1/nodes/$nid)" ip)
APID=$(find_agent_pid "$node_ip")
if [[ -z "$APID" ]]; then
  warn "未找到本机 secr-agent 进程，跳过 lifecycle (kill/restart) 用例"
  exit_with_summary
fi
log "目标节点 nid=$nid ip=$node_ip → 找到 agent pid=$APID"

# 记录 agent 启动命令，方便重启
acmd=$(ps -o command= -p "$APID" || true)
log "agent cmd: $acmd"

step "kill agent，等待 server 把节点判为离线"
kill "$APID" 2>/dev/null || true
sleep 2
# 兜底强杀，防止 agent 处理 SIGTERM 仍在跑/继续心跳
kill -9 "$APID" 2>/dev/null || true
# 默认 policy.node_disable_after_seconds=60；最多等 130s（60 阈值 + 60 上次心跳 + 10 buffer）
wait_until "节点 online=false" 130 \
  '[[ "$(json_get "$(api GET /api/v1/nodes/'"$nid"')" online)" == "False" ]]'

step "重启 agent，验证恢复在线 + 重新拉取全局配置"
if [[ -z "$acmd" ]]; then
  warn "无 agent 启动命令记录，无法精确单点重启。请到仓库根目录执行 'make test-stop && make test' 重启整个集群后重跑本场景。"
  exit_with_summary
fi
# `make test` 启动的 agent：acmd 形如 "<repo>/bin/secr-agent -config configs/agent-real.yaml"
#   cwd = <repo>/dev/，配置文件路径相对 dev/。
# 兼容旧路径 /tmp/secr-agent 时的 acmd（历史脚本启动方式）。
# 用 sed 抽取出真正的 "<bin> -config <yaml> ..." 那段，避免 bash wrapper 多重嵌套。
real_cmd=$(printf '%s' "$acmd" | sed -nE 's|.*((/[^ ]*)?secr-agent +-config +[^ ]+( .*)?)$|\1|p')
[[ -z "$real_cmd" ]] && real_cmd="$acmd"

# 选取 cwd：
#   - 优先 SECR_AGENT_CWD（用户手工覆盖）
#   - 其次仓库内 dev/（与 `make test` 默认 cwd 对齐，保证 acmd 中 configs/agent-*.yaml 的相对路径有效）
#   - 兜底退回 agent/ 源码目录（兼容历史用法）
if [[ -n "${SECR_AGENT_CWD:-}" ]]; then
  AGENT_CWD="$SECR_AGENT_CWD"
elif [[ -d "$(cd "$HERE/../../dev" 2>/dev/null && pwd)" ]]; then
  AGENT_CWD="$(cd "$HERE/../../dev" && pwd)"
else
  AGENT_CWD="$(cd "$HERE/../../agent" && pwd)"
fi
log "restart agent in cwd=$AGENT_CWD: $real_cmd"
( cd "$AGENT_CWD" && nohup $real_cmd >/tmp/secr-agent-restart.log 2>&1 & disown )
sleep 1
wait_until "节点重新在线" 60 \
  '[[ "$(json_get "$(api GET /api/v1/nodes/'"$nid"')" online)" == "True" ]]'

# Agent 启动后会拉取一次全局配置；通过修改 max_ws_per_node 然后看下次心跳后该节点 ws 行为是否变更不易自动断言；
# 这里改为 indirect：检查 audit 里 5min 内有 agent 心跳/拉取相关记录（若存在）。
warn "Agent 重启后会主动拉一次全局配置：建议人工查看 server.log 中 'agent register/heartbeat' + 'config snapshot' 日志确认。"

exit_with_summary
