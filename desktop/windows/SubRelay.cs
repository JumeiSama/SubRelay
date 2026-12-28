using System;
using System.Diagnostics;
using System.Drawing;
using System.IO;
using System.Linq;
using System.Reflection;
using System.Security.AccessControl;
using System.Security.Principal;
using System.Threading;
using System.Threading.Tasks;
using System.Windows.Forms;
using Microsoft.Web.WebView2.Core;
using Microsoft.Web.WebView2.WinForms;

namespace SubRelay
{
    internal static class Program
    {
        private static string DataDirectory(bool smoke)
        {
            string custom = Environment.GetEnvironmentVariable("SUB2API_HOME");
            if (smoke && string.IsNullOrWhiteSpace(custom))
                throw new ArgumentException("测试必须显式指定独立的 SUB2API_HOME 目录。");
            string home = string.IsNullOrWhiteSpace(custom)
                ? Path.Combine(Environment.GetFolderPath(Environment.SpecialFolder.LocalApplicationData), "SubRelay")
                : custom;
            if (!Path.IsPathRooted(home) || Path.GetPathRoot(home).Length < 3)
                throw new ArgumentException("SUB2API_HOME 必须是绝对路径。");
            home = Path.GetFullPath(home);
            if (Directory.Exists(home))
            {
                if (smoke && Directory.EnumerateFileSystemEntries(home).Any())
                    throw new IOException("测试数据目录非空，拒绝继续。");
                return home;
            }
            // 目录包含数据库、凭据和订阅。创建时即限制为当前用户，不改写用户已有目录的权限。
            var acl = new DirectorySecurity();
            acl.SetAccessRuleProtection(true, false);
            acl.AddAccessRule(new FileSystemAccessRule(WindowsIdentity.GetCurrent().User, FileSystemRights.FullControl,
                InheritanceFlags.ContainerInherit | InheritanceFlags.ObjectInherit, PropagationFlags.None, AccessControlType.Allow));
            Directory.CreateDirectory(home, acl);
            return home;
        }

        internal static void Open(string target)
        {
            try { Process.Start(new ProcessStartInfo(target) { UseShellExecute = true }); }
            catch (System.ComponentModel.Win32Exception)
            {
                MessageBox.Show("无法打开，请检查系统默认应用设置。", "SubRelay");
            }
        }

        [STAThread]
        private static int Main(string[] arguments)
        {
            bool headless = arguments.Contains("--smoke-headless");
            bool smoke = headless || arguments.Contains("--smoke-test");
            string home = null;
            try
            {
                home = DataDirectory(smoke);
                int result = 1;
                var test = smoke ? new SmokeTest() : null;
                using (var services = new LocalServices(home, smoke))
                {
                    try
                    {
                        // 内置的 64 位 PostgreSQL 链接微软 VC++ 运行库。缺少时给出官方入口，
                        // 避免仅收到 Windows 返回的 DLL 加载失败退出码。
                        foreach (string file in new[] { "msvcp140.dll", "vcruntime140.dll" })
                        {
                            if (File.Exists(Path.Combine(Environment.SystemDirectory, file))
                                || File.Exists(Path.Combine(AppDomain.CurrentDomain.BaseDirectory, "resources/pg/bin", file))) continue;
                            services.Log("Missing Microsoft Visual C++ x64 runtime: " + file);
                            if (!smoke && MessageBox.Show("缺少 Microsoft Visual C++ x64 运行库。是否打开微软官方下载页？",
                                "SubRelay", MessageBoxButtons.YesNo, MessageBoxIcon.Information) == DialogResult.Yes)
                                Open("https://learn.microsoft.com/zh-cn/cpp/windows/latest-supported-vc-redist");
                            return 2;
                        }
                        if (headless)
                        {
                            services.Start(CancellationToken.None);
                            result = 0;
                        }
                        else
                        {
                            // 测试机通常没有人处理模态错误框，异常应直接进入下方的脱敏报告。
                            services.Trace("initializing WinForms");
                            if (smoke) Application.SetUnhandledExceptionMode(UnhandledExceptionMode.ThrowException);
                            Application.EnableVisualStyles();
                            Application.SetCompatibleTextRenderingDefault(false);
                            // 先检查系统运行时，再创建数据库，避免在无法打开控制台时启动后台网关。
                            // 明确指定随应用分发的 x64 加载器，避免依赖当前工作目录或系统 PATH。
                            services.Trace("checking WebView2 loader and runtime");
                            CoreWebView2Environment.SetLoaderDllFolderPath(AppDomain.CurrentDomain.BaseDirectory);
                            try { CoreWebView2Environment.GetAvailableBrowserVersionString(); }
                            catch (WebView2RuntimeNotFoundException)
                            {
                                services.Log("Microsoft Edge WebView2 Runtime missing");
                                if (!smoke && MessageBox.Show("缺少 Microsoft Edge WebView2 运行时。是否打开微软官方下载页安装 x64 Evergreen Runtime？",
                                    "SubRelay", MessageBoxButtons.YesNo, MessageBoxIcon.Information) == DialogResult.Yes)
                                    Open("https://developer.microsoft.com/microsoft-edge/webview2/");
                                return 2;
                            }
                            services.Trace("creating console window");
                            using (var window = new ConsoleWindow(services, smoke))
                            {
                                services.Trace("entering message loop");
                                Application.Run(window);
                                result = window.ExitCode;
                            }
                        }
                        if (smoke && result == 0) test.Prepare(services);
                    }
                    catch (Exception ex)
                    {
                        result = 1;
                        services.Log("Launch error " + ex.GetType().Name + " " + ex.HResult);
                        services.Trace(LocalServices.FailureCode(ex));
                        if (!smoke) MessageBox.Show(ex.Message, "SubRelay", MessageBoxButtons.OK, MessageBoxIcon.Error);
                    }
                    finally
                    {
                        // 主窗口退出以后仍持有锁，直到网关、Redis、PostgreSQL 都已完成清理。
                        if (!services.Stop()) result = 3;
                    }
                }
                // 用全新的进程组和随机会话重新打开同一测试目录，避免缓存掩盖迁移问题。
                if (smoke && result == 0)
                {
                    using (var restarted = new LocalServices(home, true))
                    {
                        try
                        {
                            restarted.Start(CancellationToken.None);
                            test.Verify(restarted);
                        }
                        catch (Exception ex)
                        {
                            restarted.Log("Migration error " + LocalServices.FailureCode(ex));
                            result = 1;
                        }
                        finally { if (!restarted.Stop()) result = 3; }
                    }
                }
                return result;
            }
            catch (Exception ex)
            {
                // 只有通过空目录校验后方可落盘。创建 Job 或取得目录锁失败时还没有服务日志对象。
                if (smoke && home != null)
                {
                    try { File.AppendAllText(Path.Combine(home, "desktop.log"),
                        "Smoke: bootstrap failed " + LocalServices.FailureCode(ex) + Environment.NewLine); }
                    catch (IOException) { }
                    catch (UnauthorizedAccessException) { }
                }
                if (!smoke) MessageBox.Show(ex.Message, "SubRelay", MessageBoxButtons.OK, MessageBoxIcon.Error);
                return 1;
            }
        }
    }

    internal sealed class ConsoleWindow : Form
    {
        private const string Releases = "https://github.com/JumeiSama/SubRelay/releases/latest";
        private readonly LocalServices services;
        private readonly bool smoke;
        private readonly NotifyIcon tray = new NotifyIcon();
        private readonly ContextMenuStrip menu = new ContextMenuStrip();
        private readonly WebView2 web = new WebView2 { Dock = DockStyle.Fill };
        private readonly System.Windows.Forms.Timer monitor = new System.Windows.Forms.Timer { Interval = 2000 };
        private readonly CancellationTokenSource cancel = new CancellationTokenSource();
        private readonly Version version = Assembly.GetExecutingAssembly().GetName().Version;
        private Task startup;
        private bool quitting;
        internal int ExitCode { get; private set; }

        internal ConsoleWindow(LocalServices services, bool smoke)
        {
            this.services = services;
            this.smoke = smoke;
            ExitCode = smoke ? 1 : 0;
            Text = "SubRelay";
            Icon = Icon.ExtractAssociatedIcon(Application.ExecutablePath);
            StartPosition = FormStartPosition.CenterScreen;
            MinimumSize = new Size(860, 560);
            Size = new Size(1320, 850);
            Controls.Add(new Label { Dock = DockStyle.Fill, TextAlign = ContentAlignment.MiddleCenter,
                Text = "正在启动本地账号池…" + Environment.NewLine + "首次初始化可能需要一些时间" });
            if (!smoke)
            {
                string title = "SubRelay v" + version.ToString(3) + "（构建 " + version.Revision + "）";
                menu.Items.Add(title).Enabled = false;
                menu.Items.Add(new ToolStripSeparator());
                menu.Items.Add("打开控制台", null, delegate { Reveal(); });
                menu.Items.Add("打开数据目录", null, delegate { Program.Open(services.Home); });
                menu.Items.Add("检查更新…", null, delegate { Program.Open(Releases); });
                menu.Items.Add(new ToolStripSeparator());
                menu.Items.Add("退出 SubRelay", null, delegate { Quit(0); });
                tray.Text = title;
                tray.Icon = Icon;
                tray.ContextMenuStrip = menu;
                tray.DoubleClick += delegate { Reveal(); };
                tray.Visible = true;
            }
            monitor.Tick += delegate
            {
                if (!services.Running) Fail(new IOException("本机服务已停止，请重新启动 SubRelay。"));
            };
            Shown += StartConsole;
        }

        private void Reveal()
        {
            Show();
            if (WindowState == FormWindowState.Minimized) WindowState = FormWindowState.Normal;
            Activate();
        }

        private async void StartConsole(object sender, EventArgs args)
        {
            try
            {
                services.Trace("window shown, starting workers");
                startup = Task.Run(delegate { services.Start(cancel.Token); });
                await startup;
                if (quitting) return;
                monitor.Start();
                tray.Text = "SubRelay · " + services.Origin;
                // 配置目录放在用户数据目录中，程序本身可位于只读目录。管理界面直接连接回环地址。
                services.Trace("creating WebView2 environment");
                var options = new CoreWebView2EnvironmentOptions("--no-proxy-server");
                var environment = await CoreWebView2Environment.CreateAsync(null, Path.Combine(services.Home, "WebView2"), options);
                if (quitting) return;
                Controls.Add(web);
                web.BringToFront();
                services.Trace("initializing WebView2 control");
                await web.EnsureCoreWebView2Async(environment);
                if (quitting) return;
                var core = web.CoreWebView2;
                core.Settings.AreDevToolsEnabled = false;
                core.Settings.IsPasswordAutosaveEnabled = false;
                core.Settings.IsGeneralAutofillEnabled = false;
                core.Settings.IsStatusBarEnabled = false;
                core.Settings.AreHostObjectsAllowed = false;
                core.NavigationStarting += delegate(object host, CoreWebView2NavigationStartingEventArgs e)
                {
                    if (Local(e.Uri) && services.Running) return;
                    e.Cancel = true;
                    if (e.IsUserInitiated && !e.IsRedirected) OpenExternal(e.Uri);
                };
                core.FrameNavigationStarting += delegate(object host, CoreWebView2NavigationStartingEventArgs e)
                {
                    if (!Local(e.Uri)) e.Cancel = true;
                };
                core.NewWindowRequested += delegate(object host, CoreWebView2NewWindowRequestedEventArgs e)
                {
                    e.Handled = true;
                    if (!e.IsUserInitiated) return;
                    if (Local(e.Uri)) core.Navigate(e.Uri);
                    else OpenExternal(e.Uri);
                };
                if (smoke)
                {
                    core.NavigationCompleted += delegate(object host, CoreWebView2NavigationCompletedEventArgs e)
                    {
                        services.Trace("WebView2 navigation success=" + e.IsSuccess + " status=" + e.HttpStatusCode + " error=" + e.WebErrorStatus);
                    };
                    core.ProcessFailed += delegate(object host, CoreWebView2ProcessFailedEventArgs e)
                    {
                        services.Trace("WebView2 process failed kind=" + e.ProcessFailedKind);
                    };
                }
                core.DownloadStarting += SaveDownload;
                core.WebMessageReceived += delegate(object host, CoreWebView2WebMessageReceivedEventArgs e)
                {
                    // 页面只可请求打开固定的发布页，不能提供本机命令、文件路径或下载地址。
                    if (Local(e.Source) && e.WebMessageAsJson == "\"check-updates\"") Program.Open(Releases);
                };
                // 仅本次网关的顶层文档能读取会话。会话是本机随机生成的十六进制字符串，
                // 不放在地址栏、Cookie、存储或启动参数里。刷新控制台时会自动重新注入。
                string script = "if (top === window && location.origin === '" + services.Origin + "') {" +
                    "Object.defineProperty(window,'__SUBRELAY_BUILD__',{value:" + version.Revision + "});" +
                    "Object.defineProperty(window,'__SUBRELAY_SESSION__',{value:'" + services.Session + "'});" +
                    "document.addEventListener('click',e=>{" +
                    "if(e.isTrusted && e.target.closest?.('a[href=\"subrelay:check-for-updates\"]')){" +
                    "e.preventDefault(); window.chrome.webview.postMessage('check-updates');}},true);}";
                services.Trace("installing WebView2 startup script");
                await core.AddScriptToExecuteOnDocumentCreatedAsync(script);
                if (quitting) return;
                services.Trace("loading /admin/accounts");
                core.Navigate(services.Origin + "/admin/accounts");
                if (smoke) await VerifyConsole(core);
            }
            catch (Exception ex) { if (!quitting) Fail(ex); }
        }

        private bool Local(string address)
        {
            Uri uri;
            return Uri.TryCreate(address, UriKind.Absolute, out uri) && uri.UserInfo == ""
                && uri.GetLeftPart(UriPartial.Authority) == services.Origin;
        }

        private static void OpenExternal(string address)
        {
            Uri uri;
            if (Uri.TryCreate(address, UriKind.Absolute, out uri) && uri.UserInfo == ""
                && (uri.Scheme == Uri.UriSchemeHttps || uri.Scheme == Uri.UriSchemeHttp))
                Program.Open(uri.AbsoluteUri);
        }

        private void SaveDownload(object sender, CoreWebView2DownloadStartingEventArgs e)
        {
            // 导出的数据可能含有凭据。使用系统保存面板让用户明确选择路径，取消时不写入下载目录。
            var deferral = e.GetDeferral();
            e.Handled = true;
            BeginInvoke(new Action(delegate
            {
                try
                {
                    using (var dialog = new SaveFileDialog { FileName = Path.GetFileName(e.ResultFilePath), OverwritePrompt = true })
                    {
                        if (dialog.ShowDialog(this) == DialogResult.OK) e.ResultFilePath = dialog.FileName;
                        else e.Cancel = true;
                    }
                }
                catch (Exception) { e.Cancel = true; }
                finally { deferral.Complete(); }
            }));
        }

        private async Task VerifyConsole(CoreWebView2 core)
        {
            // CI 正常加载生产页面，只有桌面会话已通过鉴权且 Vue 完成挂载后才会出现侧栏。
            // 返回布尔值即可，不把会话或账号内容写入测试日志。
            for (int i = 0; i < 100 && !quitting; i++)
            {
                await Task.Delay(300);
                if (quitting) return;
                string ready = await core.ExecuteScriptAsync(
                    "Boolean(location.pathname==='/admin/accounts' && window.__SUBRELAY_SESSION__?.length===64" +
                    " && document.documentElement.classList.contains('subrelay') && document.querySelector('#app .sidebar'))");
                if (ready == "true")
                {
                    services.Log("WebView2 desktop account console ready");
                    Quit(0);
                    return;
                }
            }
            throw new TimeoutException("WebView2 控制台未能按时加载。");
        }

        private void Fail(Exception error)
        {
            monitor.Stop();
            services.Log("Console failure " + error.GetType().Name + " " + error.HResult);
            services.Trace(LocalServices.FailureCode(error));
            if (!smoke) MessageBox.Show(error.Message, "SubRelay", MessageBoxButtons.OK, MessageBoxIcon.Error);
            Quit(1);
        }

        private void Quit(int exitCode)
        {
            quitting = true;
            ExitCode = exitCode;
            Close();
        }

        protected override void OnFormClosing(FormClosingEventArgs e)
        {
            if (!quitting && e.CloseReason == CloseReason.UserClosing && !smoke)
            {
                e.Cancel = true;
                Hide();
                tray.ShowBalloonTip(2000, "SubRelay 仍在运行", "双击托盘图标可打开控制台，右键可退出并停止服务。", ToolTipIcon.Info);
                return;
            }
            quitting = true;
            monitor.Stop();
            tray.Visible = false;
            cancel.Cancel();
            base.OnFormClosing(e);
        }

        protected override void Dispose(bool disposing)
        {
            if (disposing)
            {
                // 启动期间主动退出时，必须等后台线程停止创建进程，再交给 Main 关闭服务。
                if (startup != null && !startup.IsCompleted)
                {
                    try { startup.Wait(); } catch (AggregateException) { }
                }
                monitor.Dispose();
                tray.Dispose();
                menu.Dispose();
                web.Dispose();
                cancel.Dispose();
            }
            base.Dispose(disposing);
        }
    }
}
