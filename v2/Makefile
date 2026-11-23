.PHONY: build generate test lint fmt install-hooks install-tools

# make generate regenerates the client from the committed openapi-public.yml. To take a new spec,
# point SPEC_PATH at it; it replaces openapi-public.yml once the client generated from it compiles:
#   make generate SPEC_PATH=../../fatmouse/taco/openapi/openapi-public.yml
SPEC_PATH ?=

GOLANGCI_LINT_VERSION := v2.15.0

# The generator is a separate module (gen/), so its dependencies stay out of the client module.
GEN := go -C gen

build: ## Build the generator
	@echo "Building generator..."
	@$(GEN) build -o ../bin/scalr-gen ./cmd/scalr-gen
	@echo "✓ Built bin/scalr-gen"

generate: build ## Generate the client from openapi-public.yml, or from SPEC_PATH if set
	@set -e; \
	spec=openapi-public.yml; \
	if [ -n "$(SPEC_PATH)" ]; then \
		[ -f "$(SPEC_PATH)" ] || { echo "SPEC_PATH $(SPEC_PATH): no such file" >&2; exit 1; }; \
		spec="$(SPEC_PATH)"; \
	fi; \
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
