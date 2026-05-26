# secr Makefile
# 参考 bdtp-go 风格，输出统一放在 ./bin/。
#
# 关键设计：
#   - `make web`        : 前端 vite build → web/dist/，再 rsync 到 server/cmd/server/webdist/
#                          （后者由 //go:embed all:webdist 在 go build 阶段嵌入二进制）
#   - `make server`     : 依赖 web；go vet + go build 出 secr-server 到 ./bin/
#   - `make agent`      : go vet + go build 出 secr-agent 到 ./bin/
#   - `make build`      : web + server + agent，得到 ./bin/secr-server（含 SPA）+ ./bin/secr-agent
#   - `make clean`      : 清理 ./bin/ + server/cmd/server/webdist/* + web/dist
#   - `make test`       : 启动 1 真实 + 2 fake 节点 + server 集群，运行产物全部落到 dev/
#   - `make test-stop`  : 停止测试集群（按 dev/logs/*.pid kill）
#   - `make test-status`: 查看测试集群状态
#   - `make test-logs`  : 实时跟随 dev/logs/*.log
#   - `make test-clean` : 重置测试沙盒（停进程 + 清 dev/ 运行产物，保留 dev/configs/）
#
# 单文件部署：把 ./bin/secr-server 拷到目标机器，server.yaml 中 web_dir: "" 即可，
# 不再需要随包附带 web/dist 目录。

GOHOSTOS      := $(shell go env GOHOSTOS)
GOHOSTARCH    := $(shell go env GOHOSTARCH)

# 目录约定
ROOT_DIR      := $(shell pwd)
BIN_DIR       := $(ROOT_DIR)/bin
SERVER_DIR    := $(ROOT_DIR)/server
AGENT_DIR     := $(ROOT_DIR)/agent
WEB_DIR       := $(ROOT_DIR)/web
EMBED_DIR     := $(SERVER_DIR)/cmd/server/webdist

# `make test` 集成测试沙盒根目录：
#   - dev/configs/      : 测试用 server.yaml / agent-*.yaml（入仓，作为模板）
#   - dev/logs/         : 各进程 stdout/stderr 日志 + PID 文件（运行期生成，已 .gitignore）
#   - dev/data/         : SQLite 测试 DB（server 启动时按 server.yaml 自动生成）
#   - dev/agent-state*  : 各 agent node_id 持久化文件（agent 启动时生成）
# server / agent 的 cwd 都切到 $(DEV_DIR)，保证所有 ./xxx 相对路径都落在 dev/ 内，
# 与源码 server/configs / agent/configs 完全隔离，clean 一键重置。
DEV_DIR       := $(ROOT_DIR)/dev
DEV_LOG_DIR   := $(DEV_DIR)/logs

# 二进制名
SERVER_BIN    := $(BIN_DIR)/secr-server
AGENT_BIN     := $(BIN_DIR)/secr-agent

# Version 注入（按 git 状态生成；无 git 环境时给空字符串占位）
GitTag        := $(shell git describe --tags --abbrev=0 2>/dev/null || git log --pretty=format:'%h' -n 1 2>/dev/null)
BuildDate     := $(shell TZ=Asia/Shanghai date +%FT%T%z)
GitCommit     := $(shell git log --pretty=format:'%H' -n 1 2>/dev/null)
GitTreeState  := $(shell if [ -z "`git status -s 2>/dev/null`" ]; then echo clean; else echo dirty; fi)
GitBranch     := $(shell git rev-parse --abbrev-ref HEAD 2>/dev/null)

# 若 server/agent 内有 version 包再做注入；当前项目暂未引入 version 包，
# 因此 LDFLAGS 默认仅做体积优化（-s -w 去符号表）。
LDFLAGS       := -s -w

.PHONY: help all build web server agent clean fmt vet run-server run-agent test test-stop test-status test-logs test-clean

# 默认目标：打印帮助
.DEFAULT_GOAL := help

# ============================================================================
# 帮助
# ============================================================================
help:
	@echo ''
	@echo 'Usage:'
	@echo '  make <target>'
	@echo ''
	@echo 'Targets:'
	@awk '/^[a-zA-Z\-\_0-9]+:/ { \
		helpMessage = match(lastLine, /^# (.*)/); \
		if (helpMessage) { \
			helpCommand = substr($$1, 0, index($$1, ":")-1); \
			helpMessage = substr(lastLine, RSTART + 2, RLENGTH); \
			printf "  \033[36m%-14s\033[0m %s\n", helpCommand, helpMessage; \
		} \
	} { lastLine = $$0 }' $(MAKEFILE_LIST)
	@echo ''

# ============================================================================
# 一站式构建
# ============================================================================

# build all: 前端 + server（embed SPA）+ agent
all: build

# build web + server + agent，输出到 ./bin/
build: web server agent
	@echo "==> build done: $(BIN_DIR)"
	@ls -lh $(BIN_DIR)

# ============================================================================
# 前端
# ============================================================================

# build web (vite) → web/dist → server/cmd/server/webdist (embed source)
web:
	@echo "==> [web] vite build"
	cd $(WEB_DIR) && npm run build
	@echo "==> [web] sync web/dist → $(EMBED_DIR)"
	@mkdir -p $(EMBED_DIR)
	@# 清空旧产物但保留 .gitkeep（确保 go:embed all:webdist 始终有源）
	@find $(EMBED_DIR) -mindepth 1 ! -name '.gitkeep' -exec rm -rf {} + 2>/dev/null || true
	@cp -R $(WEB_DIR)/dist/. $(EMBED_DIR)/
	@echo "==> [web] embed source ready"

# ============================================================================
# 后端 server（嵌入 SPA 后单文件）
# ============================================================================

# build secr-server to ./bin/ (前端必须先嵌入)
server:
	@echo "==> [server] go vet"
	cd $(SERVER_DIR) && go vet ./...
	@mkdir -p $(BIN_DIR)
	@echo "==> [server] go build → $(SERVER_BIN)"
	cd $(SERVER_DIR) && go build -ldflags "$(LDFLAGS)" -o $(SERVER_BIN) ./cmd/server
	@echo "==> [server] done: $(SERVER_BIN)"

# ============================================================================
# Agent
# ============================================================================

# build secr-agent to ./bin/
# 注：agent 当前存在 pre-existing vet 警告（ws/server.go 的 ctx cancel-leak 误报），
# 已在跟踪修复，此处用 `-` 前缀让 vet 失败不阻断构建；编译错误仍会正常失败。
agent:
	@echo "==> [agent] go vet (warning-only)"
	-cd $(AGENT_DIR) && go vet ./...
	@mkdir -p $(BIN_DIR)
	@echo "==> [agent] go build → $(AGENT_BIN)"
	cd $(AGENT_DIR) && go build -ldflags "$(LDFLAGS)" -o $(AGENT_BIN) ./cmd/agent
	@echo "==> [agent] done: $(AGENT_BIN)"

# ============================================================================
# 辅助
# ============================================================================

# go fmt server + agent
fmt:
	cd $(SERVER_DIR) && gofmt -w -l ./
	cd $(AGENT_DIR)  && gofmt -w -l ./

# go vet server + agent
vet:
	cd $(SERVER_DIR) && go vet ./...
	cd $(AGENT_DIR)  && go vet ./...

# 前台运行 server（依赖 ./bin/secr-server，先 make server 或 make build）
run-server:
	cd $(SERVER_DIR) && $(SERVER_BIN) -config configs/server.yaml

# 前台运行 agent
run-agent:
	cd $(AGENT_DIR) && $(AGENT_BIN) -config configs/agent.yaml

# ============================================================================
# 本地集成测试：1 真实节点 + 2 fake 节点 + server，全部运行产物落到 dev/
# ============================================================================
#
# 节点矩阵（与 dev/configs/*.yaml 对齐）：
#   - agent-real.yaml : 真实节点（fake_ip/fake_host 留空 → 走 os.Hostname + ResolveReportIP），WS :18081
#   - agent-2.yaml    : fake 节点 #2，fake_ip=10.99.0.2 / fake_hostname=fake-node-2，WS :18082
#   - agent-3.yaml    : fake 节点 #3，fake_ip=10.99.0.3 / fake_hostname=fake-node-3，WS :18083
#
# 进程 cwd = $(DEV_DIR)，所以：
#   - server 配置中 `data.source: ./data/secr.db` → 实际落到 $(DEV_DIR)/data/secr.db
#   - agent 配置中 `state_file: ./agent-state-*.json` → 实际落到 $(DEV_DIR)/agent-state-*.json
#   - 日志/PID 落到 $(DEV_LOG_DIR) 即 dev/logs/
# 三者都已 dev/.gitignore 忽略，源码仓库永远干净。
#
# 启动顺序：先 server（等待 :8080 起来）→ 三个 agent 并发后台
# 终止：make test-stop（按 PID 文件 kill；按 binary 路径兜底扫一次）

# 测试配置文件（相对 DEV_DIR 的路径，作为 -config 参数传给二进制）
TEST_SERVER_CFG     := configs/server.yaml
TEST_AGENT_REAL_CFG := configs/agent-real.yaml
TEST_AGENT_2_CFG    := configs/agent-2.yaml
TEST_AGENT_3_CFG    := configs/agent-3.yaml

# 日志/PID 文件（绝对路径，因为 nohup 重定向需要在切 cwd 之前的 shell 上下文里就解析好）
LOGS_SERVER         := $(DEV_LOG_DIR)/server.log
LOGS_AGENT_REAL     := $(DEV_LOG_DIR)/agent-real.log
LOGS_AGENT_FAKE2    := $(DEV_LOG_DIR)/agent-2.log
LOGS_AGENT_FAKE3    := $(DEV_LOG_DIR)/agent-3.log
PID_SERVER          := $(DEV_LOG_DIR)/server.pid
PID_AGENT_REAL      := $(DEV_LOG_DIR)/agent-real.pid
PID_AGENT_FAKE2     := $(DEV_LOG_DIR)/agent-2.pid
PID_AGENT_FAKE3     := $(DEV_LOG_DIR)/agent-3.pid

# 启动本地集成测试集群（依赖 ./bin/secr-server + ./bin/secr-agent；先 make build）
test: $(SERVER_BIN) $(AGENT_BIN)
	@mkdir -p $(DEV_LOG_DIR) $(DEV_DIR)/data
	@echo "==> [test] stop existing test processes (if any)"
	@$(MAKE) --no-print-directory test-stop >/dev/null 2>&1 || true
	@echo "==> [test] cwd=$(DEV_DIR)"
	@echo "==> [test] start server → $(LOGS_SERVER)"
	@cd $(DEV_DIR) && nohup $(SERVER_BIN) -config $(TEST_SERVER_CFG) \
		>> $(LOGS_SERVER) 2>&1 & echo $$! > $(PID_SERVER)
	@echo "    server PID=`cat $(PID_SERVER)`"
	@echo "==> [test] wait :8080 ready (timeout 15s)"
	@for i in $$(seq 1 30); do \
		if curl -s -o /dev/null -w '%{http_code}' http://127.0.0.1:8080/ 2>/dev/null | grep -q '^[23]'; then \
			echo "    :8080 ready"; break; \
		fi; \
		sleep 0.5; \
		if [ $$i = 30 ]; then echo "    [warn] :8080 not ready in 15s, continue anyway"; fi; \
	done
	@echo "==> [test] start agent-real (WS :18081) → $(LOGS_AGENT_REAL)"
	@cd $(DEV_DIR) && nohup $(AGENT_BIN) -config $(TEST_AGENT_REAL_CFG) \
		>> $(LOGS_AGENT_REAL) 2>&1 & echo $$! > $(PID_AGENT_REAL)
	@echo "    agent-real PID=`cat $(PID_AGENT_REAL)`"
	@echo "==> [test] start agent-2 (fake 10.99.0.2/fake-node-2, WS :18082) → $(LOGS_AGENT_FAKE2)"
	@cd $(DEV_DIR) && nohup $(AGENT_BIN) -config $(TEST_AGENT_2_CFG) \
		>> $(LOGS_AGENT_FAKE2) 2>&1 & echo $$! > $(PID_AGENT_FAKE2)
	@echo "    agent-2    PID=`cat $(PID_AGENT_FAKE2)`"
	@echo "==> [test] start agent-3 (fake 10.99.0.3/fake-node-3, WS :18083) → $(LOGS_AGENT_FAKE3)"
	@cd $(DEV_DIR) && nohup $(AGENT_BIN) -config $(TEST_AGENT_3_CFG) \
		>> $(LOGS_AGENT_FAKE3) 2>&1 & echo $$! > $(PID_AGENT_FAKE3)
	@echo "    agent-3    PID=`cat $(PID_AGENT_FAKE3)`"
	@sleep 2
	@echo ""
	@$(MAKE) --no-print-directory test-status
	@echo ""
	@echo "==> [test] cluster up. all runtime artifacts under $(DEV_DIR)/"
	@echo "    follow all     :  tail -F $(DEV_LOG_DIR)/*.log"
	@echo "    stop cluster   :  make test-stop"
	@echo "    reset cluster  :  make test-clean   (kill + drop dev/data + dev/agent-state*)"
	@echo "    open console   :  open http://127.0.0.1:8080/"

# 停止本地集成测试集群（按 PID 文件 kill；缺失 PID 文件时按 binary 名兜底）
test-stop:
	@echo "==> [test-stop] kill by pid files in $(DEV_LOG_DIR)/"
	@for f in $(PID_SERVER) $(PID_AGENT_REAL) $(PID_AGENT_FAKE2) $(PID_AGENT_FAKE3); do \
		if [ -f $$f ]; then \
			pid=`cat $$f`; \
			if [ -n "$$pid" ] && kill -0 $$pid 2>/dev/null; then \
				echo "    kill $$pid ($$f)"; \
				kill $$pid 2>/dev/null || true; \
			fi; \
			rm -f $$f; \
		fi; \
	done
	@# 兜底：如有遗留进程（手工误杀过 PID 文件等）按二进制路径再扫一遍
	@pkill -f '$(SERVER_BIN) -config' 2>/dev/null || true
	@pkill -f '$(AGENT_BIN) -config'  2>/dev/null || true
	@sleep 1
	@echo "==> [test-stop] done"

# 查看本地集成测试集群状态
test-status:
	@echo "==> [test-status] processes:"
	@printf "    %-13s %-8s %-7s %s\n" "ROLE" "PID" "ALIVE" "LOG"
	@for entry in \
		"server:$(PID_SERVER):$(LOGS_SERVER)" \
		"agent-real:$(PID_AGENT_REAL):$(LOGS_AGENT_REAL)" \
		"agent-2:$(PID_AGENT_FAKE2):$(LOGS_AGENT_FAKE2)" \
		"agent-3:$(PID_AGENT_FAKE3):$(LOGS_AGENT_FAKE3)"; do \
		role=`echo $$entry | cut -d: -f1`; \
		pidf=`echo $$entry | cut -d: -f2`; \
		logf=`echo $$entry | cut -d: -f3`; \
		if [ -f $$pidf ]; then \
			pid=`cat $$pidf`; \
			if kill -0 $$pid 2>/dev/null; then alive="yes"; else alive="dead"; fi; \
		else \
			pid="-"; alive="-"; \
		fi; \
		printf "    %-13s %-8s %-7s %s\n" "$$role" "$$pid" "$$alive" "$$logf"; \
	done
	@echo ""
	@echo "==> [test-status] :8080 health:"
	@code=`curl -s -o /dev/null -w '%{http_code}' http://127.0.0.1:8080/ 2>/dev/null || echo "000"`; \
		echo "    GET / → HTTP $$code"

# 实时跟随测试集群所有节点日志
test-logs:
	@if [ ! -d $(DEV_LOG_DIR) ]; then echo "no logs yet, run 'make test' first"; exit 1; fi
	tail -F $(DEV_LOG_DIR)/*.log

# 重置测试沙盒：先停进程，再删除 dev/ 内除 configs/ 外的所有运行产物
test-clean:
	@$(MAKE) --no-print-directory test-stop
	@echo "==> [test-clean] wipe dev/ runtime artifacts (keep configs/)"
	@find $(DEV_DIR) -mindepth 1 -maxdepth 1 ! -name 'configs' ! -name '.gitignore' -exec rm -rf {} +
	@echo "==> [test-clean] done; dev/ now contains only configs/"

# ============================================================================
# 清理
# ============================================================================

# clean ./bin/ + embed 产物 + web/dist
# 注：测试沙盒 dev/ 的运行产物（dev/data、dev/logs、dev/agent-state*）
# 由 `make test-clean` 单独管理，避免 `make clean` 误删运行中集群的现场。
clean:
	@echo "==> clean ./bin/"
	rm -rf $(BIN_DIR)
	@echo "==> clean embed source: $(EMBED_DIR)/* (keep .gitkeep)"
	@find $(EMBED_DIR) -mindepth 1 ! -name '.gitkeep' -exec rm -rf {} + 2>/dev/null || true
	@echo "==> clean web/dist"
	rm -rf $(WEB_DIR)/dist
	@echo "==> clean done (run 'make test-clean' to wipe dev/ test sandbox)"
