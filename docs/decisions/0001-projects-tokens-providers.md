# 统一 Project、Token、Provider 命名

控制台对象改成 Project、Token、Provider。表、管理路径和外键跟着改：`projects`、`tokens`、`providers`，路径 `/admin/api/projects` 和 `/admin/api/tokens`。

数据面协议名保持不变：`invalid_api_key`、`Authorization`、`x-api-key`。供应商密钥不叫 `api_key`，以免和令牌混在一起，库列是 `upstream_key_enc`。

旧库不手改。改的是初始迁移，空库用重建脚本迁移。
