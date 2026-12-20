.PHONY: ui build vet test dev-backend dev-ui clean

VERSION ?= 1.0.0-rc.3
COMMIT ?= $(shell git rev-parse --short HEAD 2>/dev/null || echo "")
# List packages explicitly: ./... would also pick up stray Go files in bin/.
GO_PKGS := ./cmd/... ./internal/... ./web/...

ui:
	cd web && pnpm install --frozen-lockfile && pnpm run build

build: ui
	CGO_ENABLED=0 go build -trimpath -ldflags="-s -w -X github.com/matthewgaksch/outpost/internal/config.Version=$(VERSION) -X github.com/matthewgaksch/outpost/internal/config.Commit=$(COMMIT)" -o bin/outpost ./cmd/outpost

vet:
	go vet $(GO_PKGS)

test:
	go test -v $(GO_PKGS)

dev-backend:
	go run ./cmd/outpost

dev-ui:
	cd web && pnpm dev

clean:
	rm -rf bin/ web/dist/
