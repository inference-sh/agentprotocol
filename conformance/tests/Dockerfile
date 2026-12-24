# The Go version go.mod asks for, from the image rather than go.dev: the old
# go1.24.5 tarball then made go download the go.mod toolchain as well, and
# either download failing mid-stream failed CI jobs (2026-09-24).
FROM golang:1.26.11-bookworm AS builder

# The build context is the agentprotocol repository: this module replaces the
# library with the code beside it, so the image tests that code.
COPY . /build
WORKDIR /build/conformance
RUN GOWORK=off go build -o /harness-test .

# -------------------------------------------------------------------
FROM node:22-slim

RUN apt-get update && apt-get install -y \
    curl git jq python3 python3-pip python3-venv bubblewrap unzip \
    ca-certificates \
    && rm -rf /var/lib/apt/lists/*

COPY --from=builder /harness-test /usr/local/bin/harness-test

# belt CLI for --hooks belt mode: tests/fetch-belt.sh downloads the released binary
COPY conformance/tests/belt /usr/local/bin/belt
# The CLI is maku since v1.31 (belt stays an alias); the installers ship both
# names. Without maku on PATH the CLI writes hooks that run belt, which
# testuser cannot fix by linking maku into /usr/local/bin.
RUN ln -s belt /usr/local/bin/maku

# Non-root user (Claude/Codex refuse --dangerously-skip-permissions as root)
RUN useradd -m -s /bin/bash testuser

# npm global installs go to user-writable dir
ENV NPM_CONFIG_PREFIX=/home/testuser/.npm-global
ENV PATH="/home/testuser/.npm-global/bin:/home/testuser/.local/bin:$PATH"

# Package caches at a fixed path, outside the per-harness temp HOME the runner
# creates. Left at their defaults they land under $HOME, so every harness
# downloaded its CLI from scratch and nothing survived the run. docker-compose
# mounts these as named volumes, which is what makes a second run fast.
ENV npm_config_cache=/home/testuser/.cache/npm
ENV PIP_CACHE_DIR=/home/testuser/.cache/pip
ENV UV_CACHE_DIR=/home/testuser/.cache/uv
ENV BUN_INSTALL_CACHE_DIR=/home/testuser/.cache/bun

RUN mkdir -p /home/testuser/.npm-global \
        /home/testuser/.cache/npm /home/testuser/.cache/pip \
        /home/testuser/.cache/uv /home/testuser/.cache/bun \
    && chown -R testuser:testuser /home/testuser

USER testuser

# bun runtime (Oh My Pi requires it), from npm: bun.sh/install downloads
# from GitHub releases, which answered 500/503 for hours on 2026-11-08 and
# failed every image build.
RUN npm install -g --no-fund --no-audit bun && bun --version
ENV PATH="/home/testuser/.bun/bin:$PATH"

WORKDIR /home/testuser

ENTRYPOINT ["harness-test"]
CMD ["--harness", "all", "--mode", "both"]
