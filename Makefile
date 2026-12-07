GO ?= go

.PHONY: all test warmup-bench warmup-dry

all: test

test:
	$(GO) vet ./...
	$(GO) test ./...

# 预热并发上下限核对：跑确定性仿真 + 断点续做演示，
# 重新生成 artifacts/warmup-results.json 与 artifacts/warmup-report.md。
warmup-bench:
	$(GO) run ./cmd/warmupbench

# 用示例清单 dry-run 真实 warmup CLI（第二次运行应全部命中断点跳过）。
warmup-dry:
	rm -f build/warmup-checkpoint.json
	$(GO) run ./cmd/warmup --manifest examples/warmup-pages.json --dry-run --checkpoint build/warmup-checkpoint.json
	$(GO) run ./cmd/warmup --manifest examples/warmup-pages.json --dry-run --checkpoint build/warmup-checkpoint.json
