#!/usr/bin/env bash
# 03_cluster_install_agent.sh —— 集群任务管理：通过 SSH 安装 Agent。
# 对应文档章节：2 集群任务管理（使用 scripts/test_env/ssh_devcloud.txt 测试 install_agent）。
#
# 仅验证：
#   1) POST /api/v1/cluster_tasks/install_agent 返回 task_id
#   2) GET  /api/v1/cluster_tasks?kind=install_agent 列表能看到该任务
#   3) GET  /api/v1/cluster_tasks/{id} 进度从 pending → running → success/failed 之一终态
# 不强制 agent 注册成功（按文档要求"可不验证注册"）。
#
# 安全提示：本脚本仅在脚本运行期使用 ssh 凭据；凭据来自 scripts/test_env/ssh_devcloud.txt，
# 不会被回写到任何持久化文件。请在受控环境运行。
set -uo pipefail
HERE="$(cd "$(dirname "$0")" && pwd)"
# shellcheck source=./_lib.sh
source "$HERE/_lib.sh"

CRED_FILE="$SECR_ROOT/scripts/test_env/ssh_devcloud.txt"
if [[ ! -f "$CRED_FILE" ]]; then
  warn "缺少 $CRED_FILE，跳过本场景"
  exit_with_summary
fi

# 解析 ip / port / username / password（容忍 "key:value" 与 "key: value" 两种）
parse_kv() {
  local key="$1"
  awk -v k="$key" '
    {
      # 去掉首尾空格
      sub(/^[ \t]+/,""); sub(/[ \t]+$/,"");
      # 兼容 "key:value" 和 "key: value"
      if (index($0, k":") == 1) {
        sub("^"k":[ \t]*","", $0);
        print; exit
      }
    }' "$CRED_FILE"
}
HOST=$(parse_kv "ip")
PORT=$(parse_kv "port")
USER=$(parse_kv "username")
PASS=$(parse_kv "password")

if [[ -z "$HOST" || -z "$USER" || -z "$PASS" ]]; then
  fail "ssh_devcloud.txt 解析失败 host=$HOST user=$USER"
  exit_with_summary
fi
PORT="${PORT:-22}"
log "目标主机：$USER@$HOST:$PORT"

step "POST /api/v1/cluster_tasks/install_agent"
body=$(python3 -c "
import json,os
print(json.dumps({
  'host': os.environ['HOST'],
  'port': int(os.environ['PORT']),
  'user': os.environ['USER_'],
  'password': os.environ['PASS'],
  'install_dir': '/data/secr/agent',
}))
" HOST="$HOST" PORT="$PORT" USER_="$USER" PASS="$PASS" 2>/dev/null) || true

# python -c 接收 env 写法上面较繁琐，直接拼一份保险写法：
body=$(python3 - <<PY
import json
print(json.dumps({
  "host": "$HOST",
  "port": int("$PORT"),
  "user": "$USER",
  "password": "$PASS",
  "install_dir": "/data/secr/agent"
}))
PY
)

resp=$(api POST "/api/v1/cluster_tasks/install_agent" "$body")
assert_http_ok "install_agent 返回 2xx"
task_id=$(json_get "$resp" task_id)
assert_neq_empty "task_id" "$task_id"

step "等待 install_agent 关键阶段（按文档要求只验证：Agent 下发 / 配置下发 / 启动命令执行）"
# 按需求拆三段（与 server biz/cluster_task.go 真实 report 文案对齐）：
#   60%   agent.yaml written from global config           （配置文件下发）
#   80%   agent binary located: <path>                     （Agent 二进制下发/就位）
#   100%  agent started; please verify by checking heartbeat（启动命令执行）
# 用 log 字段累积内容里的关键字判定，不强制等 agent 实际注册。
# 备注：当前 server 实现走 PATH 探测路径（不做 scp），若目标主机无 secr-agent
# 二进制，会在 60% 后 fail；此时"Agent 下发"阶段未通过属预期。
end=$((SECONDS + 180))
final_status=""
last_log=""
saw_config=0
saw_binary=0
saw_startcmd=0
while (( SECONDS < end )); do
  detail=$(api GET "/api/v1/cluster_tasks/$task_id")
  st=$(json_get "$detail" status)
  pg=$(json_get "$detail" progress)
  lg=$(json_get "$detail" log)
  log "status=$st progress=$pg"
  if [[ -n "$lg" && "$lg" != "$last_log" ]]; then
    last_log="$lg"
  fi
  [[ "$last_log" == *"agent.yaml written"* ]] && saw_config=1
  [[ "$last_log" == *"agent binary located"* ]] && saw_binary=1
  [[ "$last_log" == *"agent started"* ]] && saw_startcmd=1
  case "$st" in
    success|failed) final_status="$st"; break ;;
  esac
  if (( saw_config == 1 && saw_binary == 1 && saw_startcmd == 1 )); then
    final_status="staged-ok"
    break
  fi
  sleep 5
done

detail_final=$(api GET "/api/v1/cluster_tasks/$task_id")
last_log=$(json_get "$detail_final" log)
final_st=$(json_get "$detail_final" status)
log "final status=$final_st"
log "log（截断 800 字符）="
printf '  %s\n' "${last_log:0:800}"

if [[ -n "$final_status" ]]; then
  record_ok "install_agent 已观察到关键阶段或到达终态：$final_status (server st=$final_st)"
else
  record_fail "install_agent 180s 内未到终态、且三阶段未全部出现"
fi

# 三阶段断言（按用户要求；任一未命中视为失败）
if (( saw_config == 1 )); then
  record_ok "配置文件下发阶段日志命中（agent.yaml written from global config）"
else
  record_fail "未在 log 中观察到配置文件下发关键字"
fi
if (( saw_binary == 1 )); then
  record_ok "Agent 二进制下发阶段日志命中（agent binary located）"
else
  record_fail "未在 log 中观察到 Agent 二进制下发关键字（当前 server 实现走 PATH 探测，目标主机需预置 secr-agent 二进制）"
fi
if (( saw_startcmd == 1 )); then
  record_ok "Agent 启动命令执行阶段日志命中（agent started）"
else
  record_fail "未在 log 中观察到 Agent 启动命令关键字"
fi

step "确认列表能查到该任务"
listresp=$(api GET "/api/v1/cluster_tasks?kind=install_agent&page=1&size=20")
assert_http_ok "list cluster_tasks"
hit=$(printf '%s' "$listresp" | python3 -c '
import sys, json
target = sys.argv[1]
d = json.loads(sys.stdin.read() or "{}")
for it in d.get("list", []):
    if str(it.get("id")) == target:
        print("hit"); break
' "$task_id")
[[ "$hit" == "hit" ]] && record_ok "列表中找到 task_id=$task_id" \
                      || record_fail "列表缺少 task_id=$task_id"

exit_with_summary
