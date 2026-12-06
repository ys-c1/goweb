GO ?= go

.PHONY: all test audit js-test

all: test

test:
	$(GO) vet ./...
	$(GO) test -count=1 ./...

audit:
	$(GO) run ./cmd/auditor -out artifacts

js-test:
	node --test internal/boot/static/boot.test.mjs
