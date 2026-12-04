CODER_BIN   := bin/coder
PKG_JSON    := package.json
EMBED_PKG   := cmd/coder/package.json
VERSION     := $(shell python3 -c 'import json; print(json.load(open("$(PKG_JSON)"))["version"])' 2>/dev/null || echo dev)
PRODUCT     := $(shell python3 -c 'import json,sys; d=json.load(open("$(PKG_JSON)")); print(d.get("productName") or d.get("name") or "Coder CLI")' 2>/dev/null || echo "Coder CLI")
AUTHOR      := $(shell python3 -c 'import json; print(json.load(open("$(PKG_JSON)"))["author"])' 2>/dev/null || echo "TJ Coder AI Labs")
POSTHOG_HOST ?= https://us.i.posthog.com
SENTRY_DSN ?= https://c172bd853cc830ff65000c25fd68d924@o4512349068132352.ingest.us.sentry.io/4512349452435456
LDFLAGS     := -X 'main.version=$(VERSION)' -X 'main.productName=$(PRODUCT)' -X 'main.author=$(AUTHOR)' \
               -X 'main.sentryDSN=$(SENTRY_DSN)' -X 'main.posthogKey=$(POSTHOG_KEY)' -X 'main.posthogHost=$(POSTHOG_HOST)'

.PHONY: build build-coder run run-coder fmt clean install uninstall release-notes

build: $(EMBED_PKG)
	mkdir -p bin
	go build -ldflags "$(LDFLAGS)" -o $(CODER_BIN) ./cmd/coder

# Same source, installed as `coder` (the canonical CLI name).
build-coder: build

# cmd/coder/main.go uses //go:embed package.json. go:embed forbids path
# traversal, so we stage a sibling copy of the root package.json in the cmd
# dir for the embed to resolve cleanly.
$(EMBED_PKG): $(PKG_JSON)
	cp $(PKG_JSON) $(EMBED_PKG)

run: build
	./$(CODER_BIN)

run-coder: build-coder
	./$(CODER_BIN)

# `make install` builds `coder` and drops it into ~/.local/bin (no sudo).
# Use `INSTALL_DIR=/usr/local/bin sudo make install` for a system-wide install.
# On Termux, $PREFIX is the root (/data/.../usr); binaries go in $PREFIX/bin.
install: build-coder
	@if [ -n "$${INSTALL_DIR}" ]; then \
		BINDIR="$$INSTALL_DIR"; \
	elif echo "$${PREFIX:-}" | grep -q 'com.termux'; then \
		BINDIR="$${PREFIX}/bin"; \
	else \
		BINDIR="$${PREFIX:-$$HOME/.local/bin}"; \
	fi; \
	mkdir -p "$$BINDIR" || { echo "cannot create $$BINDIR (try INSTALL_DIR=$$HOME/.local/bin or run with sudo)"; exit 1; }; \
	install -m 0755 $(CODER_BIN) "$$BINDIR/coder" || exit 1; \
	"$$BINDIR/coder" browser-host register || exit 1; \
	echo "installed $$BINDIR/coder (v$(VERSION))"

uninstall:
	@if [ -n "$${INSTALL_DIR}" ]; then \
		BINDIR="$$INSTALL_DIR"; \
	elif echo "$${PREFIX:-}" | grep -q 'com.termux'; then \
		BINDIR="$${PREFIX}/bin"; \
	else \
		BINDIR="$${PREFIX:-$$HOME/.local/bin}"; \
	fi; \
	if [ -x "$$BINDIR/coder" ]; then "$$BINDIR/coder" browser-host unregister || exit 1; fi; \
	rm -f "$$BINDIR/coder" && echo "removed $$BINDIR/coder"

fmt:
	gofmt -w ./cmd ./internal ./release-notes

# Validate release-notes/releases.json and regenerate CHANGELOG.md.
release-notes:
	go run ./cmd/releasenotes

test: TESTS.sh
	bash TESTS.sh

clean:
	rm -f $(EMBED_PKG)
	rm -rf bin
