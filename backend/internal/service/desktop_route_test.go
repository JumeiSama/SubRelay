package service

import (
	"context"
	"errors"
	"strings"
	"testing"
)

// 端口被其他程序占用时，入口必须持续拒绝。即使调用方缓存了旧 URL，也不能
// 把本地凭据交给该端口，更不能因代理为空改走直连。
func TestDesktopVerifiedRoutes(t *testing.T) {
	old, blocked := verifiedRoutes.Load(), DesktopCoreBlocked.Load()
	defer func() { verifiedRoutes.Store(old); DesktopCoreBlocked.Store(blocked) }()
	DesktopCoreBlocked.Store(false)
	PublishDesktopRoutes("key", []int{31000, 31001})
	p := Proxy{Host: "127.0.0.1", Protocol: "http", Port: 31001, Username: "desktop", Password: "key"}
	previous := p.URL()
	observe, err := ObserveDesktopRoute(previous)
	if err != nil || observe == nil {
		t.Fatal("可用线路被误拦截")
	}
	observe(nil)
	observe(errors.New("private destination"))
	observe(context.Canceled)
	h := DesktopPortHealth(p.Port)
	if h.Success == 0 || h.Failures != 1 || strings.Contains(h.Cause, "private") {
		t.Fatal("失败或脱敏统计错误", h)
	}
	PublishDesktopRoutes("key", []int{31000})
	if _, err := ObserveDesktopRoute(previous); err == nil || p.URL() != "http://127.0.0.1:0" {
		t.Fatal("冲突端口仍可用")
	}
	p.Port = 31000
	if !p.DesktopAllowed() {
		t.Fatal("其他端口被错误阻断")
	}
	DesktopCoreBlocked.Store(true)
	if p.DesktopAllowed() {
		t.Fatal("退出后仍放行")
	}
}
func TestDesktopStreamResult(t *testing.T) {
	for _, tt := range []struct {
		cancel, done, changed bool
		want                  string
	}{
		{true, true, false, "client_canceled"}, {false, true, true, "completed"}, {false, false, true, "core_switched"}, {false, false, false, "upstream_interrupted"},
	} {
		if result := desktopStreamResult(tt.cancel, tt.done, tt.changed); result != tt.want {
			t.Fatal(result)
		}
	}
}
