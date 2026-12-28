#!/usr/bin/env python3
"""Produce synthetic data for the Windows release smoke test, using a mounted Mac build."""
import base64
import json
import os
from pathlib import Path
import secrets
import subprocess
import sys
import tempfile
import urllib.request


def fixture(resources):
    # 总是初始化临时空目录。不要接受已有数据目录、用户的备份、会话或密码作为参数。
    # 输出只供 CI 测试，内容是临时的假数据，不能用于搬运真实凭据。
    with tempfile.TemporaryDirectory(prefix="SubRelay smoke ") as home:
        app = subprocess.Popen(["/bin/bash", str(resources / "start.sh")], text=True, stdout=subprocess.PIPE,
                               env=dict(os.environ, SUB2API_HOME=home))
        try:
            port, session = app.stdout.readline().split()
            base = "http://127.0.0.1:" + str(int(port)) + "/api/v1"
            client = urllib.request.build_opener(urllib.request.ProxyHandler({}))

            def request(path, data=None, media="application/json"):
                req = urllib.request.Request(base + path, data, headers={
                    "Authorization": "Bearer " + session, "Content-Type": media})
                with client.open(req, timeout=90) as res:
                    return res.read()

            def call(path, **body):
                return json.loads(request(path, json.dumps(body).encode() if body else None))["data"]

            # 两个节点均指向关闭的本机端口。只启用 Keep，保留 Spare 以验证选择状态。
            route = "/admin/proxies/mihomo"
            source = call(route, action="add", name="Mac",
                          yaml="proxies: [{name: Keep, type: http, server: 127.0.0.1, port: 1},"
                               " {name: Spare, type: http, server: 127.0.0.1, port: 2}]")
            state = call(route, action="enable", id=source["feeds"][0]["id"], nodes=["Keep"])
            proxy = call("/admin/proxies/all")[0]
            group = next(g["id"] for g in call("/admin/groups/all") if g["platform"] == "openai")
            account = call("/admin/accounts", platform="openai", type="apikey", name="MacFixture",
                           credentials=dict(api_key=secrets.token_hex(18), base_url="http://127.0.0.1:1"),
                           concurrency=2, priority=1, proxy_id=proxy["id"], group_ids=[group])
            call("/keys", name="MacFixture", group_id=group)
            if not state["running"] or state["ports"] != 1:
                raise RuntimeError("Mac fixture listener unavailable")
            password = "模拟-" + secrets.token_hex(16)
            boundary = secrets.token_hex(16)
            form = ('--' + boundary + '\r\nContent-Disposition: form-data; name="password"\r\n\r\n' +
                    password + '\r\n--' + boundary + '--\r\n').encode()
            archive = request("/admin/transfer/export", form, "multipart/form-data; boundary=" + boundary)
            if not archive.startswith(b"SubRelay") or len(archive) > 18000:
                raise RuntimeError("Invalid test fixture")
            return dict(sample=base64.b64encode(archive).decode(), testPassword=password, account=account["id"],
                        group=group, port=proxy["port"], proxy=proxy["id"])
        finally:
            app.terminate()
            app.wait(timeout=55)


if __name__ == "__main__":
    print(json.dumps(fixture(Path(sys.argv[1]).resolve() / "Contents/Resources"), separators=(",", ":")))
