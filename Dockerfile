# syntax=docker/dockerfile:1

# Trace — local-first project graph CLI + MCP.
# trace requires CGO (tree-sitter analyzers); trace-mcp is pure Go.
# Targets: trace (default), trace-mcp

FROM golang:1.26-bookworm AS builder
RUN apt-get update && apt-get install -y --no-install-recommends \
    gcc g++ git ca-certificates \
    && rm -rf /var/lib/apt/lists/*

WORKDIR /src

COPY go.mod go.sum ./
RUN go mod download

COPY . .

ARG VERSION=0.0.0-dev
RUN --mount=type=cache,target=/go/pkg/mod \
    --mount=type=cache,target=/root/.cache/go-build \
    CGO_ENABLED=1 go build -trimpath -ldflags="-s -w -X github.com/mrchatam/Trace/internal/buildmeta.Version=${VERSION}" -o /out/trace ./cmd/trace && \
    CGO_ENABLED=0 go build -trimpath -ldflags="-s -w -X github.com/mrchatam/Trace/internal/buildmeta.Version=${VERSION}" -o /out/trace-mcp ./cmd/trace-mcp

FROM debian:bookworm-slim AS trace
RUN apt-get update && apt-get install -y --no-install-recommends ca-certificates \
    && rm -rf /var/lib/apt/lists/*
COPY --from=builder /out/trace /usr/local/bin/trace
ENTRYPOINT ["trace"]
CMD ["--help"]

FROM debian:bookworm-slim AS trace-mcp
RUN apt-get update && apt-get install -y --no-install-recommends ca-certificates \
    && rm -rf /var/lib/apt/lists/*
COPY --from=builder /out/trace-mcp /usr/local/bin/trace-mcp
ENTRYPOINT ["trace-mcp"]
