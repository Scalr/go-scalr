.PHONY: build generate test lint fmt install-hooks install-tools

SPEC_PATH ?= ../../fatmouse/taco/openapi/openapi-public.yml
# During development we expect the `fatmouse` and `go-scalr` repositories to be next to each other.
# Override SPEC_PATH to use another spec location: `SPEC_PATH=~/work/openapi-public.yml make generate`.
# Used only when running generate locally — CI uses the committed openapi-public.yml.

GOLANGCI_LINT_VERSION := v2.15.0

# The generator is a separate module (gen/), so its dependencies stay out of the client module.
GEN := go -C gen

build: ## Build the generator
	@echo "Building generator..."
	@$(GEN) build -o ../bin/scalr-gen ./cmd/scalr-gen
	@echo "✓ Built bin/scalr-gen"

# The spec at SPEC_PATH replaces openapi-public.yml only once the client generated from it compiles.
generate: build ## Generate public API client from OpenAPI spec
	@set -e; \
	spec=openapi-public.yml; \
	if [ -f "$(SPEC_PATH)" ]; then spec="$(SPEC_PATH)"; fi; \
	bin/scalr-gen --spec="$$spec" --package=scalr; \
	$(GEN) generate ./internal/gentest; \
	go build ./...; \
	$(GEN) build ./internal/gentest/...; \
	echo "✓ Generated code compiles"; \
	if [ "$$spec" != openapi-public.yml ]; then \
		cp "$$spec" openapi-public.yml; \
		echo "✓ Updated openapi-public.yml from $$spec"; \
	fi

test: ## Run tests
	# E.g. `TESTARGS="-run TestFoo" make test`
	@echo "Running tests..."
	@$(GEN) test -race -v $(TESTARGS) ./...
	@go vet ./...

lint: ## Run linter
	@echo "Running linter..."
	@cd gen && golangci-lint run --config=../.golangci.yml ./...

fmt: ## Run formatter
	@echo "Formatting code..."
	@cd gen && golangci-lint fmt --config=../.golangci.yml ./...

install-tools: ## Install required development tools (run once after cloning)
	@curl -sSfL https://raw.githubusercontent.com/golangci/golangci-lint/HEAD/install.sh \
		| sh -s -- -b "$(shell go env GOPATH)/bin" $(GOLANGCI_LINT_VERSION)
	@echo "✓ golangci-lint $(GOLANGCI_LINT_VERSION) installed"

install-hooks: ## Install git pre-commit hook (run once after cloning)
	@git config core.hooksPath "$(CURDIR)/.hooks"
	@echo "✓ Git hooks installed ($(CURDIR)/.hooks)"
