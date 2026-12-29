# plata quality gate: the machine is the pipeline, the gate takes
# seconds. `make check-full` before every merge.

GO ?= go
export GOTOOLCHAIN ?= local
GOLANGCI ?= golangci-lint

.PHONY: check check-full import-boundary fmt vet lint tidy-check build test

check: build vet lint tidy-check test
	@echo "check: all gates green"

build:
	$(GO) build ./...

vet:
	$(GO) vet ./...

lint:
	$(GOLANGCI) run

tidy-check:
	$(GO) mod tidy -diff

test:
	$(GO) test ./...

fmt:
	$(GO) fmt ./...

import-boundary:
	@echo "checking import boundaries"
	@for pkg in config store; do \
		if $(GO) list -f '{{join .Imports "\n"}}{{"\n"}}{{join .TestImports "\n"}}{{"\n"}}{{join .XTestImports "\n"}}' ./internal/$$pkg | grep -q 'forria64/plata/internal/'; then \
			echo "internal/$$pkg must import nothing internal"; exit 1; \
		fi; \
	done
	@if $(GO) list -f '{{join .Imports "\n"}}{{"\n"}}{{join .TestImports "\n"}}{{"\n"}}{{join .XTestImports "\n"}}' ./internal/platforms | grep -v 'plata/internal/config' | grep -v 'plata/internal/pacing' | grep -q 'forria64/plata/internal/'; then \
		echo "internal/platforms must import only internal/config and internal/pacing"; exit 1; \
	fi
	@if $(GO) list -f '{{join .Imports "\n"}}{{"\n"}}{{join .TestImports "\n"}}{{"\n"}}{{join .XTestImports "\n"}}' ./internal/query | grep -v 'plata/internal/config' | grep -v 'plata/internal/store' | grep -v 'plata/internal/platforms' | grep -q 'forria64/plata/internal/'; then \
		echo "internal/query must import only internal/config, internal/store, and internal/platforms"; exit 1; \
	fi
	@if $(GO) list -f '{{join .Imports "\n"}}{{"\n"}}{{join .TestImports "\n"}}{{"\n"}}{{join .XTestImports "\n"}}' ./internal/tui | grep -v 'plata/internal/query' | grep -q 'forria64/plata/internal/'; then \
		echo "internal/tui must import only internal/query"; exit 1; \
	fi
	@if $(GO) list -f '{{join .Imports "\n"}}{{"\n"}}{{join .TestImports "\n"}}{{"\n"}}{{join .XTestImports "\n"}}' ./internal/pacing | grep -q 'forria64/plata/internal/'; then \
		echo "internal/pacing must import nothing internal"; exit 1; \
	fi
	@echo "import boundaries ok"

check-full: check import-boundary
