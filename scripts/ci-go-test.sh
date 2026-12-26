#!/usr/bin/env bash
# Local mirror of the CI "go" job floor — CGO required for tree-sitter.
set -euo pipefail
export CGO_ENABLED=1

echo "ci-go-test: gofmt…"
unformatted="$(gofmt -l internal cmd)"
if [ -n "$unformatted" ]; then
	echo "gofmt needed on:" >&2
	echo "$unformatted" >&2
	exit 1
fi

echo "ci-go-test: go vet…"
go vet ./...

echo "ci-go-test: build trace + trace-mcp…"
go build -o bin/trace ./cmd/trace
go build -o bin/trace-mcp ./cmd/trace-mcp
./bin/trace version

echo "ci-go-test: go test (full suite)…"
go test ./... -count=1 -timeout=15m

echo "ci-go-test: dogfood…"
bash scripts/ci-dogfood.sh ./bin/trace

echo "ci-go-test: OK"
