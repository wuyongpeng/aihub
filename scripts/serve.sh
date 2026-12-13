#!/bin/sh
# 启动网关。本机若已有 PostgreSQL 或 Redis 容器，自动改用它们。
set -eu
ROOT=$(CDPATH= cd -- "$(dirname "$0")/.." && pwd)
cd "$ROOT"
eval "$(scripts/detect-deps.sh)"
if [ -x bin/gateway ]; then
	exec bin/gateway -config config.yaml
fi
exec go run ./cmd/gateway -config config.yaml
