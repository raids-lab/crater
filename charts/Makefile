# Makefile for Crater Helm charts

.PHONY: help
help: ## Display this help message
	@awk 'BEGIN {FS = ":.*##"} /^[a-zA-Z_-]+:.*?##/ { printf "  %-20s %s\n", $$1, $$2 }' $(MAKEFILE_LIST)

.PHONY: pre-commit-check
pre-commit-check: lint test ## Run all chart checks against the working tree.

.PHONY: lint
lint: ## Validate chart versions and lint the chart.
	@bash hack/check-chart-version.sh
	helm lint crater/

.PHONY: test
test: ## Run version and RBAC tests, render templates, and test packaging.
	@bash hack/check-chart-version_test.sh
	@bash hack/test-leader-election-rbac.sh
	helm template crater crater/ --dry-run > /dev/null
	@set -eu; \
	package_dir=$$(mktemp -d); \
	trap 'rm -rf "$$package_dir"' EXIT; \
	helm package crater/ --destination "$$package_dir"
