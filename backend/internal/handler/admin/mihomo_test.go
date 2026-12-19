package admin

import (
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
