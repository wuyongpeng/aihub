# 运行

## 对外基址

`server.public_base_url` 或环境变量 `AIGW_PUBLIC_BASE_URL`。接入端点接口在配置了它时用来源 `config`，否则用当前请求的 Host，来源 `request_host`。复制出来的地址应能直接访问对应的数据面路径。

## Redis 降级

限流和熔断依赖 Redis。Redis 不可用时限流放行，健康检查把状态标成 `degraded`，数据库不可用时标成 `error`。用量队列不经过 Redis。

## 退出

进程收到 SIGINT 或 SIGTERM 后停止接收新连接，并等待 `server.shutdown_timeout`。用量队列在关闭前尽量刷完。

## 价格缓存

模型路由和当前价格缓存在进程内，时长是 `catalog_cache_ttl`，默认约 5 秒。保存新价格后，新请求最多约 5 秒生效。缓存按请求开始时间锁定版本，进行中的请求不改价。

## 一键部署

新环境执行 `scripts/deploy.sh`。`--check` 只校验。脚本会构建管理后台和网关，自动使用已有的 PostgreSQL、Redis 容器。没有可用 Redis 时，部署会启动只监听 `127.0.0.1` 的容器 `aihub-redis`。本地没有镜像时会先拉取 `redis:7`，进度显示在终端里。拉取超过 180 秒会停止并报错。缺少管理员时用 `ADMIN_PASSWORD` 创建。密钥从环境变量或仓库根目录的 `.env` 读取。`.env` 不提交到 git。缺少 `.env` 时，脚本会先沿用已有的 `dev/deploy.env`，否则从 `deploy.env.example` 生成，并要求先填写再继续。`AIGW_SES_*` 和 `AIGW_EMAIL_CODE_*` 写进 `.env` 后，执行 `scripts/deploy.sh --restart` 就会生效。当前 shell 里已经 export 的同名变量优先。仓库里的演示密钥会被拒绝。

## 依赖发现

`scripts/deploy.sh` 在 Redis 端口不通时会启动容器 `aihub-redis`。`--check` 只提示，不创建容器。已经设置且连不上的 `AIGW_REDIS_ADDR` 不会被改掉。`scripts/serve.sh` 和 `make run` 启动前会查看本机 Docker。已有 PostgreSQL 容器时使用该容器，已有 Redis 容器时使用该容器。停止的容器会先启动。容器没有把端口映射到宿主机时，Linux 上改用容器地址；其他系统会报错，因为宿主机进程连不上未映射的端口。显式设置的 `AIGW_DATABASE_DSN`、`AIGW_REDIS_ADDR` 优先。

## 数据库

迁移在 `migrations/`，并复制到 `internal/store/migrations` 供进程嵌入。`001` 是初始结构，`002` 只加列和 `audit_logs`，不删除列，不改历史费用。`006` 去掉项目表：演示令牌、终端用户、会话和调用记录会删除，归属改到登录账号。已有库启动时会自动补未执行的迁移。空库重建用 `scripts/rebuild-db.sh`，它会删掉并重建数据库，先停掉网关。

## 验证码登录

验证码登录依赖 `AIGW_SES_SECRET_ID`、`AIGW_SES_SECRET_KEY`、`AIGW_SES_REGION`、`AIGW_SES_FROM_EMAIL`、`AIGW_SES_FROM_NAME` 和 `AIGW_SES_TEMPLATE_ID`。这些变量写在 `.env` 里，改完后执行 `scripts/deploy.sh --restart`。腾讯云 SES 需先验证发信域名，控制台模板的变量名是 `code`。未配置这些变量时，验证码登录不可用，用户名密码登录仍可用。

## 超时

供应商超时在接口里用秒，库里用毫秒。每一项必须大于 0 且不超过 600 秒，不要求一项比另一项更大。连接测试对 Base URL 发 GET，任何 HTTP 响应都算可达，网络错误算失败，不修改启用状态。
