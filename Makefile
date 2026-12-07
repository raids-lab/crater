# Makefile for Crater Monorepo

# 颜色定义
RED := \033[31m
GREEN := \033[32m
YELLOW := \033[33m
BLUE := \033[34m
MAGENTA := \033[35m
CYAN := \033[36m
WHITE := \033[37m
RESET := \033[0m

.PHONY: help
help: ## Display this help message
	@echo "$(CYAN)🌋 Crater Monorepo Commands$(RESET)"
	@echo ""
	@awk 'BEGIN {FS = ":.*##"; category = ""} \
		/^## / { category = substr($$0, 4); printf "\n$(BLUE)%s$(RESET)\n", category; next } \
		/^[a-zA-Z_-]+:.*?##/ { printf "  $(GREEN)%-20s$(RESET) %s\n", $$1, $$2 }' $(MAKEFILE_LIST)

##@ Git Hooks

## Location to install git hooks to
GIT_HOOKS_DIR ?= $(shell git rev-parse --git-path hooks 2>/dev/null || echo ".git/hooks")
$(GIT_HOOKS_DIR):
	@echo "$(BLUE)Creating git hooks directory...$(RESET)"
	@mkdir -p $(GIT_HOOKS_DIR)

.PHONY: install-hooks
install-hooks: $(GIT_HOOKS_DIR)/pre-commit ## Install git hooks from .githook directory.
$(GIT_HOOKS_DIR)/pre-commit: $(GIT_HOOKS_DIR) .githook/pre-commit
	@echo "$(BLUE)Installing git pre-commit hook...$(RESET)"
	@cp .githook/pre-commit $(GIT_HOOKS_DIR)/pre-commit
	@chmod +x $(GIT_HOOKS_DIR)/pre-commit
	@echo "$(GREEN)✅ Git pre-commit hook installed successfully!$(RESET)"

.PHONY: pre-commit-check
pre-commit-check: install-hooks ## Run the installed pre-commit hook.
	@echo "$(BLUE)Running pre-commit hook...$(RESET)"
	@$(GIT_HOOKS_DIR)/pre-commit

##@ Configuration Management

.PHONY: config-link
config-link: ## Create symlinks for configuration files (usage: make config-link CONFIG_DIR=~/develop/crater/config)
	@bash hack/config.sh link $(CONFIG_DIR)

.PHONY: config-status
config-status: ## Show status of configuration files
	@bash hack/config.sh status

.PHONY: config-unlink
config-unlink: ## Remove configuration symlinks (only symlinks, not regular files)
	@bash hack/config.sh unlink

.PHONY: config-restore
config-restore: ## Restore configuration files from .bak backups
	@bash hack/config.sh restore

##@ Crater-Agent local deployment

.PHONY: agent-local-up
agent-local-up: ## Run production-style containers against the configured external cluster.
	@bash hack/local/crater-agent-up.sh

.PHONY: agent-local-smoke
agent-local-smoke: ## Verify the production-style local Agent stack.
	@bash hack/local/crater-agent-smoke.sh

.PHONY: agent-local-down
agent-local-down: ## Stop the production-style local Agent stack.
	@bash hack/local/crater-agent-down.sh

.PHONY: agent-kind-up
agent-kind-up: ## Build and deploy Crater with Crater-Agent to a local Kind cluster.
	@bash hack/kind/crater-agent-up.sh

.PHONY: agent-kind-smoke
agent-kind-smoke: ## Verify the local Crater-Agent deployment.
	@bash hack/kind/crater-agent-smoke.sh

.PHONY: agent-kind-down
agent-kind-down: ## Delete the local Crater-Agent Kind cluster.
	@bash hack/kind/crater-agent-down.sh

# 默认目标
.DEFAULT_GOAL := help

.PHONY: sync-agent-form-capabilities
sync-agent-form-capabilities: ## Copy the Agent form contract into the frontend and backend build contexts.
	cp crater-agent/src/form-capabilities.json frontend/src/components/agent/form-capabilities.json
	cp crater-agent/src/form-capabilities.json backend/internal/service/agent_form_capabilities.json
