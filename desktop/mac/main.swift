import Cocoa
import Sparkle

// 由应用统一管理服务和窗口，菜单栏和 Dock 均可唤回同一控制台。
final class Controller: NSObject, NSApplicationDelegate {
    let item = NSStatusBar.system.statusItem(withLength: NSStatusItem.squareLength)
    let console = Console()
    // 整个应用只保留一个更新会话。Sparkle 安装时会请求正常退出，
    // 由 applicationShouldTerminate 等待 API、Redis 和 PostgreSQL 停止。
    private let updates = SPUStandardUpdaterController(startingUpdater: true, updaterDelegate: nil,
                                                        userDriverDelegate: nil)
    // 与 start.sh 共用数据目录，打开目录时也遵循隔离实例的设置。
    let data = ProcessInfo.processInfo.environment["SUB2API_HOME"].flatMap {
        $0.isEmpty ? nil : URL(fileURLWithPath: $0, isDirectory: true)
    } ?? FileManager.default.homeDirectoryForCurrentUser.appendingPathComponent("Library/Application Support/Sub2API")
    let service = Process()
    let pipe = Pipe()
    var quitting = false
    private let health = NSMenuItem(title: "本地网关启动中…", action: nil, keyEquivalent: "")
    private var healthTimer: Timer?
    private let version: String = {
        let info = Bundle.main.infoDictionary
        let release = info?["CFBundleShortVersionString"] as? String ?? "—"
        let build = info?["CFBundleVersion"] as? String ?? "—"
        return "SubRelay v\(release)（构建 \(build)）"
    }()
    // 会话只用于本次启动的回环地址。禁用持久化缓存与系统代理，避免状态请求外发。
    private let localSession: URLSession = {
        let config = URLSessionConfiguration.ephemeral
        config.connectionProxyDictionary = [:]
        config.urlCache = nil
        config.httpShouldSetCookies = false
        return URLSession(configuration: config)
    }()

    private func monitorGateway(port: Int, session: String) {
        guard let url = URL(string: "http://127.0.0.1:\(port)/api/v1/admin/proxies/mihomo?summary=1") else { return }
        var request = URLRequest(url: url, timeoutInterval: 5)
        request.setValue("Bearer " + session, forHTTPHeaderField: "Authorization")
        let poll = { [weak self] in
            self?.localSession.dataTask(with: request) { [weak self] data, _, _ in
                var status = "网关状态未知"
                if let data, let body = try? JSONSerialization.jsonObject(with: data) as? [String: Any],
                   let summary = body["data"] as? [String: Any], let count = summary["abnormal"] as? Int,
                   let ports = summary["ports"] as? Int, let running = summary["running"] as? Bool {
                    status = "网关运行中 · " + (ports == 0 ? "未启用节点" :
                        (running ? "异常节点 \(count)" : "内核停止 · 异常节点 \(count)"))
                }
                let title = status
                DispatchQueue.main.async {
                    guard let self, !self.quitting else { return }
                    self.health.title = title
                    self.item.button?.toolTip = self.version + "\n" + title
                }
            }.resume()
        }
        _ = poll()
        healthTimer = Timer.scheduledTimer(withTimeInterval: 15, repeats: true) { _ in _ = poll() }
    }

    func applicationDidFinishLaunching(_ note: Notification) {
        console.onCheckForUpdates = { [weak self] in self?.updates.checkForUpdates(nil) }
        installMenus()
        showPanel()
        // 菜单栏只占一个图标的位置。状态提示放在悬停文字里，窗口关闭后仍能唤回。
        let icon = NSApp.applicationIconImage?.copy() as? NSImage
        icon?.size = NSSize(width: 18, height: 18)
        item.button?.image = icon ?? NSImage(systemSymbolName: "network", accessibilityDescription: "SubRelay")
        item.button?.toolTip = "SubRelay 正在启动"
        item.button?.setAccessibilityLabel("SubRelay")
        let menu = NSMenu()
        menu.addItem(withTitle: version, action: nil, keyEquivalent: "")
        menu.addItem(health)
        menu.addItem(.separator())
        menu.addItem(withTitle: "打开控制台", action: #selector(showPanel), keyEquivalent: "").target = self
        addUpdateCheck(to: menu)
        menu.addItem(.separator())
        menu.addItem(withTitle: "退出 SubRelay", action: #selector(stop), keyEquivalent: "").target = self
        item.menu = menu
        service.executableURL = URL(fileURLWithPath: "/bin/bash")
        service.arguments = [Bundle.main.resourceURL!.appendingPathComponent("start.sh").path]
        service.standardOutput = pipe
        // 仅在服务健康检查成功后加载控制台，首次初始化可能需要几十秒。
        pipe.fileHandleForReading.readabilityHandler = { handle in
            let bytes = handle.availableData
            handle.readabilityHandler = nil
            // 启动器只向专用管道写入一行。限定十六进制，防止异常输出进入 WebKit 脚本。
            let fields = String(decoding: bytes, as: UTF8.self).split(whereSeparator: { $0.isWhitespace })
            guard fields.count == 2, let port = Int(fields[0]), fields[1].count == 64,
                  fields[1].allSatisfy({ $0.isHexDigit }) else { return }
            DispatchQueue.main.async {
                guard !self.quitting else { return }
                self.console.connect(port: port, session: String(fields[1]))
                self.monitorGateway(port: port, session: String(fields[1]))
            }
        }
        service.terminationHandler = { process in DispatchQueue.main.async {
            if self.quitting { NSApp.reply(toApplicationShouldTerminate: true); return }
            self.item.button?.toolTip = "SubRelay 已停止"
            let alert = NSAlert()
            if process.terminationStatus == 73 {
                alert.messageText = "数据目录正在使用中"
                alert.informativeText = "请先在菜单栏退出旧版 SubRelay 或 PortRelay，再打开应用。"
                alert.runModal()
                NSApp.terminate(nil)
                return
            }
            alert.messageText = "服务已停止，请查看数据目录中的 desktop.log"
            alert.runModal()
            self.folder()
            NSApp.terminate(nil)
        }}
        do { try service.run() } catch { NSAlert(error: error).runModal(); stop() }
    }
    private func addUpdateCheck(to menu: NSMenu) {
        // 直接使用框架的菜单校验，在安装过程中禁用重复操作。
        menu.addItem(withTitle: "检查更新…", action: #selector(SPUStandardUpdaterController.checkForUpdates(_:)),
                     keyEquivalent: "").target = updates
    }

    @objc private func toggleUpdateChecks(_ sender: NSMenuItem) {
        // Sparkle 持久化开关并重新安排定时检查。后台检查只提示，不自动安装。
        updates.updater.automaticallyChecksForUpdates.toggle()
        sender.state = updates.updater.automaticallyChecksForUpdates ? .on : .off
    }

    // 纯代码 AppKit 应用没有默认的编辑菜单。使用响应链把快捷键转交给当前输入框。
    private func installMenus() {
        let main = NSMenu()
        func submenu(_ name: String) -> NSMenu {
            let menu = NSMenu(title: name)
            main.addItem(withTitle: name, action: nil, keyEquivalent: "").submenu = menu
            return menu
        }
        let application = submenu("SubRelay")
        application.addItem(withTitle: "关于 SubRelay", action: #selector(NSApplication.orderFrontStandardAboutPanel(_:)), keyEquivalent: "").target = NSApp
        addUpdateCheck(to: application)
        let automatic = application.addItem(withTitle: "自动检查更新", action: #selector(toggleUpdateChecks(_:)), keyEquivalent: "")
        automatic.target = self
        automatic.state = updates.updater.automaticallyChecksForUpdates ? .on : .off
        application.addItem(.separator())
        application.addItem(withTitle: "打开控制台", action: #selector(showPanel), keyEquivalent: "0").target = self
        application.addItem(withTitle: "打开数据目录", action: #selector(folder), keyEquivalent: "").target = self
        application.addItem(.separator())
        application.addItem(withTitle: "隐藏 SubRelay", action: #selector(NSApplication.hide(_:)), keyEquivalent: "h")
        application.addItem(withTitle: "退出并停止服务", action: #selector(stop), keyEquivalent: "q").target = self
        let edit = submenu("编辑")
        for (name, selector, key) in [("撤销", "undo:", "z"), ("重做", "redo:", "Z"),
                                      ("剪切", "cut:", "x"), ("复制", "copy:", "c"),
                                      ("粘贴", "paste:", "v"), ("全选", "selectAll:", "a")] {
            edit.addItem(withTitle: name, action: Selector(selector), keyEquivalent: key)
        }
        let windows = submenu("窗口")
        windows.addItem(withTitle: "刷新控制台", action: #selector(Console.reload), keyEquivalent: "r").target = console
        windows.addItem(withTitle: "最小化", action: #selector(NSWindow.performMiniaturize(_:)), keyEquivalent: "m")
        windows.addItem(withTitle: "关闭窗口", action: #selector(NSWindow.performClose(_:)), keyEquivalent: "w")
        NSApp.windowsMenu = windows
        NSApp.mainMenu = main
    }

    func applicationShouldHandleReopen(_ sender: NSApplication, hasVisibleWindows flag: Bool) -> Bool {
        showPanel()
        return false
    }

    @objc func showPanel() { console.show() }
    @objc func folder() { NSWorkspace.shared.open(data) }
    @objc func stop() { NSApp.terminate(nil) }
    // 等待数据库完成检查点后才允许系统结束应用。
    func applicationShouldTerminate(_ sender: NSApplication) -> NSApplication.TerminateReply {
        guard service.isRunning else { return .terminateNow }
        quitting = true
        healthTimer?.invalidate()
        localSession.invalidateAndCancel()
        service.terminate()
        return .terminateLater
    }
}
let app = NSApplication.shared
app.setActivationPolicy(.regular)
let controller = Controller()
app.delegate = controller
app.run()
