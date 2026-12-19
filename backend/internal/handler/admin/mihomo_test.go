package admin

import (
	"context"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"strings"
	"testing"
)

// 同名节点跨更新复用端口。订阅无法通过全局规则或 direct 类型放行流量。
func TestDesktopMihomo(t *testing.T) {
	s := feedState{YAML: "proxies: [{name: A, type: http}, {name: B, type: ss}]"}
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
	if len(s.Feeds) != 2 || s.Ports["Tokyo"] != 31000 || s.Ports["\x001\x00Tokyo"] != 31001 || s.Password != "legacy" {
		t.Fatal("migration or isolation failed")
	}
	if _, err := s.change(add); err == nil {
		t.Fatal("duplicate subscription")
	}
	id := 1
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
	if s.Ports["\x002\x00Tokyo"] != 31002 || s.Ports["Tokyo"] != 31000 {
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

// 中间空位应优先复用，仍绑定的旧端口必须继续保留 REJECT。
func TestDesktopMihomoRecycle(t *testing.T) {
	s := feedState{Ports: map[string]int{"live": 31000, "\x001\x00unused": 31001, "\x001\x00bound": 31002},
		Feeds: []subscription{{ID: 0, YAML: "proxies: [{name: live, type: http}, {name: added, type: http}]"}}}
	if !s.reclaim(recycleFixture{}) {
		t.Fatal("unused port not released")
	}
	cfg, _, err := makeConfig(&s)
	if err != nil || s.Ports["added"] != 31001 || s.Ports["live"] != 31000 || !strings.Contains(string(cfg), `"port":31002,"proxy":"REJECT"`) {
		t.Fatal("unsafe reuse", err)
	}
	if s.reclaim(recycleFixture{}) {
		t.Fatal("unexpected second release")
	}
}
