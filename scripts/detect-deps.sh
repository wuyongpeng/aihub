#!/bin/sh
# 发现本机 Docker 里的 PostgreSQL 和 Redis，并导出网关连接配置。
# 已经设置的 AIGW_DATABASE_DSN、AIGW_REDIS_ADDR 不会被覆盖。
# 标准输出只打印 export 行，说明写到标准错误。
set -eu

note() {
	printf '%s\n' "$*" >&2
}

docker_ready() {
	command -v docker >/dev/null 2>&1 || return 1
	docker info >/dev/null 2>&1
}

container_env() {
	docker inspect -f '{{range .Config.Env}}{{println .}}{{end}}' "$1"
}

env_value() {
	printf '%s\n' "$1" | awk -F= -v key="$2" '$1 == key { sub(/^[^=]*=/, ""); print; exit }'
}

urlencode() {
	if command -v python3 >/dev/null 2>&1; then
		python3 -c 'import sys, urllib.parse; print(urllib.parse.quote(sys.argv[1], safe=""))' "$1"
	else
		printf '%s' "$1"
	fi
}

host_port() {
	# $1 container id, $2 container port such as 5432/tcp
	mapping=$(docker port "$1" "$2" 2>/dev/null | head -n 1 || true)
	[ -n "$mapping" ] || return 1
	host=${mapping%:*}
	port=${mapping##*:}
	case "$host" in
		""|"0.0.0.0"|"::"|"[::]") host=127.0.0.1 ;;
	esac
	printf '%s %s\n' "$host" "$port"
}

container_ip() {
	docker inspect -f '{{range .NetworkSettings.Networks}}{{.IPAddress}}{{end}}' "$1"
}

pick_container() {
	# $1 kind: postgres or redis. Prints "id name state".
	kind=$1
	docker ps -a --format '{{.ID}} {{.Names}} {{.Image}} {{.State}}' | awk -v kind="$kind" '
		function score(name, image, state,    s) {
			s = 0
			if (state == "running") s += 100
			if (name == kind || name ~ ("(^|[-_])" kind "($|[-_])")) s += 20
			if (name ~ /aigw|aihub/) s += 10
			return s
		}
		{
			id = $1
			name = $2
			image = $3
			state = $4
			img = tolower(image)
			if (kind == "postgres" && img !~ /(^|\/)postgres([:@]|$)/ && img !~ /postgres/) next
			if (kind == "redis" && img !~ /(^|\/)redis([:@]|$)/ && img !~ /(^|\/)redis/) next
			if (kind == "redis" && img ~ /exporter|insight|commander/) next
			s = score(name, image, state)
			if (s > best || (s == best && name < best_name)) {
				best = s
				best_id = id
				best_name = name
				best_state = state
			}
		}
		END {
			if (best_id != "") print best_id, best_name, best_state
		}
	'
}

ensure_running() {
	id=$1
	name=$2
	state=$3
	if [ "$state" != "running" ]; then
		note "启动已有容器 $name"
		docker start "$id" >/dev/null
	fi
}

wait_postgres() {
	id=$1
	user=$2
	i=0
	while [ "$i" -lt 30 ]; do
		if docker exec "$id" pg_isready -U "$user" >/dev/null 2>&1; then
			return 0
		fi
		i=$((i + 1))
		sleep 1
	done
	return 1
}

wait_redis() {
	id=$1
	password=$2
	i=0
	while [ "$i" -lt 30 ]; do
		if [ -n "$password" ]; then
			if docker exec "$id" redis-cli -a "$password" --no-auth-warning ping 2>/dev/null | grep -q PONG; then
				return 0
			fi
		elif docker exec "$id" redis-cli ping 2>/dev/null | grep -q PONG; then
			return 0
		fi
		i=$((i + 1))
		sleep 1
	done
	return 1
}

ensure_database() {
	id=$1
	user=$2
	db=$3
	exists=$(docker exec "$id" psql -U "$user" -d postgres -Atc "SELECT 1 FROM pg_database WHERE datname = '$db'" 2>/dev/null || true)
	if [ "$exists" = "1" ]; then
		return 0
	fi
	docker exec "$id" psql -U "$user" -d postgres -c "CREATE DATABASE \"$db\"" >/dev/null
}

detect_postgres() {
	[ -z "${AIGW_DATABASE_DSN:-}" ] || {
		note "保留已设置的 AIGW_DATABASE_DSN"
		return 0
	}
	picked=$(pick_container postgres || true)
	[ -n "$picked" ] || {
		note "没有发现 PostgreSQL 容器，继续使用配置文件里的数据库地址"
		return 0
	}
	id=${picked%% *}
	rest=${picked#* }
	name=${rest%% *}
	state=${rest##* }
	ensure_running "$id" "$name" "$state"
	vars=$(container_env "$id")
	user=$(env_value "$vars" POSTGRES_USER)
	password=$(env_value "$vars" POSTGRES_PASSWORD)
	db=$(env_value "$vars" POSTGRES_DB)
	[ -n "$user" ] || user=postgres
	[ -n "$db" ] || db=$user
	if ! wait_postgres "$id" "$user"; then
		note "PostgreSQL 容器 $name 已找到，但还不能接受连接"
		return 1
	fi
	if [ "$db" != "aigw" ] && ensure_database "$id" "$user" aigw; then
		db=aigw
	fi
	if endpoint=$(host_port "$id" 5432/tcp); then
		host=${endpoint%% *}
		port=${endpoint##* }
	else
		case "$(uname -s)" in
			Linux)
				host=$(container_ip "$id")
				port=5432
				;;
			*)
				note "PostgreSQL 容器 $name 没有映射 5432，宿主机上的网关连不上它"
				return 1
				;;
		esac
	fi
	[ -n "$host" ] || {
		note "PostgreSQL 容器 $name 没有可用地址"
		return 1
	}
	user_q=$(urlencode "$user")
	pass_q=$(urlencode "$password")
	if [ -n "$password" ]; then
		dsn="postgres://${user_q}:${pass_q}@${host}:${port}/${db}?sslmode=disable"
	else
		dsn="postgres://${user_q}@${host}:${port}/${db}?sslmode=disable"
	fi
	note "使用 PostgreSQL 容器 ${name}，${host}:${port}，数据库 ${db}"
	printf 'export AIGW_DATABASE_DSN=%s\n' "$(printf '%s' "$dsn" | sed "s/'/'\\\\''/g; 1s/^/'/; \$s/\$/'/")"
}

redis_password() {
	id=$1
	vars=$(container_env "$id")
	password=$(env_value "$vars" REDIS_PASSWORD)
	if [ -n "$password" ]; then
		printf '%s\n' "$password"
		return 0
	fi
	docker inspect -f '{{range .Config.Cmd}}{{println .}}{{end}} {{range .Args}}{{println .}}{{end}}' "$id" | awk '
		prev == "--requirepass" { print; exit }
		{ prev = $0 }
	'
}

detect_redis() {
	[ -z "${AIGW_REDIS_ADDR:-}" ] || {
		note "保留已设置的 AIGW_REDIS_ADDR"
		return 0
	}
	picked=$(pick_container redis || true)
	[ -n "$picked" ] || {
		note "没有发现 Redis 容器，继续使用配置文件里的 Redis 地址"
		return 0
	}
	id=${picked%% *}
	rest=${picked#* }
	name=${rest%% *}
	state=${rest##* }
	ensure_running "$id" "$name" "$state"
	password=$(redis_password "$id" || true)
	if ! wait_redis "$id" "$password"; then
		note "Redis 容器 $name 已找到，但还不能接受连接"
		return 1
	fi
	if endpoint=$(host_port "$id" 6379/tcp); then
		host=${endpoint%% *}
		port=${endpoint##* }
	else
		case "$(uname -s)" in
			Linux)
				host=$(container_ip "$id")
				port=6379
				;;
			*)
				note "Redis 容器 $name 没有映射 6379，宿主机上的网关连不上它"
				return 1
				;;
		esac
	fi
	[ -n "$host" ] || {
		note "Redis 容器 $name 没有可用地址"
		return 1
	}
	note "使用 Redis 容器 ${name}，${host}:${port}"
	printf 'export AIGW_REDIS_ADDR=%s\n' "'${host}:${port}'"
	if [ -z "${AIGW_REDIS_PASSWORD+x}" ] && [ -n "$password" ]; then
		pass_q=$(printf '%s' "$password" | sed "s/'/'\\\\''/g")
		printf "export AIGW_REDIS_PASSWORD='%s'\n" "$pass_q"
	fi
}

if ! docker_ready; then
	note "Docker 不可用，继续使用配置文件里的数据库和 Redis 地址"
	exit 0
fi

detect_postgres
detect_redis
