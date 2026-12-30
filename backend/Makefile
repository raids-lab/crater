KUBECONFIG_PATH := $(if $(KUBECONFIG),$(KUBECONFIG),${PWD}/kubeconfig)
KUBECONFIG_FILES := $(subst :, ,$(KUBECONFIG_PATH))
MISSING_KUBECONFIG_FILES := $(filter-out $(wildcard $(KUBECONFIG_FILES)),$(KUBECONFIG_FILES))
CONFIG_FILE := ./etc/debug-config.yaml
GIN_MODE ?= debug
CACHE_DIR := $(PWD)/.cache
GOCACHE ?= $(CACHE_DIR)/go-build
GOLANGCI_LINT_CACHE ?= $(CACHE_DIR)/golangci-lint

export GOCACHE
export GOLANGCI_LINT_CACHE

load-dev-version = version_env="$$(bash ../hack/set-build-version.sh --local-env)" && eval "$$version_env"

# 颜色定义
RED := \033[31m
GREEN := \033[32m
YELLOW := \033[33m
BLUE := \033[34m
MAGENTA := \033[35m
CYAN := \033[36m
WHITE := \033[37m
RESET := \033[0m

ifneq ($(strip $(MISSING_KUBECONFIG_FILES)),)
$(warning KUBECONFIG file(s) not found: $(MISSING_KUBECONFIG_FILES))
$(warning Please ensure the kubeconfig file exists or set KUBECONFIG environment variable)
endif

# go-install-tool will 'go install' any package with custom target and name of binary, if it doesn't exist
# $1 - target path with name of binary
# $2 - package url which can be installed
# $3 - specific version of package
define go-install-tool
@[ -f "$(1)-$(3)" ] || { \
set -e; \
package=$(2)@$(3) ;\
echo "Downloading $${package}" ;\
rm -f $(1) || true ;\
GOBIN=$(LOCALBIN) go install $${package} ;\
mv $(1) $(1)-$(3) ;\
} ;\
ln -sf $(1)-$(3) $(1)
endef

##@ General

# The help target prints out all targets with their descriptions organized
# beneath their categories. The categories are represented by '##@' and the
# target descriptions by '##'. The awk commands is responsible for reading the
# entire set of makefiles included in this invocation, looking for lines of the
# file as xyz: ## something, and then pretty-format the target and help. Then,
# if there's a line with ##@ something, that gets pretty-printed as a category.
# More info on the usage of ANSI control characters for terminal formatting:
# https://en.wikipedia.org/wiki/ANSI_escape_code#SGR_parameters
# More info on the awk command:
# http://linuxcommand.org/lc3_adv_awk.php

.PHONY: help
help: ## Display this help.
	@awk 'BEGIN {FS = ":.*##"; printf "\nUsage:\n  make \033[36m<target>\033[0m\n"} /^[a-zA-Z_0-9-]+:.*?##/ { printf "  \033[36m%-18s\033[0m %s\n", $$1, $$2 } /^##@/ { printf "\n\033[1m%s\033[0m\n", substr($$0, 5) } ' $(MAKEFILE_LIST)

.PHONY: show-kubeconfig
show-kubeconfig: ## Display current KUBECONFIG path
	@echo "$(CYAN)KUBECONFIG environment variable:$(RESET) $(if $(KUBECONFIG),$(KUBECONFIG),$(YELLOW)Not set$(RESET))"
	@echo "$(CYAN)Using KUBECONFIG path:$(RESET) $(KUBECONFIG_PATH)"
	@printf '%s\n' "$(KUBECONFIG_PATH)" | tr ':' '\n' | while IFS= read -r path; do \
		if [ -f "$$path" ]; then \
			echo "$(GREEN)✅ KUBECONFIG file exists:$(RESET) $$path"; \
		else \
			echo "$(RED)❌ KUBECONFIG file does NOT exist:$(RESET) $$path"; \
		fi; \
	done
	@if command -v kubectl >/dev/null 2>&1; then \
		echo "$(CYAN)Current Kubernetes context:$(RESET) $$(KUBECONFIG="$(KUBECONFIG_PATH)" kubectl config current-context 2>/dev/null || echo "$(YELLOW)Unavailable$(RESET)")"; \
	else \
		echo "$(YELLOW)kubectl not found; cannot display current Kubernetes context$(RESET)"; \
	fi

.PHONY: prepare
prepare: ## Prepare development environment with updated configs
	@echo "$(BLUE)Preparing development environment...$(RESET)"
	@if [ ! -f .debug.env ]; then \
		echo "$(YELLOW)Creating .debug.env file...$(RESET)"; \
		echo 'CRATER_BE_PORT=:8088' > .debug.env; \
		echo '# Storage server (optional for local debug)' >> .debug.env; \
		echo '# CRATER_STORAGE_PORT=7320' >> .debug.env; \
		echo '# CRATER_STORAGE_ROOT=./storage-data' >> .debug.env; \
		echo "$(GREEN)✅ .debug.env created successfully!$(RESET)"; \
	else \
		echo "$(GREEN)✅ .debug.env already exists$(RESET)"; \
	fi

##@ Development

.PHONY: fmt
fmt:
	@echo "$(BLUE)Formatting code...$(RESET)"
	go fmt ./...

.PHONY: vet
vet: fmt ## Run go vet.
	@echo "$(BLUE)Running go vet...$(RESET)"
	go vet ./...

.PHONY: imports
imports: goimports ## Run goimports on all go files.
	@echo "$(BLUE)Running goimports...$(RESET)"
	$(GOIMPORTS) -w -local github.com/raids-lab/crater .

# if $(GOIMPORTS) -l -local github.com/raids-lab/crater .go, then error
.PHONY: import-check
import-check: goimports ## Check if goimports is needed.
	@echo "$(BLUE)Checking imports...$(RESET)"
	@if [ -n "$$($(GOIMPORTS) -l -local github.com/raids-lab/crater .)" ]; then \
		echo "$(RED)❌ goimports needs to be run, please run 'make imports'$(RESET)"; \
		exit 1; \
	else \
		echo "$(GREEN)✅ Imports are properly formatted$(RESET)"; \
	fi

.PHONY: lint
lint: lint-full lint-diff
	@echo "$(BLUE)Lint finished.$(RESET)"

# Allow cold CI dependency analysis to finish; callers may override this budget.
GOLANGCI_LINT_TIMEOUT ?= 10m

.PHONY: lint-full
lint-full: golangci-lint
	@echo "$(BLUE)Linting full codebase (ignore deprecated)...$(RESET)"
	$(GOLANGCI_LINT) run \
		-c .golangci-full.yml\
		--timeout $(GOLANGCI_LINT_TIMEOUT)

LINT_BASE_REF ?=

.PHONY: lint-diff
lint-diff: golangci-lint
	@base_ref="$$(bash hack/resolve-lint-base.sh $(if $(LINT_BASE_REF),--base "$(LINT_BASE_REF)"))" || exit 1; \
	echo "$(BLUE)Linting changed code against $$base_ref (ignore deprecated)...$(RESET)"; \
	$(GOLANGCI_LINT) run \
		-c .golangci-diff.yml \
		--new-from-rev="$$base_ref" \
		--timeout $(GOLANGCI_LINT_TIMEOUT)

.PHONY: curd
curd: ## Generate Gorm CURD code.
	@echo "$(MAGENTA)Generating CURD code...$(RESET)"
	go run cmd/gorm-gen/curd/generate.go
	@echo "$(GREEN)✅ CURD code generated successfully$(RESET)"

.PHONY: migrate
migrate: ## Migrate database.
	@echo "$(MAGENTA)Migrating database...$(RESET)"
	go run cmd/gorm-gen/models/migrate.go
	@echo "$(GREEN)✅ Database migration completed$(RESET)"

.PHONY: docs
docs: swaggo ## Generate docs docs.
	@echo "$(MAGENTA)Generating swagger docs...$(RESET)"
	$(SWAGGO) init -g cmd/crater/main.go -q --parseInternal --parseDependency
	@echo "$(GREEN)✅ Swagger docs generated$(RESET)"

.PHONY: run
run: prepare show-kubeconfig fmt docs imports ## Run a controller from your host.
	@echo "$(GREEN)🚀 Starting crater backend server...$(RESET)"
	@$(load-dev-version) && GIN_MODE="$(GIN_MODE)" KUBECONFIG="$(KUBECONFIG_PATH)" go run -ldflags="$$CRATER_BUILD_LDFLAGS" cmd/crater/main.go

BACKEND_TEST_ENV := GIN_MODE=debug CRATER_DEBUG_CONFIG_PATH="$(CURDIR)/etc/example-config.yaml"

.PHONY: test
test: test-go test-tensorboard-launcher test-manager-lifecycle test-cron-config ## Run all offline backend unit and regression tests (excludes optional Agent tests tagged with //go:build agent).

.PHONY: test-go
test-go: ## Run offline Go unit tests across backend packages (excludes optional Agent tests tagged with //go:build agent).
	$(BACKEND_TEST_ENV) CRATER_PHASE_TEST_DATABASE=sqlite \
		go test -gcflags="all=-N -l" -count=1 ./...
	$(BACKEND_TEST_ENV) go test -race -count=1 ./pkg/jobsession ./pkg/jobexec ./internal/service/vcjob ./internal/middleware

.PHONY: test-manager-lifecycle
test-manager-lifecycle: ## Verify manager/API shutdown and scheduled-task cancellation with the race detector.
	$(BACKEND_TEST_ENV) go test -gcflags="all=-N -l" -race -count=1 ./cmd/crater/helper ./pkg/cronjob \
		-run '^Test(StartManager|HTTP|ScheduledPatrolCancellation|CronManagerCancellation|CronStopBounds|CronSyncPreserves|CanceledPatrol)'

.PHONY: test-patrol-locks
test-patrol-locks: ## Test patrol execution locks against CRATER_TEST_POSTGRES_DSN, including paused and crashed workers.
	@test -n "$$CRATER_TEST_POSTGRES_DSN" || (echo "Set CRATER_TEST_POSTGRES_DSN to an isolated PostgreSQL test database" >&2; exit 1)
	$(BACKEND_TEST_ENV) go test -gcflags="all=-N -l" -race -count=1 ./pkg/cronjob -run '^Test(Patrol|ExecutionLock)'

.PHONY: test-cron-config
test-cron-config: ## Test periodic CronJob config reconciliation; set CRATER_TEST_POSTGRES_DSN for row-lock admission regressions.
	$(BACKEND_TEST_ENV) go test -gcflags="all=-N -l" -race -count=1 ./pkg/cronjob -run '^Test(CronReconcile|ScheduledTrigger|CronConfigPostgres)'

.PHONY: test-leader-election
test-leader-election: ## Run real Lease handoff tests in an isolated Kubernetes test Pod (requires CRATER_TEST_KUBECONFIG).
	bash hack/test-leader-election.sh

.PHONY: test-postgres
test-postgres: ## Run PostgreSQL 16 integration tests (requires CRATER_TEST_POSTGRES_DSN).
	@test -n "$$CRATER_TEST_POSTGRES_DSN" || (echo "Set CRATER_TEST_POSTGRES_DSN to an isolated PostgreSQL 16 test database" >&2; exit 1)
	$(MAKE) test-job-phases-postgres
	$(MAKE) test-cron-cleanup
	$(MAKE) test-patrol-locks
	$(MAKE) test-cron-config
	$(MAKE) test-dataset-postgres
	go test -count=1 ./cmd/gorm-gen/models -run 'TestJobClientInfo(Migration|Persistence)Postgres'

.PHONY: pre-commit-check
pre-commit-check: lint docs test test-image-build ## Run lint, docs, and unified offline backend tests.

.PHONY: test-image-build
test-image-build: ## Test image target isolation, submission recovery, and migration rollback offline.
	GIN_MODE=debug CRATER_DEBUG_CONFIG_PATH="$(CURDIR)/etc/example-config.yaml" \
		go test -race -count=1 ./dao/imagetarget ./internal/service/image ./internal/handler/image ./pkg/packer
	go test cmd/gorm-gen/models/migrate.go cmd/gorm-gen/models/migrate_test.go \
		-run '^TestImage(BuildRecovery|Target)MigrationAndRollback$$' -count=1

.PHONY: test-image-build-postgres
test-image-build-postgres: ## Verify cross-instance image submission reservations on PostgreSQL 16.
	@test -n "$$CRATER_TEST_POSTGRES_DSN" || (echo "Set CRATER_TEST_POSTGRES_DSN to an isolated PostgreSQL database" >&2; exit 1)
	GIN_MODE=debug CRATER_DEBUG_CONFIG_PATH="$(CURDIR)/etc/example-config.yaml" \
		go test -race -tags=postgres ./internal/service/image -run '^TestImage(Build|Target)Postgres' -count=1
	go test ./cmd/gorm-gen/models -run '^TestImage(BuildRecovery|Target)MigrationPostgres$$' -count=1

.PHONY: test-cron-cleanup
test-cron-cleanup: ## Test cleanup policies, including concurrency and execution history when CRATER_TEST_POSTGRES_DSN is set.
	GIN_MODE=debug CRATER_DEBUG_CONFIG_PATH="$(CURDIR)/etc/example-config.yaml" \
		go test -count=1 ./pkg/alert ./pkg/cleaner ./pkg/monitor ./pkg/cronjob ./internal/handler/operations \
		-run '^Test(Cleanup|GPUUsageWindow|KubernetesPrecondition|LowGPUAny|SavedCleanupPolicy)'

.PHONY: test-llm-config-audit
test-llm-config-audit: ## Test secret-free LLM audit metadata without database initialization.
	go test -tags=agent -race internal/handler/llm_config_audit.go internal/handler/llm_config_audit_test.go

AGENT_SERVICE_TEST_FILES := internal/service/agent_identity.go internal/service/agent_context.go \
		internal/service/agent_page_context.go internal/service/agent_form_capabilities.go internal/service/agent_page_context_test.go \
		internal/service/agent_image_reference.go internal/service/agent_form_feedback.go \
		internal/service/agent_conversation_service.go internal/service/agent_conversation_service_test.go \
		internal/service/agent_audit_service.go internal/service/agent_audit_service_test.go \
		internal/service/agent_tool_output_service.go internal/service/agent_tool_output_service_test.go \
		internal/service/agent_action_service.go internal/service/agent_action_service_test.go \
		internal/service/agent_job_submission.go internal/service/agent_job_submission_test.go \
		internal/service/agent_platform_read_service.go internal/service/agent_platform_read_service_test.go \
		internal/service/agent_node_resources.go \
		internal/service/agent_job_diagnostic_service.go internal/service/agent_job_diagnostic_service_test.go

.PHONY: test-agent-tools
test-agent-tools: ## Test Agent services without loading cluster configuration.
	go test -tags=agent $(AGENT_SERVICE_TEST_FILES)
	go test -tags=agent ./internal/service -run '^TestAgent(ResourceMetrics|JobTrend)'
	go test ./pkg/jobevents
	go test ./pkg/monitor -run '^Test(JobMetricTrends|NodeNetworkTrend)'
	go test -tags=agent cmd/gorm-gen/models/migrate.go cmd/gorm-gen/models/migrate_agent_test.go -run '^TestAgentRunActionMigrationAndRollback$$'

.PHONY: test-agent-job-submission
test-agent-job-submission: ## Exercise Agent confirmation through the regular create handlers.
	GIN_MODE=debug CRATER_DEBUG_CONFIG_PATH="$(CURDIR)/etc/example-config.yaml" \
		go test -tags=agent -gcflags="all=-N -l" ./internal/handler/vcjob -run '^TestAgentConfirmationThroughCreateHandler$$' -count=1

.PHONY: test-agent-audit-postgres
test-agent-audit-postgres: ## Test Agent audit snapshots and form retries against an isolated PostgreSQL database.
	@test -n "$$CRATER_TEST_POSTGRES_DSN" || (echo "Set CRATER_TEST_POSTGRES_DSN to an isolated PostgreSQL test database" >&2; exit 1)
	go test -tags=agent -count=1 -v -run '^Test(AdminAgentAuditPostgres|AgentClonePostgres)' \
		$(AGENT_SERVICE_TEST_FILES) internal/service/agent_audit_postgres_test.go

.PHONY: test-tensorboard-launcher
test-tensorboard-launcher: ## Test the embedded launcher with Python 3 (standard library only).
	python3 -B -m unittest discover -s internal/service/tensorboard -p 'launcher_test.py' -v

.PHONY: compatibility-test
compatibility-test: ## Verify published and current CLI binaries with isolated handler fixtures.
	@test -n "$(OLD_CLI_BIN)" -a -n "$(NEW_CLI_BIN)" || (echo "OLD_CLI_BIN and NEW_CLI_BIN are required" >&2; exit 1)
	OLD_CLI_BIN="$(OLD_CLI_BIN)" NEW_CLI_BIN="$(NEW_CLI_BIN)" go test -tags=cli_compatibility ./internal/handler/image -run '^Test(ReleasedCLICompatibility|SupportedLegacyCLIListResponses)$$' -count=1 -v

##@ Build

.PHONY: build
build: fmt lint docs ## Build manager binary.
	@echo "$(YELLOW)🔨 Building controller binary...$(RESET)"
	@$(load-dev-version) && go build -ldflags="-w -s $$CRATER_BUILD_LDFLAGS" -o bin/controller cmd/crater/main.go
	@echo "$(GREEN)✅ Controller binary built successfully: bin/controller$(RESET)"

.PHONY: build-migrate
build-migrate: fmt lint ## Build migration binary.
	@echo "$(YELLOW)🔨 Building migration binary...$(RESET)"
	CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -o bin/migrate cmd/gorm-gen/models/migrate.go
	@echo "$(GREEN)✅ Migration binary built successfully: bin/migrate$(RESET)"

.PHONY: build-model-metadata-refresh
build-model-metadata-refresh: fmt lint ## Build model metadata refresh binary.
	@echo "$(YELLOW)Building model metadata refresh binary...$(RESET)"
	CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -o bin/model-metadata-refresh cmd/model-metadata-refresh/main.go
	@echo "$(GREEN)Model metadata refresh binary built successfully: bin/model-metadata-refresh$(RESET)"

##@ Development Tools

## Location to install tools to
LOCALBIN ?= $(PWD)/bin
$(LOCALBIN):
	mkdir -p $(LOCALBIN) $(GOCACHE) $(GOLANGCI_LINT_CACHE)

## Tool Binaries
GOLANGCI_LINT ?= $(LOCALBIN)/golangci-lint
GOIMPORTS ?= $(LOCALBIN)/goimports
SWAGGO ?= $(LOCALBIN)/swag
HACK_DIR ?= $(PWD)/hack

## Tool Versions
GOLANGCI_LINT_VERSION ?= v2.6.2
SWAGGO_VERSION ?= v1.16.6
GOIMPORTS_VERSION ?= v0.28.0

.PHONY: golangci-lint
golangci-lint: $(GOLANGCI_LINT) ## Install golangci-lint
$(GOLANGCI_LINT): $(LOCALBIN)
	$(call go-install-tool,$(GOLANGCI_LINT),github.com/golangci/golangci-lint/v2/cmd/golangci-lint,$(GOLANGCI_LINT_VERSION))

.PHONY: goimports
goimports: $(GOIMPORTS) ## Install goimports
$(GOIMPORTS): $(LOCALBIN)
	$(call go-install-tool,$(GOIMPORTS),golang.org/x/tools/cmd/goimports,$(GOIMPORTS_VERSION))

.PHONY: swaggo
swaggo: $(SWAGGO) ## Install swaggo
$(SWAGGO): $(LOCALBIN)
	$(call go-install-tool,$(SWAGGO),github.com/swaggo/swag/cmd/swag,$(SWAGGO_VERSION))

.PHONY: run-storage
run-storage: prepare fmt imports ## Run storage server from backend module.
	@echo "$(GREEN)Starting crater storage server...$(RESET)"
	@$(load-dev-version) && GIN_MODE="$(GIN_MODE)" go run -ldflags="$$CRATER_BUILD_LDFLAGS" cmd/storage-server/main.go

.PHONY: build-storage
build-storage: fmt lint ## Build storage server binary.
	@echo "$(YELLOW)Building storage server binary...$(RESET)"
	@$(load-dev-version) && go build -ldflags="-w -s $$CRATER_BUILD_LDFLAGS" -o bin/storage-server cmd/storage-server/main.go
	@$(load-dev-version) && go build -ldflags="-w -s $$CRATER_BUILD_LDFLAGS" -o bin/model-dataset-governance cmd/model-dataset-governance/main.go
	@echo "$(GREEN)Storage server binary built successfully: bin/storage-server$(RESET)"

.PHONY: test-dataset-postgres
test-dataset-postgres: ## Execute dataset list and reclaim-protected update regressions on an isolated PostgreSQL 16 database.
	@test -n "$(CRATER_TEST_POSTGRES_DSN)" || (echo "CRATER_TEST_POSTGRES_DSN is required" >&2; exit 1)
	GIN_MODE=debug CRATER_DEBUG_CONFIG_PATH="$(PWD)/etc/example-config.yaml" go test ./internal/service/dataset -count=1 -v
	GIN_MODE=debug CRATER_DEBUG_CONFIG_PATH="$(PWD)/etc/example-config.yaml" go test ./internal/handler -run '^TestUpdateDatasetWithReclaim$$' -count=1 -v

.PHONY: test-job-phases-postgres
test-job-phases-postgres: ## Execute the shared phase assertions and Overview SQL on isolated PostgreSQL 16.
	@test -n "$$CRATER_TEST_POSTGRES_DSN" || (echo "Set CRATER_TEST_POSTGRES_DSN to an isolated PostgreSQL 16 test database" >&2; exit 1)
	cd internal/handler/vcjob && CRATER_PHASE_TEST_DATABASE=postgres go test -tags=postgres list.go phase.go phase_test.go phase_postgres_test.go -count=1 -v

.PHONY: test-job-phases-postgres-performance
test-job-phases-postgres-performance: ## Record real query plans on 10k, 100k and 1m synthetic jobs.
	@test -n "$$CRATER_TEST_POSTGRES_DSN" || (echo "Set CRATER_TEST_POSTGRES_DSN to an isolated PostgreSQL 16 test database" >&2; exit 1)
	cd internal/handler/vcjob && CRATER_PHASE_TEST_DATABASE=postgres go test -tags=postgres list.go phase.go phase_test.go phase_postgres_performance_test.go -run '^TestJobPhasePostgresPerformance$$' -count=1 -v

.PHONY: check-image-targets
check-image-targets: ## Inspect historical image duplicates and build/import overlaps without writing data.
	@go run ./cmd/image-target-check
