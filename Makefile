.PHONY: all build build-ui build-backend run clean docker-build docker-push test cover lint tools fmt fmt-check vet vuln dev dev-ui deps typecheck lint-ui test-ui e2e bench

# Variables
APP_NAME := middleware-manager
DOCKER_REPO := hhftechnology
DOCKER_TAG := latest
GO_FILES := $(shell find . -name "*.go" -not -path "./vendor/*")

# Stamped into the binary so /api/version reports what is running. A build
# outside a git tree leaves them empty, and the endpoint then reports the
# commit Go itself recorded, or "unknown".
BUILDINFO := github.com/hhftechnology/middleware-manager/internal/buildinfo
COMMIT := $(shell git rev-parse --short HEAD 2>/dev/null)
BUILD_TIME := $(shell date -u +%Y-%m-%dT%H:%M:%SZ)
LDFLAGS := -s -w -X $(BUILDINFO).Commit=$(COMMIT) -X $(BUILDINFO).BuildTime=$(BUILD_TIME)

# Default target
all: build

# Build everything
build: build-ui build-backend

# Build UI (Vite + TypeScript)
build-ui:
	@echo "Building UI..."
	cd ui && pnpm install --frozen-lockfile && pnpm run build

# Build backend. The binary is static: the SQLite driver is pure Go, so no C
# toolchain is involved and the result runs on an image without a libc.
build-backend:
	@echo "Building backend..."
	CGO_ENABLED=0 go build -trimpath -ldflags="$(LDFLAGS)" -o $(APP_NAME) .

# Run the application
run: build
	@echo "Running application..."
	./$(APP_NAME)

# Clean build artifacts
clean:
	@echo "Cleaning..."
	$(RM) $(APP_NAME) coverage.out
	$(RM) -r ui/dist

# Build Docker image
docker-build: build
	@echo "Building Docker image..."
	docker build -t $(DOCKER_REPO)/$(APP_NAME):$(DOCKER_TAG) .

# Push Docker image
docker-push: docker-build
	@echo "Pushing Docker image..."
	docker push $(DOCKER_REPO)/$(APP_NAME):$(DOCKER_TAG)

# Run tests. The race detector is not optional here: the watchers, the config
# generator and the proxy cache all run concurrently. The coverage floors are
# part of the run: 95 percent for services and api/handlers, 80 elsewhere.
test:
	@echo "Running tests..."
	go test -race -covermode=atomic -coverprofile=coverage.out ./...
	./scripts/check-coverage.sh coverage.out

# Benchmark the configuration path Traefik polls and the file generator.
bench:
	go test -run '^$$' -bench 'BenchmarkConfig' -benchmem ./services/

# Show coverage per function.
cover: test
	@go tool cover -func=coverage.out

# Everything the CI lint job runs, in the same order, so a failure shows up
# here first. The tools are built from source with this module's toolchain: a
# published binary compiled with an older Go refuses to analyse it.
lint: fmt-check vet
	@echo "Linting..."
	golangci-lint run --timeout=10m
	staticcheck -checks U1000 ./...
	@out="$$(deadcode ./... | grep -v '^internal/testutil/')"; \
	if [ -n "$$out" ]; then echo "Unreachable code:"; echo "$$out"; exit 1; fi
	@long="$$(find . -name '*.go' ! -name '*_test.go' -not -path './vendor/*' -not -path './ui/*' -exec awk 'END { if (NR > 400) print FILENAME": "NR" lines" }' {} \;)"; \
	if [ -n "$$long" ]; then echo "Files over 400 lines:"; echo "$$long"; exit 1; fi

# Install the analysis tools at the versions CI uses.
tools:
	go install github.com/golangci/golangci-lint/v2/cmd/golangci-lint@v2.16.0
	go install honnef.co/go/tools/cmd/staticcheck@v0.8.2
	go install golang.org/x/tools/cmd/deadcode@v0.54.0
	go install golang.org/x/vuln/cmd/govulncheck@v1.11.0

fmt:
	gofmt -w $(GO_FILES)

fmt-check:
	@out="$$(gofmt -l $(GO_FILES))"; \
	if [ -n "$$out" ]; then echo "Not gofmt output:"; echo "$$out"; exit 1; fi

vet:
	go vet ./...

# Report known vulnerabilities that the code actually reaches.
vuln:
	govulncheck ./...

# Run the application in development mode
dev:
	@echo "Running in development mode..."
	go run main.go

# Run the UI in development mode
dev-ui:
	@echo "Running UI in development mode..."
	cd ui && pnpm run dev

# Install dependencies
deps:
	@echo "Installing Go dependencies..."
	go mod download
	@echo "Installing UI dependencies..."
	cd ui && pnpm install --frozen-lockfile

# Type check the UI
typecheck:
	@echo "Type checking UI..."
	cd ui && pnpm run typecheck

# Lint the UI
lint-ui:
	@echo "Linting UI..."
	cd ui && pnpm run lint
	cd ui && pnpm run check:ui
	cd ui && pnpm run test:rules

# UI unit tests with their coverage floors
test-ui:
	@echo "Testing UI..."
	cd ui && pnpm run test

# Browser tests against the real binary and the fake upstream, in light and
# dark. They serve ui/dist, so the UI is built first.
e2e: build-ui
	@echo "Running browser tests..."
	cd ui && pnpm run test:e2e
