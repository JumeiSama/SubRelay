// 两种显式测试命令专用。Program 在服务启动前检查 SUB2API_HOME 为独立空目录。
// 只通过桌面 HTTP 接口创建模拟数据，重启后用新的随机会话验证真正落盘的结果。
using System;
using System.IO;
using System.Collections;
using System.Linq;
using System.Net;
using System.Runtime.CompilerServices;
using System.Text;
using System.Web.Script.Serialization;
using Json = System.Collections.Generic.Dictionary<string, object>;

namespace SubRelay
{
    internal sealed class SmokeTest
    {
        private const string Core = "/admin/proxies/mihomo";
        private const string Transfer = "/admin/transfer";
        private readonly JavaScriptSerializer json = new JavaScriptSerializer();
        private readonly string password = Guid.NewGuid().ToString("N");
        private string expectedName = "LocalFixture";
        private LocalServices services;
        private int port, account, proxy, group;

        private byte[] Request(string path, byte[] payload, string type)
        {
            var request = (HttpWebRequest)WebRequest.Create(services.Origin + "/api/v1" + path);
            request.Proxy = null;
            request.AllowAutoRedirect = false;
            request.Timeout = request.ReadWriteTimeout = 60000;
            request.Headers[HttpRequestHeader.Authorization] = "Bearer " + services.Session;
            if (payload != null)
            {
                request.Method = "POST";
                request.ContentType = type;
                request.ContentLength = payload.Length;
                using (var output = request.GetRequestStream()) output.Write(payload, 0, payload.Length);
            }
            // 仅报告已知的固定路由及数字状态，禁止输出请求头、表单、账户 ID 和响应正文。
            string route = request.Method + " " + (path.StartsWith("/admin/accounts/")
                ? "/admin/accounts/:id" : path);
            services.Trace(route);
            try
            {
                using (var response = (HttpWebResponse)request.GetResponse())
                using (var input = response.GetResponseStream())
                using (var buffer = new MemoryStream())
                {
                    services.Trace(route + " status=" + (int)response.StatusCode);
                    input.CopyTo(buffer);
                    return buffer.ToArray();
                }
            }
            catch (WebException error)
            {
                using (var response = error.Response as HttpWebResponse)
                    services.Trace(route + " status=" + (response == null ? 0 : (int)response.StatusCode));
                throw;
            }
        }

        // 测试不需要把账号、导出包或迁移密码落在额外文件中，日志只记录当前阶段。
        private byte[] Form(string action, byte[] archive = null, string testPassword = null)
        {
            string boundary = Guid.NewGuid().ToString("N");
            string header = "--" + boundary + "\r\nContent-Disposition: form-data; name=\"password\"\r\n\r\n" + (testPassword ?? password);
            if (archive != null)
                header += "\r\n--" + boundary + "\r\nContent-Disposition: form-data; name=\"file\"; filename=\"sample.subrelay\"\r\n" +
                    "Content-Type: application/octet-stream\r\n\r\n";
            byte[] body = Encoding.UTF8.GetBytes(header).Concat(archive ?? new byte[0])
                .Concat(Encoding.ASCII.GetBytes("\r\n--" + boundary + "--\r\n")).ToArray();
            return Request(Transfer + action, body, "multipart/form-data; boundary=" + boundary);
        }

        private void Require(bool ok, [CallerLineNumber] int line = 0)
        {
            if (ok) return;
            services.Trace("assertion failed in SmokeTest.cs at line " + line);
            throw new InvalidDataException("Unexpected smoke test result");
        }

        private object Data(byte[] bytes)
        {
            var response = (Json)json.DeserializeObject(Encoding.UTF8.GetString(bytes));
            Require((int)response["code"] == 0);
            return response["data"];
        }

        private Json Call(string path, object body = null)
        {
            return (Json)Data(Request(path, body == null ? null : Encoding.UTF8.GetBytes(json.Serialize(body)), "application/json"));
        }

        private Json[] All(string path)
        {
            return ((IEnumerable)Data(Request(path, null, null))).Cast<Json>().ToArray();
        }

        private static Json Node(Json status, string name)
        {
            var feed = ((IEnumerable)status["feeds"]).Cast<Json>().Single();
            return ((IEnumerable)feed["nodes"]).Cast<Json>().Single(n => (string)n["name"] == name);
        }

        internal void Prepare(LocalServices server)
        {
            services = server;
            services.Log("Smoke: enabling two local Mihomo nodes");
            // 上游均指向本机关闭的端口。只检查实际内核和受认证监听器，不接触真实上游。
            var source = Call(Core, new { action = "add", name = "Local",
                yaml = "proxies: [{name: Keep, type: http, server: 127.0.0.1, port: 1}," +
                       " {name: Spare, type: http, server: 127.0.0.1, port: 2}]" });
            var feed = ((IEnumerable)source["feeds"]).Cast<Json>().Single();
            var enabled = Call(Core, new { action = "enable", id = feed["id"], nodes = new[] { "Keep", "Spare" } });
            Require((bool)enabled["running"] && (int)enabled["ports"] == 2);
            port = (int)Node(enabled, "Keep")["port"];
            var list = All("/admin/proxies/all");
            proxy = (int)list.Single(item => (int)item["port"] == port)["id"];
            int spare = (int)list.Single(item => (int)item["port"] != port)["id"];

            services.Log("Smoke: binding synthetic account and disabling selection");
            group = (int)All("/admin/groups/all").First(g => (string)g["platform"] == "openai")["id"];
            account = (int)Call("/admin/accounts", new {
                platform = "openai", type = "apikey", name = "LocalFixture", concurrency = 2, priority = 1,
                credentials = new { api_key = Guid.NewGuid().ToString("N"), base_url = "http://127.0.0.1:1" },
                proxy_id = proxy, group_ids = new[] { group }
            })["id"];
            var disabled = Call(Core, new { action = "disable-proxies", proxyIds = new[] { proxy, spare } });
            var result = (Json)disabled["disableResult"];
            Require(((IEnumerable)result["disabledIds"]).Cast<int>().Single() == spare && (int)disabled["ports"] == 1);
            services.Log("Smoke: exporting encrypted archive");
            byte[] archive = Form("/export");
            Require(archive.Length > 64 && Encoding.ASCII.GetString(archive, 0, 8) == "SubRelay");
            services.Log("Smoke: restoring encrypted archive");
            var restored = (Json)Data(Form("/restore", archive));
            Require((bool)restored["pending"]);

            // 可选的跨端测试只在显式 smoke 模式、全新目录中执行。先取消刚才的
            // Windows 本机恢复，再通过同一接口导入 macOS 测试程序生成的虚构账号。
            // 样例的 ID 与端口由源端提供，不假设两台机器按相同顺序分配资源。
            string sample = Environment.GetEnvironmentVariable("SUBRELAY_SMOKE_MAC_SAMPLE");
            if (string.IsNullOrEmpty(sample)) return;
            services.Log("Smoke: restoring synthetic macOS fixture");
            Require(!(bool)Call(Transfer + "/cancel", new { })["pending"]);
            var fixture = (Json)json.DeserializeObject(sample);
            account = (int)fixture["account"];
            group = (int)fixture["group"];
            port = (int)fixture["port"];
            proxy = (int)fixture["proxy"];
            expectedName = "MacFixture";
            byte[] mac = Convert.FromBase64String((string)fixture["sample"]);
            var imported = (Json)Data(Form("/restore", mac, (string)fixture["testPassword"]));
            Require((bool)imported["pending"]);
            var counts = (Json)imported["counts"];
            Require((int)counts["accounts"] == 1 && (int)counts["api_keys"] == 1
                && (int)counts["subscriptions"] == 1 && (int)counts["nodes"] == 1);
        }

        internal void Verify(LocalServices restarted)
        {
            services = restarted;
            services.Log("Smoke: verifying restored profile, account, group, proxy and live listener");
            var state = Call(Transfer);
            Require(!(bool)state["pending"] && (bool)state["canRevert"]);
            var row = Call("/admin/accounts/" + account);
            Require((string)row["name"] == expectedName && (int)row["proxy_id"] == proxy);
            Require(((IEnumerable)row["group_ids"]).Cast<int>().Contains(group));
            var status = Call(Core);
            var node = Node(status, "Keep");
            Require((bool)status["running"] && (int)status["ports"] == 1 && (int)node["port"] == port);
            Require((string)node["entry"] == "正常" && (int)Node(status, "Spare")["port"] == 0);
            Require((int)((Json)status["bindings"])[port.ToString()] == 1);
            services.Log("Smoke: migration and selected-node protection passed");
        }
    }
}
