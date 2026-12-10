GO := go
BINARY := bin/metaweave

.PHONY: help fmt-check vet comment-check test test-integration race build cross-build check serve migrate

help:
	@printf '%s\n' 'Available targets:' '  make fmt-check' '  make vet' '  make comment-check' '  make test' '  make test-integration  # requires METAWEAVE_TEST_DATABASE_URL' '  make race' '  make build' '  make cross-build' '  make check' '  make migrate' '  make serve'

fmt-check:
	@unformatted="$$(gofmt -l cmd internal migrations)"; if [ -n "$$unformatted" ]; then printf 'Files need gofmt:\n%s\n' "$$unformatted"; exit 1; fi

vet:
	$(GO) vet ./...

comment-check:
	$(GO) run ./scripts/commentcheck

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

check: fmt-check vet comment-check test race build
	$(GO) build ./...

migrate: build
	$(BINARY) migrate

serve: build
	$(BINARY) serve
