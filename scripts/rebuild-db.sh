#!/bin/sh
# 从空库重建本地 aigw 数据库，让改名后的初始迁移可以完整执行。
# 不在现有库上改表。执行前请先停掉网关；脚本会断开仍连在 aigw 上的会话。
set -eu

PSQL="${PSQL:-psql}"
if [ -x /opt/homebrew/opt/postgresql@16/bin/psql ]; then
  PSQL="/opt/homebrew/opt/postgresql@16/bin/psql"
fi

"$PSQL" -d postgres -v ON_ERROR_STOP=1 <<'SQL'
SELECT pg_terminate_backend(pid)
FROM pg_stat_activity
WHERE datname = 'aigw' AND pid <> pg_backend_pid();
DROP DATABASE IF EXISTS aigw;
CREATE DATABASE aigw OWNER aigw;
SQL

echo "已重建数据库 aigw。接下来执行 make seed，或启动网关以跑迁移。"
