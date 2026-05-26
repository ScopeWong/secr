#!/usr/bin/env bash
# scripts/test/_lib.sh —— 全量测试用例脚本的公共库。
#
# 设计目标：
#   - 所有 scripts/test/*.sh 共享：HTTP 调用、JSON 取值、断言、彩色日志、临时目录。
#   - 不依赖 jq（默认用 python3 解析 JSON），方便在 macOS / Linux 任意环境直接运行。
#
# 环境变量（可在调用方覆盖，不传则用默认值）：
#   SERVER_HTTP   控制台 HTTP，默认 http://127.0.0.1:8080
#   SERVER_GRPC   控制台 gRPC，默认 127.0.0.1:9090
#   ADMIN_USER    控制台账号，默认 admin
#   ADMIN_PASS    控制台密码，默认 admin123
#   AUTH_TOKEN    OpenAPI 兜底 token，默认 secr-openapi-token-001
#   OPERATOR      审计日志 operator 字段，默认 qa-script
#   TEST_TMP      临时目录，默认 /tmp/secr-test-<场景脚本名>
#
# 注意：本库被 `source _lib.sh` 加载。请勿直接执行。
# shellcheck disable=SC2034,SC2155

set -uo pipefail

# ---------- 路径 ----------
SECR_TEST_LIB_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
SECR_ROOT="$(cd "$SECR_TEST_LIB_DIR/../.." && pwd)"

# ---------- 默认环境 ----------
: "${SERVER_HTTP:=http://127.0.0.1:8080}"
: "${SERVER_GRPC:=127.0.0.1:9090}"
: "${ADMIN_USER:=admin}"
: "${ADMIN_PASS:=admin123}"
: "${AUTH_TOKEN:=secr-openapi-token-001}"
: "${OPERATOR:=qa-script}"

# 每个脚本独立 tmp（用调用脚本的文件名做后缀）
_caller="$(basename "${BASH_SOURCE[1]:-test}" .sh)"
: "${TEST_TMP:=/tmp/secr-test-${_caller}}"
mkdir -p "$TEST_TMP"

# ---------- 彩色日志 ----------
_RED=$'\033[31m'; _GRN=$'\033[32m'; _YLW=$'\033[33m'; _CYA=$'\033[36m'; _RST=$'\033[0m'
log()   { printf "%s[INFO]%s %s\n" "$_CYA" "$_RST" "$*"; }
ok()    { printf "%s[ OK ]%s %s\n" "$_GRN" "$_RST" "$*"; }
warn()  { printf "%s[WARN]%s %s\n" "$_YLW" "$_RST" "$*"; }
fail()  { printf "%s[FAIL]%s %s\n" "$_RED" "$_RST" "$*"; }

step()  { printf "\n%s===== %s =====%s\n" "$_CYA" "$*" "$_RST"; }

# 失败计数；调用方使用 `exit_with_summary` 汇总
SECR_FAIL_COUNT=0
SECR_OK_COUNT=0
record_ok()   { SECR_OK_COUNT=$((SECR_OK_COUNT+1)); ok "$*"; }
record_fail() { SECR_FAIL_COUNT=$((SECR_FAIL_COUNT+1)); fail "$*"; }

exit_with_summary() {
  local total=$((SECR_OK_COUNT + SECR_FAIL_COUNT))
  printf "\n--- summary: %d ok, %d fail / %d total ---\n" \
    "$SECR_OK_COUNT" "$SECR_FAIL_COUNT" "$total"
  if [[ "$SECR_FAIL_COUNT" -gt 0 ]]; then
    exit 1
  fi
  exit 0
}

# ---------- HTTP 封装 ----------
# api METHOD PATH [JSON_BODY]
#   - 自动带 Authorization: Bearer $AUTH_TOKEN（OpenAPI 兜底 token）
#   - 自动带 X-Operator: $OPERATOR（审计日志 operator 落库）
#   - 输出 JSON 主体到 stdout；HTTP 状态码写到 $LAST_HTTP_CODE_FILE。
#   - 失败（非 2xx）不会自动 exit；调用方按需断言。
#
# 实现细节：
#   - 因为典型用法是 `resp=$(api GET ...)` —— bash 命令替换会开 subshell，
#     在 subshell 里给变量赋值无法回传父 shell。
#     所以 code 必须落到外部位置。这里固定写到 $LAST_HTTP_CODE_FILE。
#   - 提供 `last_http_code` helper 与 `LAST_HTTP_CODE` 兼容变量（每次调用同步刷新），
#     现有脚本（assert_http_ok / assert_http_eq）无需修改即可工作。
LAST_HTTP_CODE_FILE="$TEST_TMP/.http.code"
LAST_HTTP_CODE=0
: > "$LAST_HTTP_CODE_FILE"

# 内部：执行一次 curl，把 code 写到 $LAST_HTTP_CODE_FILE，body 写到 stdout
_secr_curl() {
  # 参数：method url body header1 header2 ...
  local method="$1"; shift
  local url="$1"; shift
  local body="$1"; shift
  local resp_file="$TEST_TMP/.http.body.$$"
  local code
  local -a headers=("$@")
  local -a curl_hdr=()
  local h
  if (( ${#headers[@]} > 0 )); then
    for h in "${headers[@]}"; do
      [[ -n "$h" ]] && curl_hdr+=("-H" "$h")
    done
  fi
  if [[ -n "$body" ]]; then
    if (( ${#curl_hdr[@]} > 0 )); then
      code=$(curl -sS -o "$resp_file" -w "%{http_code}" \
        -X "$method" "$url" \
        -H "Content-Type: application/json" \
        "${curl_hdr[@]}" \
        --data "$body" 2>/dev/null || echo "000")
    else
      code=$(curl -sS -o "$resp_file" -w "%{http_code}" \
        -X "$method" "$url" \
        -H "Content-Type: application/json" \
        --data "$body" 2>/dev/null || echo "000")
    fi
  else
    if (( ${#curl_hdr[@]} > 0 )); then
      code=$(curl -sS -o "$resp_file" -w "%{http_code}" \
        -X "$method" "$url" \
        "${curl_hdr[@]}" 2>/dev/null || echo "000")
    else
      code=$(curl -sS -o "$resp_file" -w "%{http_code}" \
        -X "$method" "$url" 2>/dev/null || echo "000")
    fi
  fi
  printf '%s' "$code" > "$LAST_HTTP_CODE_FILE"
  cat "$resp_file"
  rm -f "$resp_file"
}

api() {
  local method="$1"; shift
  local path="$1"; shift
  local body="${1:-}"
  _secr_curl "$method" "$SERVER_HTTP$path" "$body" \
    "Authorization: Bearer $AUTH_TOKEN" \
    "X-Operator: $OPERATOR"
}

api_no_auth() {
  local method="$1"; shift
  local path="$1"; shift
  local body="${1:-}"
  _secr_curl "$method" "$SERVER_HTTP$path" "$body"
}

api_with_token() {
  local token="$1"; shift
  local method="$1"; shift
  local path="$1"; shift
  local body="${1:-}"
  _secr_curl "$method" "$SERVER_HTTP$path" "$body" \
    "Authorization: Bearer $token"
}

# last_http_code：读取最近一次 api/api_no_auth/api_with_token 的 HTTP 状态码
last_http_code() {
  if [[ -s "$LAST_HTTP_CODE_FILE" ]]; then
    cat "$LAST_HTTP_CODE_FILE"
  else
    echo 0
  fi
}

# ---------- JSON 取值 ----------
# json_get JSON DOTPATH
#   例：json_get "$resp" list.0.id
#   仅支持 dict.key 与 list.index 形式；用 python3 解析。
#   用 pipe（不要同时 here-doc + here-string，bash 只会保留 here-doc）。
json_get() {
  local data="$1"; local path="$2"
  printf '%s' "$data" | python3 -c '
import sys, json
path = sys.argv[1]
data = json.loads(sys.stdin.read() or "null")
cur = data
for seg in path.split("."):
    if cur is None:
        break
    if isinstance(cur, list):
        try:
            cur = cur[int(seg)]
        except Exception:
            cur = None
    elif isinstance(cur, dict):
        cur = cur.get(seg)
    else:
        cur = None
if cur is None:
    print("")
elif isinstance(cur, (dict, list)):
    print(json.dumps(cur, ensure_ascii=False))
elif isinstance(cur, bool):
    # 与 Bash 习惯一致：True/False 以 Python 写法返回，断言用 [[ "$x" == "True" ]]
    print("True" if cur else "False")
else:
    print(str(cur))
' "$path"
}

# ---------- 断言 ----------
assert_http_ok() {
  local label="$1"
  local code; code=$(last_http_code)
  LAST_HTTP_CODE="$code"
  if [[ "$code" =~ ^2[0-9][0-9]$ ]]; then
    record_ok "$label (HTTP $code)"
  else
    record_fail "$label expected 2xx, got HTTP $code"
  fi
}

assert_http_eq() {
  local label="$1"; local expect="$2"
  local code; code=$(last_http_code)
  LAST_HTTP_CODE="$code"
  if [[ "$code" == "$expect" ]]; then
    record_ok "$label (HTTP $code)"
  else
    record_fail "$label expected HTTP $expect, got $code"
  fi
}

assert_eq() {
  local label="$1"; local actual="$2"; local expect="$3"
  if [[ "$actual" == "$expect" ]]; then
    record_ok "$label = $actual"
  else
    record_fail "$label expected '$expect', got '$actual'"
  fi
}

assert_neq_empty() {
  local label="$1"; local actual="$2"
  if [[ -n "$actual" && "$actual" != "null" ]]; then
    record_ok "$label is set ($actual)"
  else
    record_fail "$label expected non-empty, got '$actual'"
  fi
}

# ---------- 等待 ----------
# wait_until "label" timeout_seconds 'shell predicate'
#   predicate 退出码 0 视为成功
wait_until() {
  local label="$1"; local timeout="$2"; local pred="$3"
  local i=0
  while (( i < timeout )); do
    if eval "$pred" >/dev/null 2>&1; then
      record_ok "$label (after ${i}s)"
      return 0
    fi
    sleep 1
    i=$((i+1))
  done
  record_fail "$label timeout after ${timeout}s"
  return 1
}

# ---------- 端口/进程 ----------
free_port() {
  python3 - <<'PY'
import socket
s = socket.socket(socket.AF_INET, socket.SOCK_STREAM)
s.bind(("127.0.0.1", 0))
print(s.getsockname()[1])
s.close()
PY
}

require_cmd() {
  local c="$1"
  if ! command -v "$c" >/dev/null 2>&1; then
    fail "missing required command: $c"
    exit 2
  fi
}

# ---------- 通用预热 ----------
ping_server() {
  local code
  code=$(curl -s -o /dev/null -w "%{http_code}" "$SERVER_HTTP/health" 2>/dev/null || echo 000)
  if [[ "$code" == "200" ]]; then
    return 0
  fi
  return 1
}

# default_namespace_id —— 返回一个可直接用于"创建任务"的 namespace_id（int）。
#
# 背景：server 在 service.ConsoleTaskService.Create 强制要求 namespace_id > 0
# （除非 group_id 已设置）。脚本默认应当复用一个稳定的命名空间，避免每个用例
# 都自己创建一个 ns + 节点绑定。
#
# 行为：
#   1) 列出当前 namespaces；优先返回 name == 'qa-default' 的 id；
#   2) 若不存在，则创建 qa-default，并把当前所有 status=1 + online=true 的
#      节点（通过 first_online_node_id 之外的兜底列表）绑定进去；
#   3) 返回 ns id（纯数字）。失败时打印空字符串。
#
# 调用方法（在脚本里）：
#   ns_id="$(default_namespace_id)"
#   body=...{ "namespace_id": '"$ns_id"', ... }
#
# 缓存：第一次 hit 后写入 $TEST_TMP/.default_ns_id，后续直接读，避免反复列出。
default_namespace_id() {
  local cache="$TEST_TMP/.default_ns_id"
  if [[ -s "$cache" ]]; then
    cat "$cache"
    return 0
  fi
  local resp id
  resp=$(api GET "/api/v1/namespaces?page=1&size=50")
  id=$(printf '%s' "$resp" | python3 -c '
import sys, json
d = json.loads(sys.stdin.read() or "{}")
for n in d.get("list", []):
    if n.get("name") == "qa-default":
        print(n.get("id"))
        sys.exit(0)
sys.exit(1)
' 2>/dev/null || true)
  if [[ -z "${id:-}" ]]; then
    # 不存在则创建一个
    local create
    create=$(api POST "/api/v1/namespaces" '{"name":"qa-default","desc":"qa default namespace (auto created by _lib.sh)"}')
    id=$(printf '%s' "$create" | python3 -c '
import sys, json
d = json.loads(sys.stdin.read() or "{}")
print(d.get("id") or "")
' 2>/dev/null || true)
    # 把所有在线节点绑进去
    if [[ -n "${id:-}" ]]; then
      local nodes ids
      nodes=$(api GET "/api/v1/nodes?page=1&size=50&status=1")
      ids=$(printf '%s' "$nodes" | python3 -c '
import sys, json
d = json.loads(sys.stdin.read() or "{}")
xs = [str(n.get("id")) for n in d.get("list", []) if n.get("online")]
print(",".join(xs))
' 2>/dev/null || true)
      if [[ -n "${ids:-}" ]]; then
        api POST "/api/v1/namespaces/$id/nodes" "{\"node_ids\":[$ids]}" >/dev/null || true
      fi
    fi
  fi
  if [[ -n "${id:-}" ]]; then
    printf '%s' "$id" > "$cache"
    printf '%s' "$id"
    return 0
  fi
  return 1
}

# 找出第一个在线节点（status=1 且 online=true）；找不到则返回 1
first_online_node_id() {
  local resp
  resp=$(api GET "/api/v1/nodes?page=1&size=50&status=1")
  printf '%s' "$resp" | python3 -c '
import sys, json
d = json.loads(sys.stdin.read() or "{}")
for n in d.get("list", []):
    if n.get("online"):
        print(n.get("id"))
        sys.exit(0)
sys.exit(1)
'
}
