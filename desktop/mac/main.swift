import Cocoa

// 由应用统一管理服务和窗口，菜单栏和 Dock 均可唤回同一控制台。
final class Controller: NSObject, NSApplicationDelegate {
    let item = NSStatusBar.system.statusItem(withLength: NSStatusItem.variableLength)
    let console = Console()
    // 与 start.sh 共用数据目录，隔离测试或指定目录时不会读取另一套初始密码。
    let data = ProcessInfo.processInfo.environment["SUB2API_HOME"].flatMap {
        $0.isEmpty ? nil : URL(fileURLWithPath: $0, isDirectory: true)
    } ?? FileManager.default.homeDirectoryForCurrentUser.appendingPathComponent("Library/Application Support/Sub2API")
    let service = Process()
    let pipe = Pipe()
    var quitting = false

    func applicationDidFinishLaunching(_ note: Notification) {
        installMenus()
        showPanel()
        // 单独复制图标，避免菜单栏的小尺寸影响 Finder 和系统弹窗中的原图。
        if let icon = NSApp.applicationIconImage?.copy() as? NSImage {
            icon.size = NSSize(width: 20, height: 20)
            item.button?.image = icon
            item.button?.imagePosition = .imageLeading
        }
        item.button?.title = "SubRelay …"
        let menu = NSMenu()
        for (title, action) in [("打开控制台", #selector(showPanel)), ("复制初始密码 · admin@sub2api.local", #selector(password)), ("打开数据目录", #selector(folder)), ("退出并停止服务", #selector(stop))] {
            menu.addItem(withTitle: title, action: action, keyEquivalent: "").target = self
        }
        item.menu = menu
        service.executableURL = URL(fileURLWithPath: "/bin/bash")
        service.arguments = [Bundle.main.resourceURL!.appendingPathComponent("start.sh").path]
        service.standardOutput = pipe
        // 仅在服务健康检查成功后加载控制台，首次初始化可能需要几十秒。
        pipe.fileHandleForReading.readabilityHandler = { handle in
            let bytes = handle.availableData
            handle.readabilityHandler = nil
            guard let port = Int(String(decoding: bytes, as: UTF8.self).trimmingCharacters(in: .whitespacesAndNewlines)) else { return }
            DispatchQueue.main.async {
                guard !self.quitting else { return }
                self.console.connect(port: port)
                self.item.button?.title = "SubRelay"
                if !FileManager.default.fileExists(atPath: self.data.appendingPathComponent(".welcomed").path) {
                    let alert = NSAlert()
                    alert.messageText = "SubRelay 已就绪"
                    alert.informativeText = "管理员邮箱为 admin@sub2api.local。点击下方按钮复制随机初始密码，登录后请修改密码。"
                    alert.addButton(withTitle: "复制初始密码")
                    alert.addButton(withTitle: "稍后")
                    NSApp.activate(ignoringOtherApps: true)
                    if alert.runModal() == .alertFirstButtonReturn { self.password() }
                    try? Data().write(to: self.data.appendingPathComponent(".welcomed"))
                }
            }
        }
        service.terminationHandler = { process in DispatchQueue.main.async {
            if self.quitting { NSApp.reply(toApplicationShouldTerminate: true); return }
            self.item.button?.title = "SubRelay !"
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
    // 纯代码 AppKit 应用没有默认的编辑菜单。使用响应链把快捷键转交给当前输入框。
    private func installMenus() {
        let main = NSMenu()
        func submenu(_ name: String) -> NSMenu {
            let menu = NSMenu(title: name)
            main.addItem(withTitle: name, action: nil, keyEquivalent: "").submenu = menu
            return menu
        }
        let application = submenu("SubRelay")
        application.addItem(withTitle: "打开控制台", action: #selector(showPanel), keyEquivalent: "0").target = self
        application.addItem(withTitle: "复制初始密码", action: #selector(password), keyEquivalent: "").target = self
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
    @objc func password() {
        guard let key = try? String(contentsOf: data.appendingPathComponent("admin.key"), encoding: .utf8) else { return }
        NSPasteboard.general.clearContents()
        NSPasteboard.general.setString(key.trimmingCharacters(in: .newlines), forType: .string)
    }
    @objc func stop() { NSApp.terminate(nil) }
    // 等待数据库完成检查点后才允许系统结束应用。
    func applicationShouldTerminate(_ sender: NSApplication) -> NSApplication.TerminateReply {
        guard service.isRunning else { return .terminateNow }
        quitting = true
        service.terminate()
        return .terminateLater
    }
}
let app = NSApplication.shared
app.setActivationPolicy(.regular)
let controller = Controller()
app.delegate = controller
app.run()
