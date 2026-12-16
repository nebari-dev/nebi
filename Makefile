.PHONY: help build build-frontend prepare-frontend-embed build-cli build-server build-web build-backend run swagger swagger-go swagger-ts test clean install-tools dev dev-server build-docker-pixi build-docker test-pixi build-all build-platforms build-desktop tidy fmt vet lint

# Variables
include .github/tool-versions.env

CLI_BINARY=nebi
SERVER_BINARY=nebi-server
WEB_BINARY=nebi-web
FRONTEND_DIR=frontend
BUILD_DIR=bin
VERSION=$(shell git describe --tags --always --dirty 2>/dev/null || echo "dev")
COMMIT=$(shell git rev-parse --short HEAD 2>/dev/null || echo "unknown")
LDFLAGS=-ldflags "-s -w -X main.Version=$(VERSION) -X main.Commit=$(COMMIT)"
# The CLI's version lives in the package that prints it, not in its main.
CLI_PKG=github.com/nebari-dev/nebi/internal/client/cli
CLI_LDFLAGS=-ldflags "-s -w -X $(CLI_PKG).Version=$(VERSION) -X $(CLI_PKG).Commit=$(COMMIT)"
BUILDFLAGS=-trimpath
# Runs the pinned oapi-codegen whatever is on PATH: the version is written
# into the generated files, so another version would make them stale.
OAPI_CODEGEN=go run github.com/oapi-codegen/oapi-codegen/v2/cmd/oapi-codegen@$(OAPI_CODEGEN_VERSION)

help: ## Show this help message
	@echo 'Usage: make [target]'
	@echo ''
	@echo 'Available targets:'
	@grep -E '^[a-zA-Z_-]+:.*?## .*$$' $(MAKEFILE_LIST) | sort | awk 'BEGIN {FS = ":.*?## "}; {printf "  \033[36m%-15s\033[0m %s\n", $$1, $$2}'

install-tools: ## Install development tools (swag, oapi-codegen, air, golangci-lint)
	@echo "Installing swag..."
	@go install github.com/swaggo/swag/cmd/swag@$(SWAG_VERSION)
	@echo "Installing oapi-codegen..."
	@go install github.com/oapi-codegen/oapi-codegen/v2/cmd/oapi-codegen@$(OAPI_CODEGEN_VERSION)
	@echo "Installing air..."
	@go install github.com/air-verse/air@$(AIR_VERSION)
	@echo "Installing golangci-lint $(GOLANGCI_LINT_VERSION)..."
	@curl -sSfL https://raw.githubusercontent.com/golangci/golangci-lint/master/install.sh | sh -s -- -b "$$(go env GOPATH)/bin" $(GOLANGCI_LINT_VERSION)
	@echo "Tools installed successfully"

swagger: swagger-go swagger-ts ## Generate the client API's OpenAPI spec and the code and types generated from the server API spec

swagger-go: ## Generate the client API's OpenAPI spec and the Go code generated from the server API spec
	@echo "Generating the client API spec..."
	@PATH="$$PATH:$$(go env GOPATH)/bin"; command -v swag >/dev/null 2>&1 || { echo "swag not found, installing..."; go install github.com/swaggo/swag/cmd/swag@$(SWAG_VERSION); }
	@PATH="$$PATH:$$(go env GOPATH)/bin" swag init -g api.go -d internal/client/api,internal/client/server -o internal/client/api/openapi --packageName openapi --instanceName clientapi --exclude internal/client/api/openapi
	@echo "Client API OpenAPI spec generated at /internal/client/api/openapi"
	@$(OAPI_CODEGEN) -config internal/server/api/apigen/oapi-codegen.yaml internal/server/api/openapi.yaml
	@$(OAPI_CODEGEN) -config internal/client/sdk/server/serverapi/oapi-codegen.yaml internal/server/api/openapi.yaml
	@echo "Server API code generated at /internal/server/api/apigen and /internal/client/sdk/server/serverapi"

# The server UI app's TypeScript types come from the same spec
# (https://github.com/nebari-dev/nebi/issues/742, assumption 31).
swagger-ts: ## Generate the server UI app's and the client UI app's TypeScript types from the two API specs
	@cd $(FRONTEND_DIR) && { [ -d node_modules ] || npm ci; } && npm run --silent generate:server-types
	@echo "Server API types generated at /frontend/apps/server/src/api/schema.gen.ts"
	@cd $(FRONTEND_DIR) && npm run --silent generate:client-types
	@echo "Client API types generated at /frontend/apps/client/src/api/schema.gen.ts"

# The CLI reference page is generated from the help texts of the nebi
# commands (https://github.com/nebari-dev/nebi/issues/743, assumption 23).
.PHONY: docs-cli
docs-cli: ## Generate the CLI reference page, docs/src/content/docs/cli-reference.md
	@go run ./cmd/nebi-cli/gendocs -o docs/src/content/docs/cli-reference.md
	@echo "CLI reference generated at /docs/src/content/docs/cli-reference.md"

build-frontend: ## Build both frontend apps and copy them into internal/frontend/{clientapp,serverapp}/dist
	@echo "Building frontend..."
	@cd $(FRONTEND_DIR) && npm ci && npm run build:embed
	@echo "Frontend build complete"

build-cli: ## Build CLI client binary
	@echo "Building $(CLI_BINARY)..."
	@mkdir -p $(BUILD_DIR)
	@go build $(BUILDFLAGS) $(CLI_LDFLAGS) -o $(BUILD_DIR)/$(CLI_BINARY) ./cmd/nebi-cli
	@echo "Build complete: $(BUILD_DIR)/$(CLI_BINARY)"

build-server: swagger build-frontend ## Build team server binary (it embeds and serves the server UI)
	@echo "Building $(SERVER_BINARY)..."
	@mkdir -p $(BUILD_DIR)
	@go build $(BUILDFLAGS) $(LDFLAGS) -o $(BUILD_DIR)/$(SERVER_BINARY) ./cmd/nebi-server
	@echo "Build complete: $(BUILD_DIR)/$(SERVER_BINARY)"

build-web: swagger build-frontend ## Build local web binary
	@echo "Building $(WEB_BINARY)..."
	@mkdir -p $(BUILD_DIR)
	@go build $(BUILDFLAGS) $(LDFLAGS) -o $(BUILD_DIR)/$(WEB_BINARY) ./cmd/nebi-web
	@echo "Build complete: $(BUILD_DIR)/$(WEB_BINARY)"

build-backend: build-server build-web ## Build server and web binaries

build: build-cli build-server build-web ## Build CLI, server, and web binaries
	@echo "Build complete: $(BUILD_DIR)/$(CLI_BINARY), $(BUILD_DIR)/$(SERVER_BINARY), $(BUILD_DIR)/$(WEB_BINARY)"

run: build-server ## Run the team server (without hot reload)
	@echo "Starting nebi-server..."
	@if [ -f .env ]; then \
		echo "✓ Loading environment variables from .env..."; \
	fi
	@bash -c 'set -a; [ -f .env ] && source .env; set +a; $(BUILD_DIR)/$(SERVER_BINARY)'

# Vite serves the UI during development. Go still needs a file in each embed
# directory to compile; touch preserves real bundles if they already exist.
prepare-frontend-embed: ## Prepare empty frontend assets for dev and Go analysis
	@mkdir -p internal/frontend/clientapp/dist internal/frontend/serverapp/dist
	@touch internal/frontend/clientapp/dist/index.html internal/frontend/serverapp/dist/index.html

# make dev runs the client: its UI from Vite and nebi-web, which listens on
# 127.0.0.1 only; the Vite proxy adds its session token. make dev-server
# does the same for the team server and its UI.
dev: prepare-frontend-embed swagger ## Run the client UI and nebi-web with hot reload
	@echo "Starting nebi in development mode with hot reload..."
	@if [ ! -d "frontend/node_modules" ]; then \
		echo "Frontend dependencies not found. Installing..."; \
		cd frontend && npm ci; \
	fi
	@echo ""
	@if [ -f .env ]; then \
		echo "✓ Loading environment variables from .env..."; \
	else \
		echo "⚠️  Warning: .env file not found. Using defaults."; \
	fi
	@echo "🚀 Starting services..."
	@echo "  Frontend: http://localhost:8461"
	@echo "  Backend:  http://127.0.0.1:8460"
	@echo ""
	@echo "Press Ctrl+C to stop all services"
	@echo ""
	@command -v air >/dev/null 2>&1 || { echo "air not found, installing..."; go install github.com/air-verse/air@$(AIR_VERSION); }
# .air.toml builds and runs nebi-server. Override both settings so this
# runs nebi-web, while keeping the code generation on rebuild.
	@bash -c 'export PATH="$$PATH:$$(go env GOPATH)/bin"; set -a; [ -f .env ] && source .env; set +a; trap "kill 0" EXIT; (cd frontend && npm run dev:client) & air --build.cmd "make swagger-go && go build -o ./tmp/nebi-web ./cmd/nebi-web" --build.bin "./tmp/nebi-web"'

# make dev-server runs the team server: its UI from Vite, which proxies
# /api to nebi-server, and nebi-server from config.yaml (auth.type dummy:
# sign in with any username, and the group admin to be an admin).
dev-server: prepare-frontend-embed swagger ## Run the server UI and nebi-server with hot reload
	@echo "Starting nebi-server in development mode with hot reload..."
	@if [ ! -d "frontend/node_modules" ]; then \
		echo "Frontend dependencies not found. Installing..."; \
		cd frontend && npm ci; \
	fi
	@echo "  Server UI: http://localhost:8461"
	@echo "  API:       http://localhost:8460/api/v1 (spec at /api/v1/openapi.yaml)"
	@echo ""
	@command -v air >/dev/null 2>&1 || { echo "air not found, installing..."; go install github.com/air-verse/air@$(AIR_VERSION); }
	@bash -c 'export PATH="$$PATH:$$(go env GOPATH)/bin"; set -a; [ -f .env ] && source .env; set +a; trap "kill 0" EXIT; (cd frontend && npm run dev:server) & air'

test: ## Run tests (unit + e2e)
	@echo "Running tests..."
	@go test -tags=e2e -v ./...

clean: ## Clean build artifacts
	@echo "Cleaning..."
	@rm -rf bin/
	@rm -rf internal/frontend/clientapp/dist internal/frontend/serverapp/dist
	@rm -rf $(FRONTEND_DIR)/dist
	@rm -f nebi.db
	@echo "Clean complete"

tidy: ## Tidy go.mod
	@echo "Tidying go.mod..."
	@go mod tidy

fmt: ## Format Go code
	@echo "Formatting code..."
	@go fmt ./...

vet: ## Run go vet
	@echo "Running go vet..."
	@go vet ./...

lint: fmt ## Run formatters and linters (matches CI)
	@echo "Running golangci-lint..."
	@command -v golangci-lint >/dev/null 2>&1 || { echo "golangci-lint not found, installing..."; curl -sSfL https://raw.githubusercontent.com/golangci/golangci-lint/master/install.sh | sh -s -- -b "$$(go env GOPATH)/bin" $(GOLANGCI_LINT_VERSION); }
	@PATH="$$PATH:$$(go env GOPATH)/bin" golangci-lint run ./...
	@echo "Lint complete"

build-docker-pixi: ## Build pixi Docker image
	@echo "Building pixi Docker image..."
	@docker build -f docker/pixi.Dockerfile -t nebi-pixi:latest .
	@echo "Docker image built: nebi-pixi:latest"

build-docker: build-docker-pixi ## Build all Docker images
	@echo "All Docker images built successfully"

test-pixi: ## Test the pixi runner against real pixi: NEBI_TEST_PIXI, else the pixi on PATH
	@echo "Running pixi tests..."
	@export NEBI_TEST_PIXI="$${NEBI_TEST_PIXI:-$$(command -v pixi)}"; \
		go test -tags=e2e -v -count=1 ./internal/pixi/... ./internal/client/sdk/exec/... && \
		go test -tags=e2e -v -count=1 -run RealPixi ./internal/client/sdk/local/... ./internal/artifact/...

build-all: build build-desktop ## Build all four binaries
	@echo "All binaries built"

build-platforms: swagger build-frontend ## Build CLI/server/web binaries for all platforms
	@echo "Building for all platforms..."
	@mkdir -p $(BUILD_DIR)
	@echo "Building linux/amd64..."
	@GOOS=linux GOARCH=amd64 go build $(BUILDFLAGS) $(CLI_LDFLAGS) -o $(BUILD_DIR)/$(CLI_BINARY)-linux-amd64 ./cmd/nebi-cli
	@GOOS=linux GOARCH=amd64 go build $(BUILDFLAGS) $(LDFLAGS) -o $(BUILD_DIR)/$(SERVER_BINARY)-linux-amd64 ./cmd/nebi-server
	@GOOS=linux GOARCH=amd64 go build $(BUILDFLAGS) $(LDFLAGS) -o $(BUILD_DIR)/$(WEB_BINARY)-linux-amd64 ./cmd/nebi-web
	@echo "Building linux/arm64..."
	@GOOS=linux GOARCH=arm64 go build $(BUILDFLAGS) $(CLI_LDFLAGS) -o $(BUILD_DIR)/$(CLI_BINARY)-linux-arm64 ./cmd/nebi-cli
	@GOOS=linux GOARCH=arm64 go build $(BUILDFLAGS) $(LDFLAGS) -o $(BUILD_DIR)/$(SERVER_BINARY)-linux-arm64 ./cmd/nebi-server
	@GOOS=linux GOARCH=arm64 go build $(BUILDFLAGS) $(LDFLAGS) -o $(BUILD_DIR)/$(WEB_BINARY)-linux-arm64 ./cmd/nebi-web
	@echo "Building darwin/amd64..."
	@GOOS=darwin GOARCH=amd64 go build $(BUILDFLAGS) $(CLI_LDFLAGS) -o $(BUILD_DIR)/$(CLI_BINARY)-darwin-amd64 ./cmd/nebi-cli
	@GOOS=darwin GOARCH=amd64 go build $(BUILDFLAGS) $(LDFLAGS) -o $(BUILD_DIR)/$(SERVER_BINARY)-darwin-amd64 ./cmd/nebi-server
	@GOOS=darwin GOARCH=amd64 go build $(BUILDFLAGS) $(LDFLAGS) -o $(BUILD_DIR)/$(WEB_BINARY)-darwin-amd64 ./cmd/nebi-web
	@echo "Building darwin/arm64..."
	@GOOS=darwin GOARCH=arm64 go build $(BUILDFLAGS) $(CLI_LDFLAGS) -o $(BUILD_DIR)/$(CLI_BINARY)-darwin-arm64 ./cmd/nebi-cli
	@GOOS=darwin GOARCH=arm64 go build $(BUILDFLAGS) $(LDFLAGS) -o $(BUILD_DIR)/$(SERVER_BINARY)-darwin-arm64 ./cmd/nebi-server
	@GOOS=darwin GOARCH=arm64 go build $(BUILDFLAGS) $(LDFLAGS) -o $(BUILD_DIR)/$(WEB_BINARY)-darwin-arm64 ./cmd/nebi-web
	@echo "Building windows/amd64..."
	@GOOS=windows GOARCH=amd64 go build $(BUILDFLAGS) $(CLI_LDFLAGS) -o $(BUILD_DIR)/$(CLI_BINARY)-windows-amd64.exe ./cmd/nebi-cli
	@GOOS=windows GOARCH=amd64 go build $(BUILDFLAGS) $(LDFLAGS) -o $(BUILD_DIR)/$(SERVER_BINARY)-windows-amd64.exe ./cmd/nebi-server
	@GOOS=windows GOARCH=amd64 go build $(BUILDFLAGS) $(LDFLAGS) -o $(BUILD_DIR)/$(WEB_BINARY)-windows-amd64.exe ./cmd/nebi-web
	@echo "All platform builds complete"

build-desktop: build-frontend ## Build Wails desktop app with version info
	@echo "Building desktop app..."
	@wails build -s -ldflags "-X main.Version=$(VERSION) -X main.Commit=$(COMMIT)"
	@echo "Desktop app built: build/bin/Nebi.app (executable: nebi-desktop)"
