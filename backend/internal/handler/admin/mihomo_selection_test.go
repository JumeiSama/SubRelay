package admin

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/service"
)

// 模拟代理 ID 查询和数据库的引用保护。故意返回额外记录，确保无关节点永远不会
// 进入回收候选列表。实际端口分配、配置验证、持久化和进程切换仍走正式路径。
type proxySelectionFixture struct {
	service.AdminService
	proxies   []service.Proxy
	protected int
	checked   [][]int
	commits   int
}

func (f *proxySelectionFixture) GetProxiesByIDs(context.Context, []int64) ([]service.Proxy, error) {
	return f.proxies, nil
}

func (f *proxySelectionFixture) ReclaimDesktopPorts(_ context.Context, ports []int, _ string) (map[int]bool, error) {
	f.checked = append(f.checked, slices.Clone(ports))
	free := map[int]bool{}
	for _, port := range ports {
		if port != f.protected {
			free[port] = true
		}
	}
	return free, nil
}

func (f *proxySelectionFixture) CommitDesktopPorts(_ context.Context, _ string, _ []int, _ map[int]string, install func() error) ([]service.Proxy, error) {
	f.commits++
	return nil, install()
}

func selectionProxy(id int64, port int) service.Proxy {
	return service.Proxy{ID: id, Host: "127.0.0.1", Protocol: "http", Port: port, Username: "desktop", Password: "test"}
}

func TestDesktopMihomoRejectsStaleProxySelection(t *testing.T) {
	// 旧 ID 1 对应的端口已分配给 ID 2；3、4、5 看起来像托管代理，但分别来自
	// 其他实例、不同协议和已回收的端口。即使全部过期也不能触发其他端口的回收。
	f := &proxySelectionFixture{proxies: []service.Proxy{
		selectionProxy(2, 31000), selectionProxy(3, 31000), selectionProxy(4, 31000),
		selectionProxy(5, 31005), selectionProxy(6, 31001),
	}, protected: 31001}
	f.proxies[1].Password = "other"
	f.proxies[2].Protocol = "socks5"
	e := engine{feedState: feedState{
		Manual: true, Password: "test", Ports: map[string]int{"reused": 31000, "bound": 31001},
		Feeds: []subscription{{YAML: "proxies: [{name: reused, type: http}, {name: bound, type: http}]"}},
	}}
	for _, invalid := range [][]int64{nil, {0}, {-1}, {2, 2}, make([]int64, 2001)} {
		if _, err := e.disableProxies(t.Context(), f, invalid); err == nil {
			t.Fatal("accepted invalid proxy IDs")
		}
	}
	stale := []int64{1, 3, 4, 5}
	result, err := e.disableProxies(t.Context(), f, stale)
	if err != nil || !slices.Equal(result.StaleIDs, stale) || len(result.DisabledIDs) != 0 || len(f.checked) != 0 {
		t.Fatalf("stale selection affected current routes: %+v %v", result, err)
	}
	result, err = e.disableProxies(t.Context(), f, []int64{6})
	if err != nil || len(result.DisabledIDs)+len(result.StaleIDs) != 0 || len(f.checked) != 1 ||
		!slices.Equal(f.checked[0], []int{31001}) || f.commits > 0 || len(e.Ports) != 2 {
		t.Fatalf("a protected selection must skip without touching the core: %+v %v", result, err)
	}
}

func TestDesktopMihomoDisableFromProxyTable(t *testing.T) {
	if os.Getenv("MIHOMO_BIN") == "" {
		t.Skip("set MIHOMO_BIN to an absolute path")
	}
	dir := t.TempDir()
	t.Chdir(dir)
	t.Setenv("DATA_DIR", dir)
	// 模拟迁移后的首次修改。只更新当前数据库对应的订阅，旧配置仍能用于切回。
	const profile = "relay_0123456789abcdef01234567"
	t.Setenv("DATABASE_DBNAME", profile)
	if err := os.MkdirAll(filepath.Join("profiles", profile), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile("subscription.json", []byte("original"), 0600); err != nil {
		t.Fatal(err)
	}
	previous := service.DesktopCoreBlocked.Load()
	defer service.DesktopCoreBlocked.Store(previous)
	const data = "proxies: [{name: Same, type: http, server: 127.0.0.1, port: 80}, {name: Other, type: http, server: 127.0.0.1, port: 81}]"
	first, second := subscription{ID: 1, YAML: data}, subscription{ID: 2, YAML: data}
	s := feedState{Manual: true, Password: "test", Feeds: []subscription{first, second}}
	if _, _, err := makeConfig(&s); err != nil {
		t.Fatal(err)
	}
	for _, feed := range s.Feeds {
		var err error
		s, err = s.change(feedRequest{Action: "enable", ID: &feed.ID, Nodes: feed.nodes})
		if err != nil {
			t.Fatal(err)
		}
	}
	e := engine{}
	defer e.stop()
	if err := e.apply(s, listenerFixture{}); err != nil {
		t.Fatal(err)
	}
	// 两个订阅各有一个同名节点，另有被引用和未勾选的节点。整个批次只能提交一次。
	f := &proxySelectionFixture{proxies: []service.Proxy{
		selectionProxy(10, e.Ports[first.key("Same")]), selectionProxy(11, e.Ports[second.key("Same")]),
		selectionProxy(12, e.Ports[first.key("Other")]), selectionProxy(13, e.Ports[second.key("Other")]),
	}, protected: e.Ports[first.key("Other")]}
	result, err := e.disableProxies(t.Context(), f, []int64{11, 12, 10, 99})
	if err != nil || !slices.Equal(result.DisabledIDs, []int64{11, 10}) || !slices.Equal(result.StaleIDs, []int64{99}) ||
		f.commits != 1 || len(f.checked) != 1 || len(f.checked[0]) != 3 || !e.alive() {
		t.Fatalf("unexpected batch result: %+v %v", result, err)
	}
	if original, err := os.ReadFile("subscription.json"); err != nil || string(original) != "original" {
		t.Fatal("inactive profile changed", err)
	}
	raw, err := os.ReadFile(filepath.Join("profiles", profile, "subscription.json"))
	var saved feedState
	if err != nil || json.Unmarshal(raw, &saved) != nil || len(saved.Feeds) != 2 || len(saved.Ports) != 2 ||
		saved.Ports[first.key("Other")] != f.protected || saved.Ports[second.key("Other")] != f.proxies[3].Port {
		t.Fatalf("wrong selection on disk: %v %v", saved.Ports, err)
	}
}
