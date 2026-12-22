import Cocoa
import WebKit

// 只创建一个持久窗口。关窗保留 WebKit 会话及表单，网关进程的生命周期由应用负责。
final class Console: NSObject, WKNavigationDelegate, WKUIDelegate, WKDownloadDelegate {
    let window = NSWindow(contentRect: NSRect(x: 0, y: 0, width: 1320, height: 850),
                          styleMask: [.titled, .closable, .miniaturizable, .resizable],
                          backing: .buffered, defer: false)
    private let web = WKWebView()
    private var origin: URL?
    var onCheckForUpdates: (() -> Void)?

    override init() {
        super.init()
        window.title = "SubRelay"
        window.minSize = NSSize(width: 860, height: 560)
        window.isReleasedWhenClosed = false
        window.center()
        window.setFrameAutosaveName("SubRelayConsole")
        web.navigationDelegate = self
        web.uiDelegate = self
        web.allowsBackForwardNavigationGestures = true

        // 首次初始化数据库需要一些时间，窗口先给出可见反馈，避免误以为没有启动。
        let spinner = NSProgressIndicator()
        spinner.style = .spinning
        spinner.startAnimation(nil)
        let label = NSTextField(labelWithString: "正在启动本地账号池…")
        label.font = .preferredFont(forTextStyle: .headline)
        let stack = NSStackView(views: [spinner, label])
        stack.orientation = .vertical
        stack.spacing = 14
        stack.translatesAutoresizingMaskIntoConstraints = false
        let content = window.contentView!
        content.addSubview(stack)
        NSLayoutConstraint.activate([
            stack.centerXAnchor.constraint(equalTo: content.centerXAnchor),
            stack.centerYAnchor.constraint(equalTo: content.centerYAnchor)
        ])
    }

    func show() {
        if window.isMiniaturized { window.deminiaturize(nil) }
        window.makeKeyAndOrderFront(nil)
        NSApp.activate(ignoringOtherApps: true)
    }

    func connect(port: Int, session: String) {
        guard let url = URL(string: "http://127.0.0.1:\(port)/admin/accounts") else { return }
        origin = url
        // 仅在本次服务的顶层控制台中提供临时凭据。刷新会重新注入，不写入
        // URL、页面资源或持久存储，其他浏览器即使知道端口也不能管理本机数据。
        // 仅注入打包器生成的数字构建号，和“关于”面板使用同一字段。
        let build = Int(Bundle.main.object(forInfoDictionaryKey: "CFBundleVersion") as? String ?? "") ?? 0
        let script = """
        if (location.origin === 'http://127.0.0.1:\(port)') {
            Object.defineProperty(window, '__SUBRELAY_BUILD__', { value: \(build) })
            Object.defineProperty(window, '__SUBRELAY_SESSION__', { value: '\(session)' })
        }
        """
        web.configuration.userContentController.addUserScript(
            WKUserScript(source: script, injectionTime: .atDocumentStart, forMainFrameOnly: true)
        )
        window.contentView = web
        web.load(URLRequest(url: url))
    }

    @objc func reload() {
        if let url = origin, web.url == nil {
            web.load(URLRequest(url: url))
        } else {
            web.reload()
        }
    }

    func webViewWebContentProcessDidTerminate(_ webView: WKWebView) {
        reload()
    }

    // 本地登录态只用于本次启动的端口。网页中的上游授权链接交给默认浏览器，
    // 不允许第三方站点覆盖控制台，也不为任意 URL 调用系统协议处理器。
    func webView(_ webView: WKWebView, decidePolicyFor action: WKNavigationAction,
                 decisionHandler: @escaping (WKNavigationActionPolicy) -> Void) {
        guard let url = action.request.url, let origin else { decisionHandler(.cancel); return }
        // 侧栏只允许本机控制台的主框架请求打开更新窗口。下载地址、安装与
        // 重启均留在原生端，不向网页或局域网网关暴露安装接口。
        if url.absoluteString == "subrelay:check-for-updates" {
            decisionHandler(.cancel)
            let source = action.sourceFrame.securityOrigin
            if action.navigationType == .linkActivated, action.sourceFrame.isMainFrame,
               source.protocol == origin.scheme, source.host == origin.host, source.port == origin.port {
                onCheckForUpdates?()
            }
            return
        }
        if url.scheme == origin.scheme && url.host == origin.host && url.port == origin.port {
            if action.shouldPerformDownload {
                decisionHandler(.download)
            } else if action.targetFrame == nil {
                decisionHandler(.cancel)
                webView.load(action.request)
            } else {
                decisionHandler(.allow)
            }
        } else if action.shouldPerformDownload && (url.scheme == "blob" || url.scheme == "data") {
            decisionHandler(.download)
        } else {
            decisionHandler(.cancel)
            if (action.navigationType == .linkActivated || action.targetFrame == nil),
               ["http", "https"].contains(url.scheme ?? "") {
                NSWorkspace.shared.open(url)
            }
        }
    }

    // WebKit 默认会取消没有 UI 代理的 confirm，导致批量操作点击后毫无反馈。
    // 默认按钮选“取消”，避免在删除多个账号时按回车误操作。
    func webView(_ webView: WKWebView, runJavaScriptConfirmPanelWithMessage message: String,
                 initiatedByFrame frame: WKFrameInfo, completionHandler: @escaping (Bool) -> Void) {
        let alert = NSAlert()
        alert.messageText = message
        alert.addButton(withTitle: "取消")
        alert.addButton(withTitle: "确认")
        alert.beginSheetModal(for: window) { completionHandler($0 == .alertSecondButtonReturn) }
    }

    func webView(_ webView: WKWebView, runJavaScriptAlertPanelWithMessage message: String,
                 initiatedByFrame frame: WKFrameInfo, completionHandler: @escaping () -> Void) {
        let alert = NSAlert()
        alert.messageText = message
        alert.addButton(withTitle: "好")
        alert.beginSheetModal(for: window) { _ in completionHandler() }
    }

    // 账号导入和导出继续使用系统文件面板，敏感文件不自动保存到共享目录。
    func webView(_ webView: WKWebView, runOpenPanelWith parameters: WKOpenPanelParameters,
                 initiatedByFrame frame: WKFrameInfo, completionHandler: @escaping ([URL]?) -> Void) {
        let panel = NSOpenPanel()
        panel.allowsMultipleSelection = parameters.allowsMultipleSelection
        panel.beginSheetModal(for: window) { result in
            completionHandler(result == .OK ? panel.urls : nil)
        }
    }

    func webView(_ webView: WKWebView, navigationAction: WKNavigationAction, didBecome download: WKDownload) {
        download.delegate = self
    }

    func download(_ download: WKDownload, decideDestinationUsing response: URLResponse,
                  suggestedFilename: String, completionHandler: @escaping (URL?) -> Void) {
        let panel = NSSavePanel()
        panel.nameFieldStringValue = suggestedFilename
        panel.beginSheetModal(for: window) { result in
            completionHandler(result == .OK ? panel.url : nil)
        }
    }

    func download(_ download: WKDownload, didFailWithError error: Error, resumeData: Data?) {
        if (error as NSError).code != NSURLErrorCancelled {
            NSAlert(error: error).beginSheetModal(for: window)
        }
    }
}
