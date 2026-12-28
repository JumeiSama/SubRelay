# SubRelay · Windows x64

## 运行

本版未签署 Windows 发布者证书。请使用本仓库正式 Release 的完整 ZIP。

1. 在 Windows 10 或 11 x64 上完整解压 ZIP，保留 `SubRelay.exe`、DLL 和 `resources` 的相对位置。用普通用户启动 `SubRelay.exe`。首次运行需要初始化数据库。
2. 默认数据目录为 `%LOCALAPPDATA%\SubRelay`，升级时退出旧版、解压新包再运行。关闭窗口会保留网关。双击系统托盘图标可唤回控制台，右键菜单可以打开数据目录、查看 GitHub 最新发布或退出 SubRelay。
3. 默认网关在 `127.0.0.1:8080`，数据库和 Redis 只绑定本机。端口占用时顺延，客户端以侧栏显示的地址为准。

需要 .NET Framework 4.8、[WebView2 Evergreen 运行时](https://developer.microsoft.com/microsoft-edge/webview2/) 和 [Microsoft Visual C++ x64 运行库](https://learn.microsoft.com/zh-cn/cpp/windows/latest-supported-vc-redist)。缺少后两项时启动器会提示。启动阶段和错误类型写入数据目录的 `desktop.log`。

## 从 Mac 迁移

1. 在同版本的 Mac 版（从 0.4.0 起支持迁移）打开侧栏「备份与迁移」，输入两次迁移密码，点击「导出加密备份」。将保存的 `.subrelay` 文件复制到 Windows，单独保管密码。
2. 在 Windows 版打开「备份与迁移 → 恢复备份」，选择文件并输入同一密码。确认恢复后核对账号、订阅和端口数量。
3. 在系统托盘右键选择「退出 SubRelay」，再重新打开。检查账号、分组、节点和 API 密钥。需要回退时可选「切回上一份数据」，再次完全退出并打开。

恢复会切换到另一份数据，原有数据单独保留。文件上限 64 MiB，迁移密码为 8 至 256 个字符，忘记密码后须从原机重新导出。迁移包不含使用历史、日志或缓存。请勿跨系统直接复制 PostgreSQL 的 `db` 目录，也不要将数据目录或迁移包上传至公开仓库。

## 停用节点

打开「IP管理」，在代理列表中勾选一个或多个订阅托管节点，点击「停用选中节点」并确认。账号、备用代理或回退记录仍在使用的节点会保留，普通代理不受影响。需要恢复时在原订阅的「选择节点」中重新启用。

## 构建完整 ZIP

在仓库根目录使用 Go 1.27.5、Node、pnpm 9、npm、Python 3.9+ 及下方对应平台的编译环境，运行以下命令。

```sh
pnpm --dir frontend install --frozen-lockfile
npm --prefix glass ci
python3 desktop/windows/package.py
```

Windows 可将 `python3` 换成 `python`。输出位于 `work/release-23/`。已生成同一提交的 Mac 桌面 Web 资源时可传入 `--reuse-web`。脚本按固定摘要缓存 [PostgreSQL 17.12](https://www.npmjs.com/package/@embedded-postgres/windows-x64/v/17.12.0-beta.19)、[Redis Windows 7.2.12](https://github.com/redis-windows/redis-windows/releases/tag/7.2.12) 和 [Mihomo v1.19.35](https://github.com/MetaCubeX/mihomo/tree/v1.19.35)，将运行文件和许可放入独立的发布目录。不会读取本机账号数据。

## 编译启动器

在仓库根目录运行。Windows 需要 Python 3.9+ 和 .NET Framework 4.8，脚本调用 Framework64 中的 C# 编译器。交叉编译需要 Python 3.9+ 和 .NET 8 Runtime。两种方式均从固定版本的官方 NuGet 包提取 WebView2，按 SHA-256 校验并复用 `work/win-launcher` 下的依赖缓存。

```powershell
python desktop/windows/build-launcher.py --output work/windows/SubRelay
```

启动器需要以下相对路径。服务端按 Windows AMD64、`CGO_ENABLED=0` 和构建标签 `embed,timetzdata` 编译，嵌入桌面模式前端。

```text
SubRelay.exe
Microsoft.Web.WebView2.Core.dll
Microsoft.Web.WebView2.WinForms.dll
WebView2Loader.dll
WebView2-LICENSE.txt
resources/
  sub2api.exe
  mihomo.exe
  pricing.json
  pg/bin/{initdb,pg_ctl,postgres}.exe 及 PostgreSQL 的库和 share 目录
  redis/redis-server.exe 及 MSYS2 运行库
```

## Windows 冒烟测试

将完整 ZIP 解压到 `work/windows/`，使用隔离的空目录，不接触现有用户数据。测试会验证 WebView2 控制台加载、网关会话、实际 Mihomo 监听、批量停用的绑定保护、加密导出恢复、进程重启后账号分组和端口绑定。缺少图形环境时可用 `--smoke-headless` 跳过 WebView2 测试。

```powershell
$env:SUB2API_HOME = Join-Path $env:TEMP ("SubRelay smoke " + [guid]::NewGuid())
$p = Start-Process .\work\windows\SubRelay\SubRelay.exe -ArgumentList '--smoke-test' -PassThru
if (!$p.WaitForExit(360000)) { $p.Kill(); throw "SubRelay startup timeout" }
Get-Content (Join-Path $env:SUB2API_HOME 'desktop.log')
if ($p.ExitCode -ne 0) { throw "SubRelay exited with code $($p.ExitCode)" }
Remove-Item Env:SUB2API_HOME
```

使用 GitHub Actions 的「SubRelay Windows x64」测试时，填入本仓库 Release 草稿中 ZIP 的附件 ID 和 SHA-256。若要验证跨系统恢复，可在 Mac 上运行 `python3 desktop/windows/make-mac-fixture.py /Volumes/SubRelay/SubRelay.app`，将脚本生成的模拟 JSON 用于 `mac_sample`。脚本创建独立临时账号库，使用本机模拟节点。工作流输入会被记录，禁止提交真实备份或密码。
