GO := go
BINARY := bin/metaweave

.PHONY: help fmt-check vet comment-check link-check vuln test test-integration race build cross-build check serve migrate release sbom ai-eval secondary-dev-check

help:
	@printf '%s\n' 'Available targets:' '  make fmt-check' '  make vet' '  make comment-check' '  make link-check' '  make vuln' '  make test' '  make test-integration  # requires METAWEAVE_TEST_DATABASE_URL' '  make race' '  make build' '  make cross-build' '  make check' '  make migrate' '  make serve' '  make release VERSION=0.1.0' '  make sbom'

secondary-dev-check:
	@scripts/devkit/secondary-dev-check.sh

fmt-check:
	@unformatted="$$(gofmt -l cmd internal migrations)"; if [ -n "$$unformatted" ]; then printf 'Files need gofmt:\n%s\n' "$$unformatted"; exit 1; fi

vet:
	$(GO) vet ./...

comment-check:
	$(GO) run ./scripts/commentcheck

link-check:
	$(GO) run ./scripts/linkcheck

# 需要网络拉取 govulncheck；CI 与发布前执行。
# 离线评测：需要 METAWEAVE_EVAL_BASE_URL / METAWEAVE_EVAL_MODEL / METAWEAVE_EVAL_API_KEY。
ai-eval:
	go run ./cmd/metaweave-eval -suite samples/ai-eval/ticket-classification.json \
		-base-url "$${METAWEAVE_EVAL_BASE_URL}" -model "$${METAWEAVE_EVAL_MODEL}"

vuln:
	$(GO) run golang.org/x/vuln/cmd/govulncheck@v1.1.4 ./...

test:
	$(GO) test ./...

test-integration:
	$(GO) test -tags=integration ./...

race:
	$(GO) test -race ./...

build:
	$(GO) build -trimpath -o $(BINARY) ./cmd/metaweave

# The test server runs Linux; build the artifact here rather than on the server.
cross-build:
	@mkdir -p $(BINARY)-dist
	GOOS=linux GOARCH=amd64 $(GO) build -trimpath -o bin/metaweave-linux-amd64 ./cmd/metaweave
	GOOS=linux GOARCH=arm64 $(GO) build -trimpath -o bin/metaweave-linux-arm64 ./cmd/metaweave

check: fmt-check vet comment-check link-check test race build
	$(GO) build ./...

migrate: build
	$(BINARY) migrate

release:
	@test -n "$(VERSION)" || (echo "VERSION 必填，例如 make release VERSION=0.1.0"; exit 1)
	bash deploy/release/build-release.sh $(VERSION)

sbom:
	$(GO) run ./cmd/metaweave-sbom -o dist/sbom.cdx.json -version $${VERSION:-dev}

serve: build
	$(BINARY) serve
