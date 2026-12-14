GO ?= go
VERSION ?= $(shell cat VERSION)
LDFLAGS ?= -X nexus/internal/version.Version=$(VERSION)
NEXUS_ADDR ?= 127.0.0.1:8080
NEXUS_DATA_DIR ?= ./data
HOST_ARCH ?= $(shell uname -m | sed 's/aarch64/arm64/; s/amd64/x86_64/')

.PHONY: dev web build run test fmt clean dist install windows windows-dist

dev:
	@bash -c '$(GO) run ./cmd/nexusd & daemon=$$!; \
	(cd web && npm run dev) & web=$$!; \
	trap "kill $$daemon $$web 2>/dev/null || true" EXIT; \
	wait'

web:
	cd web && npm run build
	mkdir -p internal/webui/dist
	cp -R web/dist/. internal/webui/dist/

build: web
	$(GO) build -ldflags "$(LDFLAGS)" -o bin/nexusd ./cmd/nexusd

run: build
	NEXUS_ADDR=$(NEXUS_ADDR) NEXUS_DATA_DIR=$(NEXUS_DATA_DIR) ./bin/nexusd

test:
	$(GO) test -race ./...
	cd web && npm run build

fmt:
	gofmt -w cmd internal
	cd web && npm run typecheck

windows: web
	GOOS=windows GOARCH=amd64 $(GO) build -ldflags "$(LDFLAGS)" -o dist/nexusd-windows-amd64.exe ./cmd/nexusd

windows-dist: windows
	rm -rf dist/win && mkdir -p dist/win/bin dist/win/scripts dist/win/docs dist/win/deploy
	cp dist/nexusd-windows-amd64.exe dist/win/bin/nexusd.exe
	cp scripts/install.ps1 dist/win/scripts/
	cp docs/como-arrancar.md dist/win/docs/
	cp README.md deploy/nexusd.service deploy/nexusd.env.example dist/win/
	cd dist/win && zip -qr ../nexus-planner-windows-x64.zip .

dist: build
	mkdir -p dist
	tar czf dist/nexus-planner-linux-$(HOST_ARCH).tar.gz bin/nexusd deploy/nexusd.service deploy/nexusd.env.example docs/como-arrancar.md scripts/install.sh README.md

install:
	bash scripts/install.sh

clean:
	rm -rf bin web/dist dist data
