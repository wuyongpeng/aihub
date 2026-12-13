#!/bin/sh
# 部署时保证本机有可用的 Redis。
# 已经能连上的 Redis 不改动。没有 Redis 时，用 Docker 启动容器 aihub-redis，只映射到 127.0.0.1。
# --check 只判断，不创建容器。
# 标准输出只打印需要新增的 export 行，说明写到标准错误。
set -eu

note() {
	printf '%s\n' "$*" >&2
}

MODE=start
case "${1:-}" in
	"") ;;
	--check) MODE=check ;;
	*)
		note "未知参数：$1"
		exit 2
		;;
esac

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
	note "需要 python3 或 nc，用来检查 Redis 端口"
	return 1
}

run_with_timeout() {
	seconds=$1
	shift
	"$@" &
	pid=$!
	elapsed=0
	while kill -0 "$pid" 2>/dev/null; do
		if [ "$elapsed" -ge "$seconds" ]; then
			kill "$pid" 2>/dev/null || true
			wait "$pid" 2>/dev/null || true
			return 124
		fi
		elapsed=$((elapsed + 1))
		sleep 1
	done
	status=0
	wait "$pid" || status=$?
	return "$status"
}

docker_ready() {
	command -v docker >/dev/null 2>&1 || return 1
	run_with_timeout 20 docker info >/dev/null 2>&1
}

split_addr() {
	addr=$1
	host=${addr%%:*}
	port=${addr##*:}
	[ "$host" != "$port" ] || port=6379
	printf '%s %s\n' "$host" "$port"
}

redis_addr=${AIGW_REDIS_ADDR:-${ENSURE_REDIS_DEFAULT:-127.0.0.1:6379}}
endpoint=$(split_addr "$redis_addr")
redis_host=${endpoint%% *}
redis_port=${endpoint##* }

if port_open "$redis_host" "$redis_port"; then
	exit 0
fi

# 用户已经指定了 Redis 地址时，不另起一个本地容器覆盖它。
if [ -n "${AIGW_REDIS_ADDR:-}" ]; then
	note "Redis ${redis_host}:${redis_port} 连不上"
	exit 1
fi

note "Redis ${redis_host}:${redis_port} 现在连不上，准备用 Docker 启动"
if ! docker_ready; then
	note "没有可用的 Redis，而且 Docker 在 20 秒内没有响应"
	exit 1
fi

if [ "$MODE" = "check" ]; then
	note "没有发现可用的 Redis。正式部署时会启动容器 aihub-redis"
	exit 0
fi

image=${AIGW_REDIS_IMAGE:-redis:7}
name=aihub-redis

if docker inspect "$name" >/dev/null 2>&1; then
	existing=$(docker inspect -f '{{.Config.Image}}' "$name")
	case "$existing" in
		*redis*) ;;
		*)
			note "容器 ${name} 已存在，但镜像是 ${existing}，不能当作 Redis 使用"
			exit 1
			;;
	esac
	note "启动已有容器 ${name}"
	docker start "$name" >/dev/null
else
	host_port=6379
	while port_open 127.0.0.1 "$host_port"; do
		host_port=$((host_port + 1))
		if [ "$host_port" -gt 6479 ]; then
			note "6379 到 6479 都被占用，无法给 Redis 分配端口"
			exit 1
		fi
	done
	note "没有发现 Redis，启动容器 ${name}，镜像 ${image}，端口 127.0.0.1:${host_port}"
	if ! docker image inspect "$image" >/dev/null 2>&1; then
		note "本地没有镜像 ${image}，开始拉取。网络慢时可能要几分钟"
		if ! run_with_timeout 180 docker pull "$image"; then
			note "拉取 ${image} 失败或超过 180 秒。可先手动执行：docker pull ${image}"
			exit 1
		fi
	fi
	if ! run_with_timeout 60 docker run -d --name "$name" --restart unless-stopped -p "127.0.0.1:${host_port}:6379" "$image" >/dev/null; then
		note "启动 Redis 容器失败。请确认 Docker 能使用镜像 ${image}"
		exit 1
	fi
fi

mapping=$(docker port "$name" 6379/tcp 2>/dev/null | head -n 1 || true)
if [ -z "$mapping" ]; then
	note "容器 ${name} 没有映射 6379"
	exit 1
fi
mapped_host=${mapping%:*}
mapped_port=${mapping##*:}
case "$mapped_host" in
	""|"0.0.0.0"|"::"|"[::]") mapped_host=127.0.0.1 ;;
esac

i=0
while [ "$i" -lt 30 ]; do
	if docker exec "$name" redis-cli ping 2>/dev/null | grep -q PONG && port_open "$mapped_host" "$mapped_port"; then
		note "Redis 已就绪，${mapped_host}:${mapped_port}"
		printf "export AIGW_REDIS_ADDR='%s:%s'\n" "$mapped_host" "$mapped_port"
		exit 0
	fi
	i=$((i + 1))
	sleep 1
done

note "Redis 容器 ${name} 已启动，但 ${mapped_host}:${mapped_port} 还不能连接"
exit 1
