# 从部署环境文件读取 AIGW_*、ADMIN_USERNAME、ADMIN_PASSWORD。
# 已经在当前环境里设置的同名变量保持不变。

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
			*[!A-Z0-9_]*) continue ;;
			AIGW_*|ADMIN_USERNAME|ADMIN_PASSWORD) ;;
			*) continue ;;
		esac
		eval "current=\${$key-}"
		if [ -z "$current" ]; then
			export "$key=$value"
		fi
	done < "$file"
}
