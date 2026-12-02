.PHONY: build generate test lint

spec_path := taco/openapi/openapi-public.yml
OPENAPI_SPEC ?= $(firstword $(wildcard ../../scalr/$(spec_path) ../../fatmouse/$(spec_path)))

build: ## Build the generator
	@echo "Building generator..."
	@go build -o bin/scalr-gen ./cmd/scalr-gen
	@echo "✓ Built bin/scalr-gen"

generate: ## Generate public API client from OpenAPI spec
	$(if $(OPENAPI_SPEC),,$(error Set OPENAPI_SPEC to the path of openapi-public.yml))
	@go run ./cmd/scalr-gen \
		--spec="$(OPENAPI_SPEC)" \
		--package=scalr

test: ## Run tests
	@echo "Running tests..."
	@go test -v $(TESTARGS) ./internal/...

lint: ## Run linter
	@echo "Running linter..."
	@golangci-lint run internal/... || true
