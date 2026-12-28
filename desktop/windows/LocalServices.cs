using System;
using System.Diagnostics;
using System.Globalization;
using System.IO;
using System.Linq;
using System.Net;
using System.Net.Sockets;
using System.Security.Cryptography;
using System.Text;
using System.Text.RegularExpressions;
using System.Threading;

namespace SubRelay
{
    // 服务只在用户自己的目录写入状态。可执行文件、数据库二进制和定价表全部从
    // 安装目录读取，因此用户可以替换整个解压目录升级，无需重建或重新导入数据。
    internal sealed class LocalServices : IDisposable
    {
        private readonly string resources = Path.Combine(AppDomain.CurrentDomain.BaseDirectory, "resources");
        private readonly ChildProcesses children = new ChildProcesses();
        private readonly FileStream dataLock;
        private readonly bool smoke;
        private Process postgres, redis, api;
        private int redisPort;
        private string redisKey;
        private bool pgStarted;
        internal readonly string Home;
        internal readonly string Session = RandomHex(32);
        internal string Origin { get; private set; }
        internal bool Running { get { return api != null && !api.HasExited && !redis.HasExited && !postgres.HasExited; } }

        internal LocalServices(string home, bool smoke)
        {
            Home = home;
            this.smoke = smoke;
            try
            {
                // 独占打开随进程退出自动释放，即使强制结束也不会有永久的锁文件问题。
                dataLock = new FileStream(Data("desktop.lock"), FileMode.OpenOrCreate, FileAccess.ReadWrite, FileShare.None);
            }
            catch (IOException ex)
            {
                children.Dispose();
                throw new InvalidOperationException("数据目录正在使用中或不可写。请从系统托盘打开已运行的 SubRelay。", ex);
            }
        }

        private string Data(string path) { return Path.Combine(Home, path); }
        private string Resource(string path) { return Path.Combine(resources, path); }

        // 启动日志只保留阶段、端口和退出状态。不记录子进程环境变量、请求、SQL 或页面内容，
        // 以免迁移密码、订阅地址和短期会话出现在反馈给开发者的诊断信息中。
        internal void Log(string message)
        {
            try
            {
                File.AppendAllText(Data("desktop.log"), DateTime.Now.ToString("s") + "  " + message + Environment.NewLine);
            }
            catch (IOException) { }
            catch (UnauthorizedAccessException) { }
        }

        // 只在独立测试目录打印固定阶段和数值。进程命令行、环境变量、异常原文与
        // 子进程输出都可能含凭据或 SQL，不能直接转发到公开的 GitHub Actions 日志。
        internal void Trace(string stage)
        {
            if (smoke) Log("Smoke: " + stage);
        }

        internal static string FailureCode(Exception error)
        {
            var native = error as System.ComponentModel.Win32Exception;
            var response = error as WebException;
            return error.GetType().Name + " HRESULT=0x" + error.HResult.ToString("X8")
                + (native == null ? "" : " Win32=" + native.NativeErrorCode)
                + (response == null ? "" : " network=" + response.Status);
        }

        private void TraceProcess(string label, Process process)
        {
            if (!smoke || process == null) return;
            try
            {
                Trace(label + " pid=" + process.Id + (process.HasExited
                    ? " exit=" + process.ExitCode + " (0x" + process.ExitCode.ToString("X8") + ")" : " running"));
            }
            catch (Exception error) { Trace(label + " unavailable " + FailureCode(error)); }
        }

        private static string RandomHex(int bytes)
        {
            var buffer = new byte[bytes];
            using (var rng = RandomNumberGenerator.Create()) rng.GetBytes(buffer);
            return BitConverter.ToString(buffer).Replace("-", "").ToLowerInvariant();
        }

        private string Key(string name, int bytes, bool required)
        {
            string path = Data(name);
            // 绝不因密钥损坏而静默替换旧密钥。使用 ASCII 无 BOM，保证 initdb 与 Go 读取相同值。
            if (!required && !File.Exists(path))
                File.WriteAllText(path, RandomHex(bytes) + "\n", Encoding.ASCII);
            string key = File.ReadAllText(path).Trim();
            if (key.Length != bytes * 2 || !Regex.IsMatch(key, "^[a-fA-F0-9]+$"))
                throw new InvalidDataException("无效的密钥文件：" + name);
            return key;
        }

        private static int FreePort(int first)
        {
            // 真实尝试独占绑定，能避开 Hyper-V 等保留但 netstat 没有显示的端口。
            for (int port = first; port < first + 800; port++)
            {
                var probe = new TcpListener(IPAddress.Loopback, port);
                try { probe.ExclusiveAddressUse = true; probe.Start(); return port; }
                catch (SocketException) { }
                finally { probe.Stop(); }
            }
            throw new IOException("没有可用的本机端口。");
        }

        private ProcessStartInfo Command(string executable, string arguments)
        {
            string path = Resource(executable);
            if (!File.Exists(path)) throw new FileNotFoundException("请完整解压安装包，缺少 " + executable);
            return new ProcessStartInfo(path, arguments)
            {
                WorkingDirectory = Home,
                UseShellExecute = false,
                CreateNoWindow = true
            };
        }

        private int Run(string executable, string arguments, int timeout)
        {
            string name = Path.GetFileName(executable);
            Trace("starting " + name);
            using (var process = children.Start(Command(executable, arguments)))
            {
                if (!process.WaitForExit(timeout * 1000))
                {
                    Trace(name + " timeout after " + timeout + "s");
                    process.Kill();
                    throw new TimeoutException("运行超时：" + executable);
                }
                TraceProcess(name, process);
                return process.ExitCode;
            }
        }

        private const string PgCtl = @"pg\bin\pg_ctl.exe";

        internal void Start(CancellationToken cancel)
        {
            try { StartWorkers(cancel); }
            catch (Exception error)
            {
                if (smoke)
                {
                    Trace("service startup failed " + FailureCode(error));
                    TraceProcess("PostgreSQL", postgres);
                    TraceProcess("Redis", redis);
                    TraceProcess("Gateway", api);
                }
                throw;
            }
        }

        private void StartWorkers(CancellationToken cancel)
        {
            Log("Starting local services");
            if (File.Exists(Data("db/postmaster.pid")) && Run(PgCtl, "-D db status", 10) == 0)
                throw new InvalidOperationException("该目录中的 PostgreSQL 正在运行，请先退出旧版 SubRelay。");
            int apiPort = FreePort(8080), dbPort = FreePort(25432);
            redisPort = FreePort(26379);
            Origin = "http://127.0.0.1:" + apiPort;
            bool existing = File.Exists(Data("db/PG_VERSION"));
            Trace("checking profile keys and pricing, existing=" + existing);
            string dbKey = Key("db.key", 18, existing);
            string totpKey = Key("totp.key", 32, existing);
            redisKey = Key("redis.key", 18, existing);
            Directory.CreateDirectory(Data("data"));
            if (!File.Exists(Data("data/model_pricing.json")))
                File.Copy(Resource("pricing.json"), Data("data/model_pricing.json"));

            // 使用相对路径，避免把中文用户目录或含空格的路径拼到 pg_ctl 的引号中。
            // pg_ctl 在 Windows 上会降低运行 postgres 的权限，普通用户也无需安装系统服务。
            if (!existing)
            {
                Log("Initializing PostgreSQL");
                int code = Run(@"pg\bin\initdb.exe", "-D db -U postgres -E UTF8 --locale=C --auth=scram-sha-256 --pwfile=db.key", 100);
                if (code != 0) throw new IOException("PostgreSQL 初始化失败，退出码 " + code);
            }
            cancel.ThrowIfCancellationRequested();
            Log("Starting PostgreSQL on " + dbPort);
            // GUI 程序可能没有 stdout，pg_ctl 的 Windows 分支会用 cmd 重定向 stderr。
            // 指定 NUL 可以提供确定的目标，同时避免将失败 SQL 中的凭据留在磁盘。
            string options = "-D db -l NUL -w -t 60 -o \"-h 127.0.0.1 -p " + dbPort + "\" start";
            if (Run(PgCtl, options, 70) != 0) throw new IOException("PostgreSQL 启动失败。");
            pgStarted = true;
            int pid = int.Parse(File.ReadLines(Data("db/postmaster.pid")).First(), CultureInfo.InvariantCulture);
            postgres = Process.GetProcessById(pid);
            TraceProcess("PostgreSQL", postgres);
            cancel.ThrowIfCancellationRequested();

            Log("Starting Redis on " + redisPort);
            File.WriteAllText(Data("redis.conf"), "bind 127.0.0.1\nport " + redisPort + "\nrequirepass " + redisKey +
                "\ndir ./\nappendonly yes\n", Encoding.ASCII);
            redis = children.Start(Command(@"redis\redis-server.exe", "redis.conf"));
            TraceProcess("Redis", redis);
            var watch = Stopwatch.StartNew();
            while (!ChildProcesses.OwnsListener(redis, redisPort) || !ChildProcesses.OwnsListener(postgres, dbPort))
            {
                cancel.ThrowIfCancellationRequested();
                if (redis.HasExited || postgres.HasExited || watch.Elapsed.TotalSeconds > 45)
                {
                    if (smoke) Trace("listener ownership Redis=" + ChildProcesses.OwnsListener(redis, redisPort)
                        + " PostgreSQL=" + ChildProcesses.OwnsListener(postgres, dbPort));
                    throw new IOException("本机 Redis 或 PostgreSQL 未能监听指定端口，请检查安全软件和数据目录。");
                }
                Thread.Sleep(200);
            }

            // 仅向本次 Go 服务传入密码和会话。独占 stdin 管道用于发送停止信号，
            // 避免开放额外的管理端口，也不向命令行或 WebView2 进程传递密钥。
            Log("Starting gateway on " + apiPort);
            var backend = Command("sub2api.exe", "");
            backend.RedirectStandardInput = true;
            var env = backend.EnvironmentVariables;
            env["SUBRELAY_DESKTOP"] = "1";
            env["SUBRELAY_STOP_ON_EOF"] = "1";
            env["SUBRELAY_SESSION"] = Session;
            env["DATA_DIR"] = Home;
            env["RUN_MODE"] = "simple";
            env["AUTO_SETUP"] = "true";
            env["SERVER_HOST"] = env["DATABASE_HOST"] = env["REDIS_HOST"] = "127.0.0.1";
            env["SERVER_PORT"] = apiPort.ToString();
            env["DATABASE_PORT"] = dbPort.ToString();
            env["DATABASE_PASSWORD"] = dbKey;
            env["DATABASE_USER"] = "postgres";
            env["DATABASE_DBNAME"] = "sub2api";
            env["REDIS_PORT"] = redisPort.ToString();
            env["REDIS_PASSWORD"] = redisKey;
            env["REDIS_DB"] = "0"; // 由后端根据已恢复的资料切换到独立的缓存库。
            env["TOTP_ENCRYPTION_KEY"] = totpKey;
            env["MIHOMO_BIN"] = Resource("mihomo.exe");
            api = children.Start(backend);
            TraceProcess("Gateway", api);
            int lastHealth = -1;
            watch.Restart();
            while (Running && watch.Elapsed.TotalSeconds < 150)
            {
                cancel.ThrowIfCancellationRequested();
                int health = ChildProcesses.OwnsListener(api, apiPort) ? Check("/health", null) : -1;
                if (health != lastHealth)
                {
                    Trace("GET /health status=" + health);
                    lastHealth = health;
                }
                if (health == 200)
                {
                    // 不把其它服务的 /health 或不要求桌面会话的错误构建误认为本地控制台。
                    int anonymous = Check("/api/v1/auth/me", null);
                    int authorized = anonymous == 401 ? Check("/api/v1/auth/me", Session) : 0;
                    Trace("GET /api/v1/auth/me anonymous=" + anonymous + " authorized=" + authorized);
                    if (anonymous != 401 || authorized != 200)
                        throw new IOException("本机控制台会话校验失败。");
                    Log("Loopback gateway and session ready");
                    return;
                }
                Thread.Sleep(250);
            }
            Trace("gateway readiness failed, last HTTP status=" + lastHealth + " (-1: listener not owned)");
            throw new IOException(api.HasExited ? "网关启动失败，退出码 " + api.ExitCode : "等待本机服务就绪超时。");
        }

        private int Check(string path, string session)
        {
            var request = (HttpWebRequest)WebRequest.Create(Origin + path);
            request.Proxy = null;
            request.AllowAutoRedirect = false;
            request.Timeout = request.ReadWriteTimeout = 3000;
            if (session != null) request.Headers[HttpRequestHeader.Authorization] = "Bearer " + session;
            try
            {
                using (var response = (HttpWebResponse)request.GetResponse()) return (int)response.StatusCode;
            }
            catch (WebException ex)
            {
                using (var response = ex.Response as HttpWebResponse)
                    return response == null ? 0 : (int)response.StatusCode;
            }
        }

        private void StopRedis()
        {
            if (redis == null || redis.HasExited) return;
            if (!ChildProcesses.OwnsListener(redis, redisPort)) throw new IOException();
            // 不用 redis-cli -a，避免密码留在进程参数。等 AUTH 返回成功后再要求落盘并关闭。
            using (var client = new TcpClient())
            {
                client.SendTimeout = client.ReceiveTimeout = 3000;
                client.Connect(IPAddress.Loopback, redisPort);
                var stream = client.GetStream();
                byte[] auth = Encoding.ASCII.GetBytes("*2\r\n$4\r\nAUTH\r\n$" + redisKey.Length + "\r\n" + redisKey + "\r\n");
                stream.Write(auth, 0, auth.Length);
                if (new StreamReader(stream, Encoding.ASCII).ReadLine() != "+OK") throw new IOException();
                byte[] stop = Encoding.ASCII.GetBytes("*2\r\n$8\r\nSHUTDOWN\r\n$4\r\nSAVE\r\n");
                stream.Write(stop, 0, stop.Length);
                if (!redis.WaitForExit(15000)) throw new TimeoutException();
            }
        }

        internal bool Stop()
        {
            // 某一服务已经异常退出时，仍继续让其它服务独立完成正常的持久化。
            bool ok = true;
            try
            {
                if (api != null && !api.HasExited)
                {
                    // 主动发送一个字节，避免只能依赖所有继承的写端关闭。即使网关已在退出中
                    // 导致写入失败，也要等待它真正结束，再依次让 Redis 和 PostgreSQL 落盘。
                    Trace("requesting gateway shutdown");
                    try
                    {
                        api.StandardInput.BaseStream.WriteByte(1);
                        api.StandardInput.BaseStream.Flush();
                    }
                    catch (IOException) { Trace("gateway pipe already closed"); }
                    finally
                    {
                        try { api.StandardInput.Close(); } catch (IOException) { }
                    }
                    // HTTP 排空最多 5 秒，启动时的后台同步单次可持续 30 秒。
                    // 为调度和数据库清理留出余量，超时仍是错误，不允许假报重启成功。
                    if (!api.WaitForExit(65000))
                    {
                        Log("Gateway shutdown timed out");
                        api.Kill();
                        if (!api.WaitForExit(5000)) throw new TimeoutException();
                        throw new IOException();
                    }
                    if (api.ExitCode != 0) throw new IOException();
                }
            }
            catch (Exception error) { ok = false; Log("Gateway did not stop cleanly"); Trace(FailureCode(error)); }
            TraceProcess("Gateway on exit", api);
            try { StopRedis(); }
            catch (Exception error) { ok = false; Log("Redis did not stop cleanly"); Trace(FailureCode(error)); }
            TraceProcess("Redis on exit", redis);
            try
            {
                if (pgStarted && Run(PgCtl, "-D db -m fast -w -t 30 stop", 35) != 0) throw new IOException();
            }
            catch (Exception error) { ok = false; Log("PostgreSQL did not stop cleanly"); Trace(FailureCode(error)); }
            TraceProcess("PostgreSQL on exit", postgres);
            Log(ok ? "Stopped local services" : "Forced cleanup required");
            return ok;
        }

        public void Dispose()
        {
            children.Dispose();
            if (api != null) api.Dispose();
            if (redis != null) redis.Dispose();
            if (postgres != null) postgres.Dispose();
            dataLock.Dispose();
        }
    }
}
