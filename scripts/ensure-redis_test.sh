#!/bin/sh
set -eu
ROOT=$(CDPATH= cd -- "$(dirname "$0")/.." && pwd)
TMP=$(mktemp -d)
trap 'rm -rf "$TMP"; if [ -n "${listen_pid:-}" ]; then kill "$listen_pid" 2>/dev/null || true; fi' EXIT

# 指定地址已经能连上时，脚本不应创建容器。
ready_port=$(python3 - <<'PY'
import socket
s = socket.socket()
s.bind(("127.0.0.1", 0))
print(s.getsockname()[1])
s.close()
PY
)
python3 - "$ready_port" <<'PY' &
import socket, sys, time
s = socket.socket()
s.setsockopt(socket.SOL_SOCKET, socket.SO_REUSEADDR, 1)
s.bind(("127.0.0.1", int(sys.argv[1])))
s.listen(1)
time.sleep(8)
PY
listen_pid=$!
sleep 0.2

cat > "$TMP/docker" <<'EOF'
#!/bin/sh
echo "docker $*" >> "$DOCKER_LOG"
exit 1
EOF
chmod +x "$TMP/docker"
DOCKER_LOG="$TMP/docker.log"
export DOCKER_LOG
: > "$DOCKER_LOG"
if ! PATH="$TMP:$PATH" AIGW_REDIS_ADDR="127.0.0.1:${ready_port}" sh "$ROOT/scripts/ensure-redis.sh"; then
	echo "open redis port should succeed" >&2
	exit 1
fi
if [ -s "$DOCKER_LOG" ]; then
	echo "did not expect docker calls when redis is already reachable" >&2
	exit 1
fi
kill "$listen_pid"
wait "$listen_pid" 2>/dev/null || true
listen_pid=""

cat > "$TMP/docker" <<'EOF'
#!/bin/sh
echo "docker $*" >> "$DOCKER_LOG"
case "$1" in
  info) exit 0 ;;
  image) exit 0 ;;
  pull) exit 0 ;;
  inspect) exit 1 ;;
  run)
    port=""
    prev=""
    for arg in "$@"; do
      if [ "$prev" = "-p" ]; then
        port=${arg#127.0.0.1:}
        port=${port%%:*}
        printf '%s\n' "$port" > "$REDIS_PORT_FILE"
      fi
      prev=$arg
    done
    python3 - "$port" <<'PY' &
import socket, sys, time
s = socket.socket()
s.setsockopt(socket.SOL_SOCKET, socket.SO_REUSEADDR, 1)
s.bind(("127.0.0.1", int(sys.argv[1])))
s.listen(8)
time.sleep(20)
PY
    echo $! > "$LISTEN_PID_FILE"
    exit 0
    ;;
  port) printf '127.0.0.1:%s\n' "$(cat "$REDIS_PORT_FILE")" ;;
  exec) printf 'PONG\n' ;;
  *) exit 1 ;;
esac
EOF
chmod +x "$TMP/docker"
LISTEN_PID_FILE="$TMP/listen.pid"
REDIS_PORT_FILE="$TMP/redis.port"
export LISTEN_PID_FILE REDIS_PORT_FILE
: > "$DOCKER_LOG"

missing_port=$(python3 - <<'PY'
import socket
s = socket.socket()
s.bind(("127.0.0.1", 0))
print(s.getsockname()[1])
s.close()
PY
)
check_err="$TMP/check.err"
if ! PATH="$TMP:$PATH" AIGW_REDIS_ADDR= ENSURE_REDIS_DEFAULT="127.0.0.1:${missing_port}" sh "$ROOT/scripts/ensure-redis.sh" --check >"$TMP/check.out" 2>"$check_err"; then
	echo "check should succeed when docker can start redis" >&2
	cat "$check_err" >&2
	exit 1
fi
grep -q '正式部署时会启动容器 aihub-redis' "$check_err"
if grep -q 'docker run' "$DOCKER_LOG"; then
	echo "check must not start redis" >&2
	exit 1
fi

out=$(PATH="$TMP:$PATH" AIGW_REDIS_ADDR= ENSURE_REDIS_DEFAULT="127.0.0.1:${missing_port}" sh "$ROOT/scripts/ensure-redis.sh")
printf '%s\n' "$out" | grep -q "export AIGW_REDIS_ADDR='127.0.0.1:$(cat "$REDIS_PORT_FILE")'"
grep -q 'docker run' "$DOCKER_LOG"
if [ -f "$LISTEN_PID_FILE" ]; then
	kill "$(cat "$LISTEN_PID_FILE")" 2>/dev/null || true
fi

echo "ensure-redis ok"
