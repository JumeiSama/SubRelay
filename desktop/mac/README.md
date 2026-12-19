# PortRelay 0.2.30 · Apple Silicon

将 PortRelay.app 拖入 Applications，打开后等待菜单栏显示 PortRelay。首次登录用 admin@sub2api.local，在菜单中复制随机初始密码，登录后请修改。重启后菜单仍只提供初始密码。

服务仅监听本机，默认使用 8080、25432、26379，端口占用时顺延。退出请使用菜单栏「退出并停止服务」。完全退出后可备份整个 `~/Library/Application Support/Sub2API` 目录。目录包含数据库和明文密钥，请勿分享。独立数据目录不会自动迁移已有服务器。

仅做了临时签名，未经 Apple 公证。部署目标 macOS 13+。内含 PostgreSQL 17.12 和 Redis 7.2.12。

## Mihomo 出口

升级前请退出旧版并备份数据。保留原应用标识与数据目录。首次登录请自行阅读后台合规声明。

1. 打开代理管理，点击「添加订阅」，为每个来源单独命名。可依次添加多个公网 HTTPS Clash YAML 订阅，或粘贴包含 proxies 数组的配置。仅使用可信来源。链接不能重定向，每个来源最多 500 个节点，可同时保留 2000 个端口（含阻断中的端口），暂不支持 Base64 分享链接合集。
2. 在代理表测试延迟与出口 IP。编辑上游账号，选择 M · 开头的代理并保存。需要固定出口的账号都要单独绑定，未绑定的账号仍可以直连。
3. 各链接每 6 小时独立更新，自动更新失败后 15 分钟重试，失败时保留最后一次成功下载的配置。可单独更新、更换来源或删除。旧版单订阅自动迁移为「原有订阅」。同一订阅内同名节点沿用旧绑定，不同订阅的同名节点使用独立端口。删除订阅后，未绑定的端口自动回收，已绑定的端口继续拒绝连接。解除账号和备用引用后，约一分钟内自动回收。重新添加须重新绑定账号，移除的节点拒绝连接。更新期间会重启内核，现有连接会中断。请预留 31000–32999 本地端口。订阅、节点密钥保存在本机数据目录，请勿分享。

内含未修改的 [Mihomo v1.19.35 源码对应版本](https://github.com/MetaCubeX/mihomo/tree/v1.19.35)，许可证 GPLv3。

## 构建

将上游 mihomo-darwin-arm64-v1.19.35.gz 校验 SHA-256（82964a173f0c8741e22cf361dd9b78da1e8840c02ec0a1af6b5aa849a684aed7）并解压为 work/mihomo，赋予执行权限，保存对应 LICENSE 为 work/Mihomo-LICENSE。

在仓库根目录准备 work/trial/sub2api（本分支前端 pnpm 9 构建完成后，在 backend 执行 CGO_ENABLED=0 go build -tags=embed -o ../work/trial/sub2api ./cmd/server）。在 work 下解压 npm pack @embedded-postgres/darwin-arm64@17.12.0-beta.19，并运行 node package/scripts/hydrate-symlinks.js。解压 Redis 7.2.12 源码后执行 MACOSX_DEPLOYMENT_TARGET=13.0 make -C redis-7.2.12 MALLOC=libc redis-server。准备 PostgreSQL 17.9 源码中的通用许可证 postgresql-17.9/COPYRIGHT。回到仓库根目录运行 bash desktop/mac/package.sh。
