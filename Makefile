GO := go
BINARY := bin/metaweave

.PHONY: help fmt-check vet comment-check link-check vuln test test-integration race build cross-build check serve migrate release sbom ai-eval secondary-dev-check web-install web-type-check web-lint web-test web-build web-check web-dev web-e2e web-e2e-real

help:
	@printf '%s\n' 'Available targets:' '  make fmt-check' '  make vet' '  make comment-check' '  make link-check' '  make vuln' '  make test' '  make test-integration  # requires METAWEAVE_TEST_DATABASE_URL' '  make race' '  make build' '  make cross-build' '  make check' '  make web-install' '  make web-check' '  make web-dev' '  make web-e2e' '  make web-e2e-real  # 真实 Go 服务 + PostgreSQL + JWT 权限强制' '  make migrate' '  make serve' '  make release VERSION=0.1.0' '  make sbom'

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

check: fmt-check vet comment-check link-check test race build web-check
	$(GO) build ./...

# ---- Web 前端（web/）：质量门禁并入 make check，构建产物经 web/scripts/sync-embed.mjs 同步到 Go embed 目录 ----
web-install:
	npm --prefix web ci

web-type-check:
	npm --prefix web run type-check

web-lint:
	npm --prefix web run lint

web-test:
	npm --prefix web run test

# 构建并同步制品到 internal/adapter/httpapi/webui/dist
web-build:
	npm --prefix web run build:embed

# type-check + lint + 单测 + 构建（含 embed 同步）
web-check: web-type-check web-lint web-test web-build

web-dev:
	npm --prefix web run dev

# 默认用 vite preview + 浏览器内 mock API（先 npm --prefix web run build）；设置 METAWEAVE_WEB_URL 可对真实服务运行
web-e2e:
	npm --prefix web run e2e

# 真实后端 E2E：重建专用测试库 schema → migrate → 起真实 Go 服务（JWT + DMS 权限强制）→ seed → Playwright → 停服务。
# 会 DROP SCHEMA，只能指向专用测试库；连接串见 web/e2e-real/run.sh 顶部注释。
web-e2e-real:
	bash web/e2e-real/run.sh

migrate: build
	$(BINARY) migrate

release:
	@test -n "$(VERSION)" || (echo "VERSION 必填，例如 make release VERSION=0.1.0"; exit 1)
	bash deploy/release/build-release.sh $(VERSION)

sbom:
	$(GO) run ./cmd/metaweave-sbom -o dist/sbom.cdx.json -version $${VERSION:-dev}

serve: build
	$(BINARY) serve
