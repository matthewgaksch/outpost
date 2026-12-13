.PHONY: ui build test dev-backend dev-ui clean

VERSION ?= 1.0.0-rc.2
COMMIT ?= $(shell git rev-parse --short HEAD 2>/dev/null || echo "")

ui:
	cd web && pnpm install --frozen-lockfile && pnpm run build

build: ui
	CGO_ENABLED=0 go build -trimpath -ldflags="-s -w -X github.com/matthewgaksch/outpost/internal/config.Version=$(VERSION) -X github.com/matthewgaksch/outpost/internal/config.Commit=$(COMMIT)" -o bin/outpost ./cmd/outpost

test:
	go test -v ./...

dev-backend:
	go run ./cmd/outpost

dev-ui:
	cd web && pnpm dev

clean:
	rm -rf bin/ web/dist/
