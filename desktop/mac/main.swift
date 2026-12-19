import Cocoa

// 由菜单栏进程管理启动脚本，避免关闭浏览器后中断 API 请求。
final class Controller: NSObject, NSApplicationDelegate {
    let item = NSStatusBar.system.statusItem(withLength: NSStatusItem.variableLength)
    let data = FileManager.default.homeDirectoryForCurrentUser.appendingPathComponent("Library/Application Support/Sub2API")
    let service = Process()
    let pipe = Pipe()
    var address: URL?
    var quitting = false

    func applicationDidFinishLaunching(_ note: Notification) {
        // 单独复制图标，避免菜单栏的小尺寸影响 Finder 和系统弹窗中的原图。
        if let icon = NSApp.applicationIconImage?.copy() as? NSImage {
            icon.size = NSSize(width: 20, height: 20)
            item.button?.image = icon
            item.button?.imagePosition = .imageLeading
        }
        item.button?.title = "PortRelay …"
        let menu = NSMenu()
        for (title, action) in [("打开控制台", #selector(showPanel)), ("复制初始密码 · admin@sub2api.local", #selector(password)), ("打开数据目录", #selector(folder)), ("退出并停止服务", #selector(stop))] {
            menu.addItem(withTitle: title, action: action, keyEquivalent: "").target = self
        }
        item.menu = menu
        service.executableURL = URL(fileURLWithPath: "/bin/bash")
        service.arguments = [Bundle.main.resourceURL!.appendingPathComponent("start.sh").path]
        service.standardOutput = pipe
        // 仅在服务健康检查成功后打开浏览器，首次初始化可能需要几十秒。
        pipe.fileHandleForReading.readabilityHandler = { handle in
            let bytes = handle.availableData
            handle.readabilityHandler = nil
            guard let port = Int(String(decoding: bytes, as: UTF8.self).trimmingCharacters(in: .whitespacesAndNewlines)) else { return }
            DispatchQueue.main.async {
                self.address = URL(string: "http://127.0.0.1:\(port)/")
                self.item.button?.title = "PortRelay"
                self.showPanel()
                if !FileManager.default.fileExists(atPath: self.data.appendingPathComponent(".welcomed").path) {
                    let alert = NSAlert()
                    alert.messageText = "PortRelay 已就绪"
                    alert.informativeText = "管理员邮箱为 admin@sub2api.local。点击下方按钮复制随机初始密码，登录后请修改密码。"
                    alert.addButton(withTitle: "复制初始密码")
                    alert.addButton(withTitle: "稍后")
                    NSApp.activate(ignoringOtherApps: true)
                    if alert.runModal() == .alertFirstButtonReturn { self.password() }
                    try? Data().write(to: self.data.appendingPathComponent(".welcomed"))
                }
            }
        }
        service.terminationHandler = { _ in DispatchQueue.main.async {
            if self.quitting { NSApp.reply(toApplicationShouldTerminate: true); return }
            self.item.button?.title = "PortRelay !"
            self.address = nil
            let alert = NSAlert()
            alert.messageText = "服务已停止，请查看数据目录中的 desktop.log"
            alert.runModal()
            self.folder()
            NSApp.terminate(nil)
        }}
        do { try service.run() } catch { NSAlert(error: error).runModal(); stop() }
    }
    @objc func showPanel() { if let url = address { NSWorkspace.shared.open(url) } }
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
let controller = Controller()
app.delegate = controller
app.run()
