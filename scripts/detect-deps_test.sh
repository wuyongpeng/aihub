#!/bin/sh
set -eu
ROOT=$(CDPATH= cd -- "$(dirname "$0")/.." && pwd)
TMP=$(mktemp -d)
trap 'rm -rf "$TMP"' EXIT

cat > "$TMP/docker" <<'EOF'
#!/bin/sh
cmd=$1
shift
case "$cmd" in
  info) exit 0 ;;
  ps)
    cat <<'LIST'
pg1 demo-postgres postgres:16 running
rd1 demo-redis redis:7 running
LIST
    ;;
  inspect)
    fmt=$2
    id=$3
    case "$fmt" in
      *Config.Env*)
        if [ "$id" = "pg1" ]; then
          printf 'POSTGRES_USER=demo\nPOSTGRES_PASSWORD=s ecret\nPOSTGRES_DB=app\n'
        else
          printf 'REDIS_PASSWORD=redis-pass\n'
        fi
        ;;
      *NetworkSettings*)
        printf '172.18.0.2'
        ;;
      *)
        printf 'redis-server\n'
        ;;
    esac
    ;;
  port)
    id=$1
    if [ "$id" = "pg1" ]; then
      printf '0.0.0.0:15432\n'
    else
      printf '127.0.0.1:16379\n'
    fi
    ;;
  start) exit 0 ;;
  exec)
    id=$1
    shift
    case "$*" in
      *pg_isready*) exit 0 ;;
      *redis-cli*) printf 'PONG\n' ;;
      *"SELECT 1 FROM pg_database"*) printf '1\n' ;;
      *) exit 0 ;;
    esac
    ;;
  *) exit 1 ;;
esac
EOF
chmod +x "$TMP/docker"

out=$(PATH="$TMP:$PATH" AIGW_DATABASE_DSN= AIGW_REDIS_ADDR= sh "$ROOT/scripts/detect-deps.sh")
printf '%s\n' "$out" | grep -q "export AIGW_DATABASE_DSN='postgres://demo:s%20ecret@127.0.0.1:15432/aigw?sslmode=disable'"
printf '%s\n' "$out" | grep -q "export AIGW_REDIS_ADDR='127.0.0.1:16379'"
printf '%s\n' "$out" | grep -q "export AIGW_REDIS_PASSWORD='redis-pass'"

kept=$(PATH="$TMP:$PATH" AIGW_DATABASE_DSN='postgres://kept' AIGW_REDIS_ADDR='redis-kept:6379' sh "$ROOT/scripts/detect-deps.sh")
printf '%s\n' "$kept" | grep -q 'AIGW_DATABASE_DSN' && exit 1 || true
printf '%s\n' "$kept" | grep -q 'AIGW_REDIS_ADDR' && exit 1 || true

cat > "$TMP/docker" <<'EOF'
#!/bin/sh
case "$1" in
  info) exit 1 ;;
  *) exit 1 ;;
esac
EOF
chmod +x "$TMP/docker"
empty=$(PATH="$TMP:$PATH" sh "$ROOT/scripts/detect-deps.sh")
[ -z "$empty" ]

echo "detect-deps ok"
