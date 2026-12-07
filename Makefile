GO ?= go

.PHONY: all test audit bench

all: test

test:
	$(GO) vet ./...
	$(GO) test ./...

# 构建号/路由版本缓存失效对照实验：复现 35% 旧文案、键集合、设备裁剪与首屏耗时核对，
# 产物写入 artifacts/cache-version/（metrics.json、stale-events.csv、two-versions.csv、key-set.txt）。
audit:
	$(GO) run ./cmd/goweb cache-audit

bench:
	$(GO) test -bench=. -benchmem ./internal/ssr/
