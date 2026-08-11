# qmk-mcp — build, test, and MCP client registration.
#
# `make` on its own lists every target. Overridable settings are near the top;
# pass them on the command line, e.g. `make install PREFIX=/usr/local`.

BINARY  := qmk-mcp
PKG     := ./cmd/qmk-mcp
MODULE  := github.com/yindia/qmkmcp

# Install location. ~/.local/bin is on PATH by default on most systems and
# needs no sudo; override PREFIX for a system-wide install.
PREFIX    ?= $(HOME)/.local
BINDIR    ?= $(PREFIX)/bin
INSTALLED := $(BINDIR)/$(BINARY)

# Stamped into the binary and reported to MCP clients on connect. Falls back to
# "dev" outside a tagged checkout.
VERSION ?= $(shell git describe --tags --always --dirty 2>/dev/null || echo dev)
LDFLAGS := -s -w -X $(MODULE)/internal/mcpserver.Version=$(VERSION)

# hidapi is a C library, so cgo is not optional here.
export CGO_ENABLED := 1

# --- MCP registration settings ------------------------------------------------
#
# MCP_BIN must be absolute: clients launch the server from an arbitrary working
# directory. It defaults to the installed copy, so `make install mcp-claude` is
# the normal path.
#
# Writes are off by default. `make mcp-claude MCP_FLAGS=--allow-write` registers
# the tools that can remap keys — see the README on why that is opt-in.
MCP_NAME  ?= qmk
MCP_BIN   ?= $(INSTALLED)
MCP_FLAGS ?=

# Clients with a scriptable CLI are registered automatically. opencode, Claude
# Desktop, and Windsurf have none — opencode's `mcp add` is an interactive
# prompt, and the other two ship no CLI at all — so their targets print the
# config path and the exact snippet to paste in.
ifeq ($(shell uname -s),Darwin)
CLAUDE_DESKTOP_CONFIG ?= $(HOME)/Library/Application Support/Claude/claude_desktop_config.json
else
CLAUDE_DESKTOP_CONFIG ?= $(HOME)/.config/Claude/claude_desktop_config.json
endif
OPENCODE_CONFIG ?= $(HOME)/.config/opencode/opencode.json
WINDSURF_CONFIG ?= $(HOME)/.codeium/windsurf/mcp_config.json

comma := ,

# The two config shapes every MCP client uses, rendered with the current
# MCP_NAME/MCP_BIN/MCP_FLAGS so the output is ready to paste without editing.
SNIPPET_MCPSERVERS = "$(MCP_NAME)": { "command": "$(MCP_BIN)", "args": [$(if $(MCP_FLAGS),"$(MCP_FLAGS)")] }
SNIPPET_OPENCODE   = "$(MCP_NAME)": { "type": "local", "command": ["$(MCP_BIN)"$(if $(MCP_FLAGS),$(comma) "$(MCP_FLAGS)")], "enabled": true }

# manual_register: $(1) client, $(2) config file, $(3) key to nest under,
# $(4) snippet.
define manual_register
@printf '\n%s has no scriptable CLI — add this entry by hand.\n\n' '$(1)'
@printf '  file:  %s\n' '$(2)'
@printf '  under: "%s"\n\n' '$(3)'
@printf '  %s\n\n' '$(4)'
endef

.DEFAULT_GOAL := help

# ==============================================================================
##@ Build
# ==============================================================================

.PHONY: build
build: ## Build ./qmk-mcp
	go build -trimpath -ldflags '$(LDFLAGS)' -o $(BINARY) $(PKG)

.PHONY: install
install: ## Build and install into PREFIX/bin (default ~/.local/bin)
	@mkdir -p $(BINDIR)
	go build -trimpath -ldflags '$(LDFLAGS)' -o $(INSTALLED) $(PKG)
	@echo "installed $(INSTALLED) ($(VERSION))"

.PHONY: uninstall
uninstall: ## Remove the installed binary
	rm -f $(INSTALLED)

.PHONY: clean
clean: ## Remove build artifacts
	rm -rf $(BINARY) dist/
	go clean -testcache

# ==============================================================================
##@ Test and check
# ==============================================================================

.PHONY: test
test: ## Run tests with the race detector
	go test -race ./...

.PHONY: cover
cover: ## Run tests and open the coverage report
	go test -race -coverprofile=coverage.out ./...
	go tool cover -html=coverage.out

.PHONY: fmt
fmt: ## Format all Go source
	gofmt -w .

.PHONY: vet
vet: ## Run go vet
	go vet ./...

.PHONY: tidy
tidy: ## Tidy go.mod and go.sum
	go mod tidy

.PHONY: check
check: ## Verify formatting, vet, and tests — run this before pushing
	@unformatted=$$(gofmt -l .); \
	if [ -n "$$unformatted" ]; then \
		echo "not gofmt-clean:"; echo "$$unformatted"; exit 1; \
	fi
	$(MAKE) vet
	$(MAKE) test

# ==============================================================================
##@ Run
# ==============================================================================

.PHONY: list
list: build ## List attached QMK keyboards
	./$(BINARY) --list

.PHONY: run
run: build ## Serve MCP on stdio, read-only (Ctrl-C to stop)
	./$(BINARY)

.PHONY: run-write
run-write: build ## Serve MCP on stdio with writes enabled
	./$(BINARY) --allow-write

# ==============================================================================
##@ Register with MCP clients
# ==============================================================================
#
# Each target registers $(MCP_BIN) under the name $(MCP_NAME). Re-running one
# updates the existing entry rather than duplicating it.
#
# The three marked "manual" print instructions instead of editing anything,
# because those clients expose no scriptable way to register a server.

.PHONY: mcp-check
mcp-check:
	@if [ ! -x "$(MCP_BIN)" ]; then \
		echo "error: $(MCP_BIN) is not an executable."; \
		echo "Run 'make install' first, or set MCP_BIN to an absolute path."; \
		exit 1; \
	fi
	@case "$(MCP_BIN)" in /*) ;; *) \
		echo "error: MCP_BIN must be an absolute path, got '$(MCP_BIN)'"; exit 1;; esac

.PHONY: mcp-claude
mcp-claude: mcp-check ## Register with Claude Code (claude CLI)
	claude mcp add $(MCP_NAME) --scope user -- $(MCP_BIN) $(MCP_FLAGS)

.PHONY: mcp-codex
mcp-codex: mcp-check ## Register with Codex CLI
	codex mcp add $(MCP_NAME) -- $(MCP_BIN) $(MCP_FLAGS)

.PHONY: mcp-vscode
mcp-vscode: mcp-check ## Register with VS Code
	code --add-mcp '{"name":"$(MCP_NAME)","command":"$(MCP_BIN)","args":[$(if $(MCP_FLAGS),"$(MCP_FLAGS)")]}'

.PHONY: mcp-opencode
mcp-opencode: mcp-check ## Show how to register with opencode (manual)
	$(call manual_register,opencode,$(OPENCODE_CONFIG),mcp,$(SNIPPET_OPENCODE))
	@printf '  (`opencode mcp add` exists but is an interactive prompt.)\n\n'

.PHONY: mcp-cursor
mcp-cursor: mcp-check ## Register with Cursor
	cursor --add-mcp '{"name":"$(MCP_NAME)","command":"$(MCP_BIN)","args":[$(if $(MCP_FLAGS),"$(MCP_FLAGS)")]}'

.PHONY: mcp-gemini
mcp-gemini: mcp-check ## Register with Gemini CLI
	gemini mcp add --scope user $(MCP_NAME) $(MCP_BIN) $(MCP_FLAGS)

.PHONY: mcp-claude-desktop
mcp-claude-desktop: mcp-check ## Show how to register with Claude Desktop (manual)
	$(call manual_register,Claude Desktop,$(CLAUDE_DESKTOP_CONFIG),mcpServers,$(SNIPPET_MCPSERVERS))

.PHONY: mcp-windsurf
mcp-windsurf: mcp-check ## Show how to register with Windsurf (manual)
	$(call manual_register,Windsurf,$(WINDSURF_CONFIG),mcpServers,$(SNIPPET_MCPSERVERS))

.PHONY: mcp-print
mcp-print: ## Print the config snippet for any other client
	@printf '\nGeneric ("mcpServers") — Claude Desktop, Windsurf, and most others:\n\n'
	@printf '  %s\n\n' '$(SNIPPET_MCPSERVERS)'
	@printf 'opencode ("mcp"):\n\n'
	@printf '  %s\n\n' '$(SNIPPET_OPENCODE)'

.PHONY: mcp-remove
mcp-remove: ## Unregister from every client with a CLI
	-claude mcp remove $(MCP_NAME) --scope user
	-codex mcp remove $(MCP_NAME)
	-code --remove-mcp $(MCP_NAME)
	-cursor --remove-mcp $(MCP_NAME)
	-gemini mcp remove --scope user $(MCP_NAME)
	@printf '\nDelete the "%s" entry by hand if you configured these:\n' '$(MCP_NAME)'
	@printf '  %s\n' '$(OPENCODE_CONFIG)' '$(CLAUDE_DESKTOP_CONFIG)' '$(WINDSURF_CONFIG)'
	@echo

# ==============================================================================
##@ Release
# ==============================================================================

.PHONY: release-check
release-check: ## Validate .goreleaser.yaml
	goreleaser check

.PHONY: release-snapshot
release-snapshot: ## Build a local release into dist/ without publishing
	goreleaser release --snapshot --clean --skip=publish

.PHONY: release
release: ## Tag and push, which triggers the release workflow
	@if [ -z "$(TAG)" ]; then echo "usage: make release TAG=v1.2.3"; exit 1; fi
	@git diff --quiet || { echo "working tree is dirty; commit first"; exit 1; }
	git tag -a $(TAG) -m "$(TAG)"
	git push origin $(TAG)
	@echo "pushed $(TAG); watch the release at the Actions tab"

# ==============================================================================
##@ Help
# ==============================================================================


.PHONY: help
help: ## Show this help
	@awk 'BEGIN {FS = ":.*##"; printf "\nqmk-mcp\n\nUsage:\n  make \033[36m<target>\033[0m\n"} \
		/^[a-zA-Z_-]+:.*?##/ { printf "  \033[36m%-20s\033[0m %s\n", $$1, $$2 } \
		/^##@/ { printf "\n\033[1m%s\033[0m\n", substr($$0, 5) }' $(MAKEFILE_LIST)
	@printf '\nSettings: PREFIX=%s MCP_NAME=%s VERSION=%s\n\n' '$(PREFIX)' '$(MCP_NAME)' '$(VERSION)'
