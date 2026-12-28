package admin

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"os"
	"strings"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/service"
)

// 同名节点跨更新复用端口。订阅无法通过全局规则或 direct 类型放行流量。
func TestDesktopMihomo(t *testing.T) {
	s := feedState{Ports: map[string]int{"A": 31000, "B": 31001}, YAML: "proxies: [{name: A, type: http}, {name: B, type: ss}]"}
	if _, n, err := makeConfig(&s); err != nil || n != 2 {
		t.Fatal(err)
	}
	port := s.Ports["B"]
	s.YAML = "rules: [MATCH,DIRECT]\nproxies: [{name: B, type: http}, {name: A, type: direct}]"
	cfg, n, err := makeConfig(&s)
	if err != nil || n != 1 || s.Ports["B"] != port || strings.Contains(string(cfg), "DIRECT") || !strings.Contains(string(cfg), `"proxy":"REJECT"`) {
		t.Fatal("removed node must reject")
	}
	for _, raw := range []string{"http://example.org", "https://127.0.0.1", "https://[::1]"} {
		if _, err := fetchFeed(raw); err == nil {
			t.Fatal("unsafe feed accepted")
		}
	}
}

// 从旧版升级后，两个来源即使提供同名节点也必须拥有不同的固定端口。
// 删除、重建和失败更新均不得改变其他订阅占用的端口。
func TestDesktopMihomoMultiFeed(t *testing.T) {
	const content = "proxies: [{name: Tokyo, type: http, server: example.org, port: 80}]"
	s := feedState{YAML: content, Ports: map[string]int{"Tokyo": 31000}, Password: "legacy"}
	apply := func(req feedRequest) {
		t.Helper()
		next, err := s.change(req)
		if err != nil {
			t.Fatal(err)
		}
		if _, _, err = makeConfig(&next); err != nil {
			t.Fatal(err)
		}
		s = next
	}
	if _, _, err := makeConfig(&s); err != nil {
		t.Fatal(err)
	}
	add := feedRequest{Action: "add", Name: "第二订阅", YAML: content}
	apply(add)
	id := 1
	if len(s.Ports) != 1 {
		t.Fatal("import allocated ports")
	}
	apply(feedRequest{Action: "enable", ID: &id, Node: "Tokyo"})
	first := s.Ports["\x001\x00Tokyo"]
	if len(s.Feeds) != 2 || s.Ports["Tokyo"] != 31000 || first <= 31000 || s.Password != "legacy" {
		t.Fatal("migration or isolation failed")
	}
	if _, err := s.change(add); err == nil {
		t.Fatal("duplicate subscription")
	}
	apply(feedRequest{Action: "refresh", ID: &id})
	bad, err := s.change(feedRequest{Action: "replace", ID: &id, YAML: "invalid"})
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err = makeConfig(&bad); err == nil || s.Feeds[1].YAML != content {
		t.Fatal("invalid update leaked")
	}
	apply(feedRequest{Action: "delete", ID: &id})
	cfg, _, _ := makeConfig(&s)
	if !strings.Contains(string(cfg), `"proxy":"REJECT"`) {
		t.Fatal("removed feed was not blocked")
	}
	apply(add)
	id = 2
	apply(feedRequest{Action: "enable", ID: &id, Node: "Tokyo"})
	if s.Ports["\x002\x00Tokyo"] <= 31000 || s.Ports["\x002\x00Tokyo"] == first || s.Ports["\x001\x00Tokyo"] != first || s.Ports["Tokyo"] != 31000 {
		t.Fatal("port reused")
	}
}

type recycleFixture struct{ service.AdminService }

func (recycleFixture) ReclaimDesktopPorts(_ context.Context, ports []int, _ string) (map[int]bool, error) {
	free := map[int]bool{}
	for _, port := range ports {
		if port != 31002 {
			free[port] = true
		}
	}
	return free, nil
}

// 回收后允许跳过其他进程占用的空位，仍绑定的旧端口必须继续保留 REJECT。
func TestDesktopMihomoRecycle(t *testing.T) {
	s := feedState{Ports: map[string]int{"live": 31000, "\x001\x00unused": 31001, "\x001\x00bound": 31002},
		Feeds: []subscription{{ID: 0, YAML: "proxies: [{name: live, type: http}, {name: added, type: http}]"}}}
	s.Manual = true
	if _, _, err := makeConfig(&s); err != nil {
		t.Fatal(err)
	}
	if changed, err := s.reclaim(recycleFixture{}); !changed || err != nil {
		t.Fatal("unused port not released")
	}
	id := 0
	s, _ = s.change(feedRequest{Action: "enable", ID: &id, Node: "added"})
	cfg, _, err := makeConfig(&s)
	if err != nil || s.Ports["added"] <= 31000 || s.Ports["added"] == 31002 || s.Ports["\x001\x00unused"] != 0 || s.Ports["live"] != 31000 || !strings.Contains(string(cfg), `"port":31002,"proxy":"REJECT"`) {
		t.Fatal("unsafe reuse", err)
	}
	if changed, err := s.reclaim(recycleFixture{}); changed || err != nil {
		t.Fatal("unexpected second release")
	}
}

// 迁移只保留有引用的端口。停用被引用的节点时，原配置必须保持不变。
func TestDesktopMihomoSelection(t *testing.T) {
	s := feedState{YAML: "proxies: [{name: A, type: http}, {name: B, type: http}]", Ports: map[string]int{"A": 31001, "B": 31002}}
	if _, _, err := makeConfig(&s); err != nil {
		t.Fatal(err)
	}
	if changed, err := s.reclaim(recycleFixture{}); !changed || err != nil || len(s.Ports) != 1 || s.Ports["B"] != 31002 {
		t.Fatal("migration", err)
	}
	s.Manual = true
	id := 0
	next, err := s.change(feedRequest{Action: "disable", ID: &id, Node: "B"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = next.reclaim(recycleFixture{}); err == nil || s.Ports["B"] != 31002 {
		t.Fatal("bound node released")
	}
	if _, err = s.change(feedRequest{Action: "enable", ID: &id, Node: "missing"}); err == nil {
		t.Fatal("unknown node accepted")
	}
	s.Ports = nil
	cfg, n, err := makeConfig(&s)
	if err != nil || n != 0 || len(s.Ports) != 0 || !strings.Contains(string(cfg), `"listeners":[]`) {
		t.Fatal("unexpected listener", err)
	}
}

// 使用真实 Mihomo 进程和临时目录验证端口生命周期，测试无需访问真实订阅或账号。
type listenerFixture struct{ service.AdminService }

func (listenerFixture) CommitDesktopPorts(_ context.Context, _ string, _ []int, _ map[int]string, install func() error) ([]service.Proxy, error) {
	return nil, install()
}
func (listenerFixture) ReclaimDesktopPorts(_ context.Context, ports []int, _ string) (map[int]bool, error) {
	free := map[int]bool{}
	for _, p := range ports {
		free[p] = true
	}
	return free, nil
}
func TestDesktopMihomoListeners(t *testing.T) {
	if os.Getenv("MIHOMO_BIN") == "" {
		t.Skip("set MIHOMO_BIN to an absolute path")
	}
	dir := t.TempDir()
	t.Chdir(dir)
	t.Setenv("DATA_DIR", dir)
	e := engine{}
	defer e.stop()
	nodes := []nodeMap{}
	for i := 0; i < 500; i++ {
		nodes = append(nodes, nodeMap{"type": "http", "name": fmt.Sprint("N", i), "server": "127.0.0.1", "port": 39391})
	}
	data, _ := json.Marshal(nodeMap{"proxies": nodes})
	id := 1
	apply := func(action, node string, want int) {
		t.Helper()
		s, err := e.change(feedRequest{Action: action, ID: &id, Name: "Test", YAML: string(data), Node: node})
		if err != nil {
			t.Fatal(err)
		}
		if err = e.apply(s, listenerFixture{}); err != nil {
			t.Fatal(err)
		}
		if len(e.Ports) != want || e.alive() != (want > 0) {
			t.Fatal(action, e.status)
		}
		for _, port := range e.Ports {
			c, err := net.Dial("tcp", fmt.Sprintf("127.0.0.1:%d", port))
			if err != nil {
				t.Fatal(err)
			}
			if err := c.Close(); err != nil {
				t.Fatal(err)
			}
		}
		t.Log(action, e.status)
	}
	apply("add", "", 0)
	apply("enable", "N30", 1)
	apply("enable", "N99", 2)
	apply("disable", "N30", 1)
	apply("refresh", "", 1)
	// 重新读取磁盘，避免仅在内存中保留选择导致重启后重新全量分配。
	e.stop()
	raw, err := os.ReadFile("subscription.json")
	var saved feedState
	if err != nil || json.Unmarshal(raw, &saved) != nil {
		t.Fatal("read state", err)
	}
	if err = e.apply(saved, listenerFixture{}); err != nil {
		t.Fatal(err)
	}
	port := e.Ports["\x001\x00N99"]
	if port == 0 {
		t.Fatal("selection lost")
	}
	apply("disable", "N99", 0)
	ln, err := net.Listen("tcp", fmt.Sprintf("127.0.0.1:%d", port))
	if err != nil {
		t.Fatal(err)
	}
	if err := ln.Close(); err != nil {
		t.Fatal(err)
	}
}

// 多选跨多次筛选后可能包含重复项、已启用节点和仍被引用的端口。
// 验证批处理始终操作副本，且只回收所选订阅中可以安全释放的端口。
func TestDesktopMihomoBatchSelection(t *testing.T) {
	id := 1
	const data = "proxies: [{name: A, type: http}, {name: B, type: http}, {name: C, type: http}]"
	f := subscription{ID: id, YAML: data}
	other := subscription{ID: 2, YAML: data}
	s := feedState{Manual: true, Feeds: []subscription{f, other}, Ports: map[string]int{
		f.key("B"): 31002, other.key("A"): 31003,
	}}
	if _, _, err := makeConfig(&s); err != nil {
		t.Fatal(err)
	}
	for _, names := range [][]string{nil, {}, {"A", "missing"}, make([]string, 501)} {
		for _, action := range []string{"enable", "disable"} {
			if _, err := s.change(feedRequest{ID: &id, Action: action, Nodes: names}); err == nil {
				t.Fatalf("accepted invalid %s request", action)
			}
		}
	}
	req := feedRequest{ID: &id, Action: "enable", Nodes: []string{"A", "B", "C", "A"}}
	next, err := s.change(req)
	if err != nil || len(next.Ports) != 4 || next.Ports[f.key("A")] == next.Ports[f.key("C")] ||
		next.Ports[f.key("B")] != 31002 || len(s.Ports) != 2 {
		t.Fatalf("unexpected allocation %v, %v", next.Ports, err)
	}
	req.Action = "disable"
	req.Nodes = []string{"A", "B"}
	off, err := next.change(req)
	if err != nil {
		t.Fatal(err)
	}
	if changed, err := off.reclaim(recycleFixture{}); err != nil || !changed ||
		len(off.Ports) != 3 || off.Ports[f.key("A")] != 0 || off.Ports[f.key("B")] != 31002 ||
		off.Ports[other.key("A")] != 31003 || len(next.Ports) != 4 {
		t.Fatalf("unexpected reclamation %v, %v", off.Ports, err)
	}
}

// 模拟数据库在同目录原子替换成功后才报告提交失败，包括首次导入没有旧文件的情况。
type failedDesktopCommit struct{}

func (failedDesktopCommit) CommitDesktopPorts(_ context.Context, _ string, _ []int, _ map[int]string, install func() error) ([]service.Proxy, error) {
	if err := install(); err != nil {
		return nil, err
	}
	return nil, fmt.Errorf("commit failed")
}
func TestDesktopMihomoCommitRollback(t *testing.T) {
	t.Chdir(t.TempDir())
	s := feedState{Password: "test", Manual: true}
	for _, before := range []string{"", "original"} {
		if before != "" {
			if err := os.WriteFile("subscription.json", []byte(before), 0600); err != nil {
				t.Fatal(err)
			}
		}
		if _, err := saveDesktopState(s, failedDesktopCommit{}, nil, nil); err == nil {
			t.Fatal("错误提交被接受")
		}
		actual, err := os.ReadFile("subscription.json")
		if string(actual) != before || (before == "" && !os.IsNotExist(err)) {
			t.Fatal("旧订阅未恢复", err)
		}
		if _, err := os.Stat("subscription.tmp"); !os.IsNotExist(err) {
			t.Fatal("临时文件未清理")
		}
	}
}

func TestDesktopMihomoHealthSummary(t *testing.T) {
	// 仅传输数量，避免将私有订阅信息发送给菜单栏。
	e := engine{feedState: feedState{Ports: map[string]int{"missing": 31000, "ok": 31001},
		Feeds: []subscription{{Name: "private", nodes: []string{"ok"}}}}}
	summary := e.healthSnapshot("", true)
	if len(summary) != 3 || summary["abnormal"] != 2 || summary["ports"] != 2 {
		t.Fatalf("摘要错误 %v", summary)
	}
	state := e.healthSnapshot("", false)
	if lost, ok := state["missing"].([]int); !ok || len(lost) != 1 || lost[0] != 31000 {
		t.Fatal("缺少已绑定失效端口")
	}
}
