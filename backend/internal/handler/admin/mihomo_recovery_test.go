package admin

import (
	"bytes"
	"fmt"
	"net"
	"os"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/service"
)

// 只使用临时数据和测试创建的进程，避免误操作正在运行的桌面实例。
func TestDesktopMihomoRecovery(t *testing.T) {
	if os.Getenv("MIHOMO_BIN") == "" {
		t.Skip("需要 MIHOMO_BIN 的绝对路径")
	}
	dir := t.TempDir()
	t.Chdir(dir)
	t.Setenv("DATA_DIR", dir)
	e := engine{}
	defer e.stop()
	if e.restart("手动重启") == nil {
		t.Fatal("没有启用节点时不应启动")
	}
	const content = "proxies: [{name: A, type: http, server: edge.example, port: 80}, {name: B, type: http, server: EDGE.example., port: 81}]"
	id := 1
	for _, req := range []feedRequest{{Action: "add", Name: "Demo", YAML: content}, {Action: "enable", ID: &id, Nodes: []string{"A", "B"}}} {
		state, err := e.change(req)
		if err != nil {
			t.Fatal(err)
		}
		if err = e.apply(state, listenerFixture{}); err != nil {
			t.Fatal(err)
		}
	}
	if e.Feeds[0].hosts["edge.example"] != 2 {
		t.Fatal("未识别同一上游")
	}
	port := e.Ports[e.Feeds[0].key("A")]
	key := e.Password
	proxy := service.Proxy{Host: "127.0.0.1", Username: "desktop", Port: port, Password: key, Protocol: "http"}
	saved, err := os.ReadFile("subscription.json")
	if err != nil {
		t.Fatal(err)
	}
	pid := e.cmd.Process.Pid
	if runtime.GOOS == "darwin" || runtime.GOOS == "windows" {
		// 独立监听器模拟争抢同批绑定中的一个端口。不可仅按端口号或 407 判断归属。
		other, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = other.Close() }()
		otherAddr, ok := other.Addr().(*net.TCPAddr)
		if !ok {
			t.Fatal("未获得测试 TCP 端口")
		}
		if ownsCorePorts(pid, []int{port, otherAddr.Port}) == nil {
			t.Fatal("错误接纳其他进程的端口")
		}
	}
	verify := func(reason string) {
		t.Helper()
		data, err := os.ReadFile("subscription.json")
		if err != nil || !bytes.Equal(data, saved) || key != e.Password || port != e.Ports[e.Feeds[0].key("A")] {
			t.Fatal("订阅或绑定已更改")
		}
		if !e.alive() || e.cmd.Process.Pid == pid || !strings.Contains(e.monitor.lastRestart, reason) || service.DesktopCoreBlocked.Load() {
			t.Fatal("重启未完成", e.status, e.monitor.lastRestart)
		}
		for _, p := range e.Ports {
			if !coreResponds(p, time.Second) {
				t.Fatal("入口无响应")
			}
		}
		pid = e.cmd.Process.Pid
	}
	if err = e.restart("手动重启"); err != nil {
		t.Fatal(err)
	}
	verify("手动重启")
	now := time.Now()
	e.checkCore(now, true)
	verify("唤醒后重连")
	// 远端超时不应触发全体节点重启。
	if _, err := e.warnings.Write([]byte("[TCP] dial exit-1 error: edge.example:80 connect error: dial tcp 192.0.2.1:80: i/o timeout\n")); err != nil {
		t.Fatal(err)
	}
	e.checkCore(now.Add(10*time.Second), false)
	if e.cmd.Process.Pid != pid || !strings.Contains(e.notice(), "上游连接超时") {
		t.Fatal("错误判断为本地故障")
	}
	if err = e.cmd.Process.Kill(); err != nil {
		t.Fatal(err)
	}
	<-e.done
	if proxy.URL() != "http://127.0.0.1:0" {
		t.Fatal("异常退出后未阻断")
	}
	e.checkCore(now.Add(20*time.Second), false)
	verify("异常退出")
	// 模拟其他程序占用入口，既不能向其转发，也不能重新分配用户端口。
	e.stop()
	ln, err := net.Listen("tcp", fmt.Sprintf("127.0.0.1:%d", port))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = ln.Close() }()
	if e.restart("手动重启") != nil || !e.alive() || proxy.URL() != "http://127.0.0.1:0" || !coreResponds(e.Ports[e.Feeds[0].key("B")], time.Second) {
		t.Fatal("冲突端口未阻断")
	}
	pid = e.cmd.Process.Pid
	e.checkCore(now.Add(30*time.Second), false)
	if e.cmd.Process.Pid != pid {
		t.Fatal("端口仍被占用时不应中断其他线路")
	}
	if err := ln.Close(); err != nil {
		t.Fatal(err)
	}
	e.checkCore(now.Add(40*time.Second), false)
	verify("冲突解除")
}

// 用同一进程的身份验证已有连接没有被整批重启；真实出口变更和内核退出仍需重建。
func TestDesktopMihomoPreservesUnchangedRoutes(t *testing.T) {
	if os.Getenv("MIHOMO_BIN") == "" {
		t.Skip("需要 MIHOMO_BIN 的绝对路径")
	}
	dir := t.TempDir()
	t.Chdir(dir)
	t.Setenv("DATA_DIR", dir)
	previous := service.DesktopCoreBlocked.Load()
	defer service.DesktopCoreBlocked.Store(previous)
	e := engine{}
	defer e.stop()
	apply := func(req feedRequest) {
		t.Helper()
		state, err := e.change(req)
		if err != nil {
			t.Fatal(err)
		}
		if err := e.apply(state, listenerFixture{}); err != nil {
			t.Fatal(err)
		}
	}
	const a = "{name: A, type: http, server: localhost, port: 10100}"
	const b = "{name: B, type: http, server: localhost, port: 10101}"
	const raw = "proxies: [" + a + ", " + b + "]"
	id := 1
	apply(feedRequest{Action: "add", Name: "Test", YAML: raw})
	apply(feedRequest{Action: "enable", ID: &id, Nodes: []string{"A", "B"}})
	original := e.cmd
	apply(feedRequest{Action: "refresh", ID: &id})
	apply(feedRequest{Action: "add", Name: "Unused", YAML: raw})
	apply(feedRequest{Action: "replace", ID: &id, YAML: "proxies: [" + b + ", " + a + "]"})
	if !e.alive() || e.cmd != original || len(e.Feeds) != 2 || e.Feeds[0].nodes[0] != "B" {
		t.Fatal("无效重启或订阅元数据未同步")
	}
	apply(feedRequest{Action: "replace", ID: &id, YAML: strings.Replace(raw, "10100", "10102", 1)})
	if !e.alive() || e.cmd == original {
		t.Fatal("真实出站变化没有生效")
	}
	e.stop()
	apply(feedRequest{Action: "refresh", ID: &id})
	if !e.alive() || service.DesktopCoreBlocked.Load() {
		t.Fatal("不应复用已退出的内核")
	}
}

func TestDesktopMihomoMonitor(t *testing.T) {
	var m coreMonitor
	now := time.Now()
	for _, test := range []struct {
		seconds int
		allowed bool
	}{{0, true}, {2, false}, {8, true}, {16, true}, {32, false}, {61, true}} {
		if m.allow(now.Add(time.Duration(test.seconds)*time.Second)) != test.allowed {
			t.Fatal("重试限速错误", test.seconds)
		}
	}
	e := engine{warnings: &coreWarnings{}}
	e.checkCore(now, true)
	if e.alive() {
		t.Fatal("唤醒后不应打开已关闭的线路")
	}
	for _, part := range []string{"[TCP] dial exit-1 --> private.example error: dial tcp ", "192.0.2.5:123: i/o timeout\n"} {
		if _, err := e.warnings.Write([]byte(part)); err != nil {
			t.Fatal(err)
		}
	}
	if v := e.notice(); !strings.Contains(v, "超时") || strings.Contains(v, "private") || strings.Contains(v, "192.") {
		t.Fatal("警告分类或脱敏失败")
	}
	if _, err := e.warnings.Write([]byte("[TCP] dial exit-31001 --> private.example error: connect: connection refused\n")); err != nil {
		t.Fatal(err)
	}
	if health := e.portHealth(31001); health.Failures != 1 || !strings.Contains(health.Cause, "拒绝") || strings.Contains(health.Cause, "private") {
		t.Fatal("单端口上游分类错误", health)
	}
	e.warnings.latest = now.Add(-2 * time.Minute)
	if e.notice() != "" {
		t.Fatal("未清理过期提示")
	}
}
