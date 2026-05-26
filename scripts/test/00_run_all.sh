#!/usr/bin/env bash
# scripts/test/00_run_all.sh —— 一键跑全部测试场景（按"全量测试用例"文档分组）。
#
# 用法：
#   bash scripts/test/00_run_all.sh                    # 跑全部
#   bash scripts/test/00_run_all.sh 01 02              # 仅跑 01、02 场景脚本
#   SERVER_HTTP=http://10.0.0.1:8080 bash scripts/test/00_run_all.sh
#
# 退出码：任一场景失败 → 整体退出码 1。
set -uo pipefail
HERE="$(cd "$(dirname "$0")" && pwd)"
# shellcheck source=./_lib.sh
source "$HERE/_lib.sh"

# 候选场景列表（按文档章节顺序）
ALL=(
  "01_node_mgmt.sh"
  "02_node_ws_logtail_terminal.sh"
  "03_cluster_install_agent.sh"
  "04_namespace.sh"
  "05_task_basic.sh"
  "06_task_callback.sh"
  "07_task_group.sh"
  "08_alert_smtp.sh"
  "09_audit_config.sh"
  "10_authkey_3rdparty.sh"
  "11_agent_lifecycle.sh"
  "12_callback_hook.sh"
)

selected=()
if [[ "$#" -gt 0 ]]; then
  # 允许传 "01" / "01_node_mgmt" / "01_node_mgmt.sh" 任一形式
  for arg in "$@"; do
    for s in "${ALL[@]}"; do
      if [[ "$s" == *"$arg"* ]]; then
        selected+=("$s")
      fi
    done
  done
else
  selected=("${ALL[@]}")
fi

step "前置检查：server 健康 + 至少 1 个在线节点"
if ! ping_server; then
  fail "server $SERVER_HTTP 不可达。请先在仓库根目录执行 'make build && make test' 启动测试集群（或 'make test-status' 排查），再重新运行本脚本。"
  exit 2
fi
ok "server reachable: $SERVER_HTTP/health"

if ! first_online_node_id >/dev/null 2>&1; then
  warn "目前没有在线节点（agent online=true && status=1）。03_cluster_install_agent.sh 之外的脚本可能会跳过部分用例。"
fi

total_fail=0
declare -a results
for s in "${selected[@]}"; do
  step "RUN $s"
  if bash "$HERE/$s"; then
    results+=("$s OK")
  else
    results+=("$s FAIL")
    total_fail=$((total_fail+1))
  fi
done

step "全部场景结果"
for r in "${results[@]}"; do
  printf "  - %s\n" "$r"
done
printf "\n%d failed of %d.\n" "$total_fail" "${#results[@]}"
[[ "$total_fail" -eq 0 ]] || exit 1
