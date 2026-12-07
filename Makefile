GO ?= go

.PHONY: all test js-test skel-sim skel-web browser-check

all: test

test:
	$(GO) vet ./...
	$(GO) test -count=1 ./...

# 浏览器运行时纯决策测试（Go 的 TestRuntimeJSWithNode 也会在有 node 时自动执行它）
js-test:
	node --test internal/skeleton/static/firstscreen.test.mjs

# 生成骨架延迟区间核对产物（metrics.json / interval-table.md / csv / svg / png 来源）
skel-sim:
	$(GO) run ./cmd/skelsim --out artifacts/skeleton-delay

# 首屏骨架屏 + 优先级流式渲染演示服务器
skel-web:
	$(GO) run ./cmd/skelweb -addr 127.0.0.1:18090

# 真实 Chromium CDP 核验；需先启动：
#   chrome-headless-shell --headless --no-sandbox --disable-gpu \
#     --remote-debugging-port=19222 about:blank
browser-check:
	node scripts/skeleton-browser-check.mjs http://127.0.0.1:19222 \
		artifacts/skeleton-delay/browser-check.json \
		artifacts/skeleton-delay/page-ssr-skeleton.png \
		artifacts/skeleton-delay/page-ssr-final.png \
		artifacts/skeleton-delay/page-csr-skeleton.png
