.PHONY: test test-unit test-integration test-e2e test-e2e-integration
.PHONY: profile profile-heap profile-allocs profile-goroutine profile-vars profile-cpu

SOCKET ?= $(HOME)/.agentflow/agentflowd.sock
OUT    ?= ./profiles/$(shell date +%Y%m%d-%H%M%S)
HOST   := http://localhost
CURL   := curl --silent --show-error --max-time 60 --unix-socket $(SOCKET) $(HOST)

test:
	go test ./...

test-unit:
	go test ./internal/... ./cmd/...

test-integration:
	go test ./tests/integration/...

test-e2e:
	go test -tags=e2e -v -count=1 -timeout=10m ./tests/e2e/...

test-e2e-integration:
	go test -tags="e2e integration" -v -count=1 -timeout=10m ./tests/e2e/...

# Profile dump targets. The daemon must be started with
# AGENTFLOWD_DEBUG=1 for the /debug/pprof routes to be mounted.
# These targets only export data; analysis is left to the user.
#
# Examples:
#   make profile-heap SOCKET=/tmp/agentflowd.sock OUT=./run1
#   make profile OUT=./baseline
#   OUT=./after make profile

profile:
	@mkdir -p $(OUT)
	@$(CURL)/debug/pprof/heap              -o $(OUT)/heap.pprof
	@$(CURL)/debug/pprof/allocs            -o $(OUT)/allocs.pprof
	@$(CURL)/debug/pprof/goroutine?debug=2 -o $(OUT)/goroutine.txt
	@$(CURL)/debug/vars                    -o $(OUT)/memstats.json
	@echo "profiles written to $(OUT)"

profile-heap:
	@mkdir -p $(OUT)
	@$(CURL)/debug/pprof/heap -o $(OUT)/heap.pprof
	@echo "heap     -> $(OUT)/heap.pprof"

profile-allocs:
	@mkdir -p $(OUT)
	@$(CURL)/debug/pprof/allocs -o $(OUT)/allocs.pprof
	@echo "allocs   -> $(OUT)/allocs.pprof"

profile-goroutine:
	@mkdir -p $(OUT)
	@$(CURL)/debug/pprof/goroutine?debug=2 -o $(OUT)/goroutine.txt
	@echo "goroutine -> $(OUT)/goroutine.txt"

profile-vars:
	@mkdir -p $(OUT)
	@$(CURL)/debug/vars -o $(OUT)/memstats.json
	@echo "vars     -> $(OUT)/memstats.json"

profile-cpu:
	@mkdir -p $(OUT)
	@echo "sampling cpu for 30s..."
	@$(CURL)/debug/pprof/profile -o $(OUT)/cpu.pprof
	@echo "cpu      -> $(OUT)/cpu.pprof"
