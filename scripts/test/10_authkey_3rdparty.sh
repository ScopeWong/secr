#!/usr/bin/env bash
# 10_authkey_3rdparty.sh —— Auth Key 管理 + 第三方调用（HTTP / gRPC）四态。
# 对应文档章节：10 Auth Key、第三方调用。
#
# 第三方调用统一目标接口选 `GET /api/v1/nodes`（轻量、只读、有数据校验意义）。
# 四态：未带认证 / 带 active key / key 被禁用 / key 被删除 → 期望分别为 401、200、401、401。
set -uo pipefail
HERE="$(cd "$(dirname "$0")" && pwd)"
# shellcheck source=./_lib.sh
source "$HERE/_lib.sh"

step "TC-AK-001 创建 Auth Key（scope=both）"
resp=$(api POST "/api/v1/auth_keys" '{"name":"qa-key-'"$$"'","scope":"both"}')
assert_http_ok "POST /api/v1/auth_keys"
KEY=$(json_get "$resp" key)
KID=$(json_get "$resp" id)
assert_neq_empty "auth_key.key（明文）" "$KEY"
assert_neq_empty "auth_key.id" "$KID"

step "TC-3RD-HTTP-001 不带认证 → 期望 401"
api_no_auth GET "/api/v1/nodes?page=1&size=1" >/dev/null
assert_http_eq "HTTP 第三方未认证" "401"

step "TC-3RD-HTTP-002 带 active key → 期望 200"
api_with_token "$KEY" GET "/api/v1/nodes?page=1&size=1" >/dev/null
assert_http_eq "HTTP 第三方 active key" "200"

step "TC-3RD-HTTP-003 key 被禁用 → 期望 401"
api POST "/api/v1/auth_keys/$KID/disable" >/dev/null
api_with_token "$KEY" GET "/api/v1/nodes?page=1&size=1" >/dev/null
assert_http_eq "HTTP 第三方 disabled key" "401"

step "TC-3RD-HTTP-004 启用回去再测，应再次 200"
api POST "/api/v1/auth_keys/$KID/enable" >/dev/null
api_with_token "$KEY" GET "/api/v1/nodes?page=1&size=1" >/dev/null
assert_http_eq "HTTP 第三方 re-enabled" "200"

step "TC-3RD-HTTP-005 key 被删除 → 期望 401"
api DELETE "/api/v1/auth_keys/$KID" >/dev/null
api_with_token "$KEY" GET "/api/v1/nodes?page=1&size=1" >/dev/null
assert_http_eq "HTTP 第三方 deleted key" "401"

step "TC-3RD-GRPC-001 .. 004（grpcurl 可选）"
if ! command -v grpcurl >/dev/null 2>&1; then
  warn "grpcurl 未安装，跳过 gRPC 用例。可执行：brew install grpcurl 或 go install github.com/fullstorydev/grpcurl/cmd/grpcurl@latest"
  exit_with_summary
fi

# 重新创建一把 key 给 grpc 用
resp=$(api POST "/api/v1/auth_keys" '{"name":"qa-grpc-key-'"$$"'","scope":"both"}')
KEY2=$(json_get "$resp" key); KID2=$(json_get "$resp" id)

# gRPC 服务对外服务名以 proto 推断；这里使用 reflection 列服务并选择 NodeService
reflect=$(grpcurl -plaintext "$SERVER_GRPC" list 2>/dev/null || true)
if ! echo "$reflect" | grep -q "secr.openapi.v1.NodeService"; then
  warn "grpc reflection 未启用或无 NodeService，跳过 gRPC 用例（reflect=${reflect}）"
  exit_with_summary
fi

# 不带认证：期望 Unauthenticated（exit code 非 0）
if grpcurl -plaintext -d '{"page":{"page":1,"size":1}}' "$SERVER_GRPC" \
   secr.openapi.v1.NodeService/List >/dev/null 2>&1; then
  record_fail "gRPC 未认证不应成功"
else
  record_ok "gRPC 未认证被拒"
fi

# active key
if grpcurl -plaintext -H "Authorization: Bearer $KEY2" \
   -d '{"page":{"page":1,"size":1}}' "$SERVER_GRPC" \
   secr.openapi.v1.NodeService/List >/dev/null 2>&1; then
  record_ok "gRPC active key 成功"
else
  record_fail "gRPC active key 应成功"
fi

# 禁用
api POST "/api/v1/auth_keys/$KID2/disable" >/dev/null
if grpcurl -plaintext -H "Authorization: Bearer $KEY2" \
   -d '{"page":{"page":1,"size":1}}' "$SERVER_GRPC" \
   secr.openapi.v1.NodeService/List >/dev/null 2>&1; then
  record_fail "gRPC disabled key 不应成功"
else
  record_ok "gRPC disabled key 被拒"
fi

# 删除
api DELETE "/api/v1/auth_keys/$KID2" >/dev/null
if grpcurl -plaintext -H "Authorization: Bearer $KEY2" \
   -d '{"page":{"page":1,"size":1}}' "$SERVER_GRPC" \
   secr.openapi.v1.NodeService/List >/dev/null 2>&1; then
  record_fail "gRPC deleted key 不应成功"
else
  record_ok "gRPC deleted key 被拒"
fi

exit_with_summary
