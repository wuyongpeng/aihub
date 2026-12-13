#!/bin/sh
# 新环境一键部署：先校验，再构建、发现 Docker 依赖、创建管理员并启动网关。
# 用法：
#   scripts/deploy.sh --check
#   scripts/deploy.sh
#   scripts/deploy.sh --restart
set -eu

ROOT=$(CDPATH= cd -- "$(dirname "$0")/.." && pwd)
cd "$ROOT"
mkdir -p dev
if [ ! -f dev/deploy.env ] && [ -f deploy.env.example ]; then
	cp deploy.env.example dev/deploy.env
	echo "已生成 dev/deploy.env。请填写 AIGW_MASTER_KEY、AIGW_COOKIE_SECRET 和 ADMIN_PASSWORD 后再执行。" >&2
	exit 1
fi

MODE=deploy
case "${1:-}" in
	"") ;;
	--check) MODE=check ;;
	--restart) MODE=restart ;;
	-h|--help)
		cat <<'EOF'
用法：
  scripts/deploy.sh --check    只做校验
  scripts/deploy.sh            校验、构建并启动
  scripts/deploy.sh --restart  校验、构建，并重启本脚本启动的网关

需要先设置：
  AIGW_MASTER_KEY
  AIGW_COOKIE_SECRET
也可以把它们写进 dev/deploy.env。
首次部署还要设置 ADMIN_PASSWORD，用来创建管理员。
EOF
		exit 0
		;;
	*)
		echo "未知参数：$1" >&2
		exit 2
		;;
esac

fail() {
	echo "校验失败：$*" >&2
	exit 1
}

ok() {
	echo "通过：$*"
}

warn() {
	echo "注意：$*" >&2
}

load_env_file() {
	file=$1
	[ -f "$file" ] || return 0
	while IFS= read -r line || [ -n "$line" ]; do
		case "$line" in
			""|\#*) continue ;;
		esac
		key=${line%%=*}
		value=${line#*=}
		case "$key" in
			AIGW_MASTER_KEY|AIGW_COOKIE_SECRET|AIGW_DATABASE_DSN|AIGW_REDIS_ADDR|AIGW_REDIS_PASSWORD|AIGW_HTTP_ADDR|AIGW_PUBLIC_BASE_URL|ADMIN_USERNAME|ADMIN_PASSWORD)
				eval "current=\${$key-}"
				if [ -z "$current" ]; then
					export "$key=$value"
				fi
				;;
		esac
	done < "$file"
}

version_ge() {
	# $1 actual like 1.26.2 or 25.6.1, $2 minimum major, $3 minimum minor
	actual=$1
	major=${actual%%.*}
	rest=${actual#*.}
	minor=${rest%%.*}
	[ "$major" -gt "$2" ] && return 0
	[ "$major" -eq "$2" ] && [ "$minor" -ge "$3" ] && return 0
	return 1
}

yaml_value() {
	# $1 top-level key, $2 field
	awk -v section="$1" -v field="$2" '
		$0 ~ "^" section ":" { in_section=1; next }
		in_section && $0 ~ "^[^[:space:]]" { exit }
		in_section && $1 == field ":" {
			sub(/^[^:]*:[[:space:]]*/, "")
			gsub(/^"/, "")
			gsub(/"$/, "")
			print
			exit
		}
	' config.yaml
}

port_open() {
	host=$1
	port=$2
	if command -v python3 >/dev/null 2>&1; then
		python3 - "$host" "$port" <<'PY'
import socket, sys
s = socket.socket()
s.settimeout(1)
try:
    s.connect((sys.argv[1], int(sys.argv[2])))
except Exception:
    sys.exit(1)
finally:
    s.close()
PY
		return $?
	fi
	if command -v nc >/dev/null 2>&1; then
		nc -z "$host" "$port" >/dev/null 2>&1
		return $?
	fi
	fail "需要 python3 或 nc，用来检查端口"
}

dsn_host_port() {
	dsn=$1
	rest=${dsn#*@}
	hostport=${rest%%/*}
	host=${hostport%%:*}
	port=${hostport##*:}
	[ "$host" != "$port" ] || port=5432
	printf '%s %s\n' "$host" "$port"
}

health_ok() {
	url=$1
	if command -v curl >/dev/null 2>&1; then
		curl -fsS -m 2 "$url" >/dev/null 2>&1
		return $?
	fi
	return 1
}

load_env_file dev/deploy.env

echo "开始校验"

command -v go >/dev/null 2>&1 || fail "没有找到 go。需要 Go 1.25 或更高版本"
go_version=$(go env GOVERSION 2>/dev/null || go version | awk '{print $3}')
go_version=${go_version#go}
version_ge "$go_version" 1 25 || fail "Go 版本是 ${go_version}，需要 1.25 或更高"
ok "Go ${go_version}"

command -v node >/dev/null 2>&1 || fail "没有找到 node。构建管理后台需要 Node 20 或更高版本"
command -v npm >/dev/null 2>&1 || fail "没有找到 npm"
node_version=$(node -p 'process.versions.node')
version_ge "$node_version" 20 0 || fail "Node 版本是 ${node_version}，需要 20 或更高"
ok "Node ${node_version}"

[ -f config.yaml ] || fail "缺少 config.yaml"
[ -f go.mod ] || fail "当前目录不是项目根目录"
[ -x scripts/detect-deps.sh ] || fail "缺少 scripts/detect-deps.sh"
[ -x scripts/ensure-redis.sh ] || fail "缺少 scripts/ensure-redis.sh"
ok "项目文件齐全"

[ -n "${AIGW_MASTER_KEY:-}" ] || fail "没有设置 AIGW_MASTER_KEY。请先 export，或写入 dev/deploy.env"
[ -n "${AIGW_COOKIE_SECRET:-}" ] || fail "没有设置 AIGW_COOKIE_SECRET。请先 export，或写入 dev/deploy.env"
[ "$AIGW_MASTER_KEY" != "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef" ] || fail "AIGW_MASTER_KEY 仍是仓库里的演示密钥"
[ "$AIGW_COOKIE_SECRET" != "dev-cookie-secret-change-me" ] || fail "AIGW_COOKIE_SECRET 仍是仓库里的演示密钥"
ok "主密钥和登录密钥已设置"

mock_headers=$(yaml_value proxy forward_mock_headers)
if [ "$mock_headers" = "true" ]; then
	warn "config.yaml 里 proxy.forward_mock_headers 仍是 true，生产环境应改成 false"
fi

detect_out=$(mktemp)
detect_err=$(mktemp)
trap 'rm -f "$detect_out" "$detect_err"' EXIT
if ! scripts/detect-deps.sh >"$detect_out" 2>"$detect_err"; then
	cat "$detect_err" >&2
	fail "Docker 依赖发现失败"
fi
cat "$detect_err"
eval "$(cat "$detect_out")"

dsn=${AIGW_DATABASE_DSN:-$(yaml_value database dsn)}
[ -n "$dsn" ] || fail "没有数据库地址"
db_endpoint=$(dsn_host_port "$dsn")
db_host=${db_endpoint%% *}
db_port=${db_endpoint##* }
port_open "$db_host" "$db_port" || fail "PostgreSQL ${db_host}:${db_port} 连不上"
ok "PostgreSQL ${db_host}:${db_port}"

redis_addr=${AIGW_REDIS_ADDR:-$(yaml_value redis addr)}
[ -n "$redis_addr" ] || fail "没有 Redis 地址"
redis_host=${redis_addr%%:*}
redis_port=${redis_addr##*:}
[ "$redis_host" != "$redis_port" ] || redis_port=6379
if port_open "$redis_host" "$redis_port"; then
	ok "Redis ${redis_host}:${redis_port}"
else
	ensure_flag=""
	[ "$MODE" = "check" ] && ensure_flag=--check
	ensure_out=$(mktemp)
	ensure_err=$(mktemp)
	if ! scripts/ensure-redis.sh $ensure_flag >"$ensure_out" 2>"$ensure_err"; then
		cat "$ensure_err" >&2
		rm -f "$ensure_out" "$ensure_err"
		fail "Redis 不可用"
	fi
	cat "$ensure_err"
	eval "$(cat "$ensure_out")"
	rm -f "$ensure_out" "$ensure_err"
	if [ -n "${AIGW_REDIS_ADDR:-}" ]; then
		redis_addr=$AIGW_REDIS_ADDR
		redis_host=${redis_addr%%:*}
		redis_port=${redis_addr##*:}
	fi
	if port_open "$redis_host" "$redis_port"; then
		ok "Redis ${redis_host}:${redis_port}"
	elif [ "$MODE" = "check" ]; then
		ok "部署时会启动 Redis"
	else
		fail "Redis ${redis_host}:${redis_port} 连不上"
	fi
fi

listen_addr=${AIGW_HTTP_ADDR:-$(yaml_value server addr)}
[ -n "$listen_addr" ] || listen_addr=:8080
listen_port=${listen_addr##*:}
health_url="http://127.0.0.1:${listen_port}/healthz"

if [ "$MODE" = "check" ]; then
	if port_open 127.0.0.1 "$listen_port"; then
		if health_ok "$health_url"; then
			ok "端口 ${listen_port} 上已有网关在运行"
		else
			fail "端口 ${listen_port} 已被占用，而且 /healthz 不正常"
		fi
	else
		ok "端口 ${listen_port} 空闲"
	fi
	echo "校验完成"
	exit 0
fi

echo "开始构建"
(
	cd web
	npm install
	npm run build
)
rm -rf internal/webui/dist
mkdir -p internal/webui/dist
cp -R web/dist/. internal/webui/dist/
[ -f internal/webui/dist/index.html ] || fail "管理后台构建失败，缺少 index.html"
mkdir -p bin
go build -o bin/gateway ./cmd/gateway
ok "已生成 bin/gateway"

admin_user=${ADMIN_USERNAME:-admin}
admin_exists=""
if command -v psql >/dev/null 2>&1; then
	admin_exists=$(psql "$dsn" -Atc "SELECT 1 FROM admin_users WHERE username = '${admin_user}'" 2>/dev/null || true)
fi
if [ "$admin_exists" != "1" ]; then
	[ -n "${ADMIN_PASSWORD:-}" ] || fail "还没有管理员 ${admin_user}。请设置 ADMIN_PASSWORD 后再执行"
	bin/gateway admin create-user -config config.yaml -username "$admin_user" -password "$ADMIN_PASSWORD"
	ok "管理员 ${admin_user} 已就绪"
else
	ok "管理员 ${admin_user} 已存在，密码保持不变"
fi

mkdir -p dev
pid_file=dev/gateway.pid
log_file=dev/gateway.log

if port_open 127.0.0.1 "$listen_port"; then
	if [ "$MODE" = "restart" ] && [ -f "$pid_file" ]; then
		old_pid=$(cat "$pid_file")
		if kill -0 "$old_pid" 2>/dev/null; then
			kill "$old_pid"
			i=0
			while port_open 127.0.0.1 "$listen_port" && [ "$i" -lt 20 ]; do
				i=$((i + 1))
				sleep 1
			done
		fi
	fi
fi

if port_open 127.0.0.1 "$listen_port"; then
	if health_ok "$health_url"; then
		fail "端口 ${listen_port} 上已有网关。要重启本脚本启动的进程，使用 scripts/deploy.sh --restart"
	fi
	fail "端口 ${listen_port} 已被其他进程占用"
fi

nohup bin/gateway -config config.yaml >>"$log_file" 2>&1 &
echo $! > "$pid_file"

i=0
while [ "$i" -lt 30 ]; do
	if health_ok "$health_url"; then
		echo "部署完成：${health_url}"
		echo "日志：${log_file}"
		exit 0
	fi
	if ! kill -0 "$(cat "$pid_file")" 2>/dev/null; then
		tail -n 40 "$log_file" >&2 || true
		fail "网关进程已退出"
	fi
	i=$((i + 1))
	sleep 1
done

tail -n 40 "$log_file" >&2 || true
fail "网关已启动，但 ${health_url} 在 30 秒内没有通过"
