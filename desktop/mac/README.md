# Sub2API 0.2.30 · Apple Silicon

将 Sub2API.app 拖入 Applications，打开后等待菜单栏显示 Sub2API。首次登录用 admin@sub2api.local，在菜单中复制随机初始密码，登录后请修改。重启后菜单仍只提供初始密码。

服务仅监听本机，默认使用 8080、25432、26379，端口占用时顺延。退出请使用菜单栏「退出并停止服务」。完全退出后可备份整个 `~/Library/Application Support/Sub2API` 目录。目录包含数据库和明文密钥，请勿分享。独立数据目录不会自动迁移已有服务器。

仅做了临时签名，未经 Apple 公证。部署目标 macOS 13+。内含 PostgreSQL 17.12 和 Redis 7.2.12。

## 构建

在仓库根目录准备 work/trial/sub2api（上游 08c10ae 的 darwin arm64 embed 产物）。在 work 下解压 npm pack @embedded-postgres/darwin-arm64@17.12.0-beta.19，并运行 node package/scripts/hydrate-symlinks.js。解压 Redis 7.2.12 源码后执行 MACOSX_DEPLOYMENT_TARGET=13.0 make -C redis-7.2.12 MALLOC=libc redis-server。准备 PostgreSQL 17.9 源码中的通用许可证 postgresql-17.9/COPYRIGHT。回到仓库根目录运行 bash desktop/mac/package.sh。
