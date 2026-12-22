package service

import (
	"context"
	"errors"
	"net"
	"net/url"
	"os"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

// 每代内核只发布已通过应答及进程归属检查的端口。只读映射一次替换，
// 并发请求不会看到正在构造的半张表，也不需要等待订阅管理锁。
type desktopRoutes struct {
	password string
	active   map[int]*routeHealth
}

var verifiedRoutes atomic.Pointer[desktopRoutes]
var DesktopCoreGeneration atomic.Uint64

type DesktopHealth struct {
	Success  int64  `json:"success"`
	Failed   int64  `json:"failed"`
	Failures int    `json:"failures"`
	Cause    string `json:"cause"`
}
type routeHealth struct {
	mu    sync.Mutex
	state DesktopHealth
}

func PublishDesktopRoutes(password string, ports []int) {
	next := &desktopRoutes{password: password, active: make(map[int]*routeHealth, len(ports))}
	for _, port := range ports {
		next.active[port] = &routeHealth{}
	}
	verifiedRoutes.Store(next)
}

func (p *Proxy) IsDesktopRoute() bool {
	return p != nil && p.Host == "127.0.0.1" && p.Username == "desktop" && p.Port >= 31000 && p.Port < 33000
}
func (p *Proxy) DesktopAllowed() bool {
	if !p.IsDesktopRoute() {
		return true
	}
	if DesktopCoreBlocked.Load() {
		return false
	}
	current := verifiedRoutes.Load()
	if current == nil {
		return os.Getenv("SUBRELAY_DESKTOP") != "1"
	}
	return current.password == p.Password && current.active[p.Port] != nil
}

func DesktopPortHealth(port int) DesktopHealth {
	if routes := verifiedRoutes.Load(); routes != nil {
		if h := routes.active[port]; h != nil {
			h.mu.Lock()
			defer h.mu.Unlock()
			return h.state
		}
	}
	return DesktopHealth{}
}

// 在真正发出请求前复检已缓存的 URL。仅保留时间和固定错误分类，不留目标地址、
// 节点凭据或原始错误。收到响应头表示可以建立连接，完整流事件另行判定。
func ObserveDesktopRoute(raw string) (func(error), error) {
	if !strings.HasPrefix(raw, "http://desktop:") {
		return nil, nil
	}
	u, err := url.Parse(raw)
	if err != nil || u.Hostname() != "127.0.0.1" {
		return nil, nil
	}
	port, _ := strconv.Atoi(u.Port())
	pass, _ := u.User.Password()
	p := Proxy{Host: u.Hostname(), Port: port, Username: u.User.Username(), Password: pass}
	if !p.IsDesktopRoute() {
		return nil, nil
	}
	routes := verifiedRoutes.Load()
	if DesktopCoreBlocked.Load() || (routes == nil && os.Getenv("SUBRELAY_DESKTOP") == "1") || (routes != nil && (routes.active[port] == nil || routes.password != pass)) {
		return nil, errors.New("本机代理端口未就绪")
	}
	if routes == nil {
		return nil, nil
	}
	h := routes.active[port]
	return func(err error) {
		if errors.Is(err, context.Canceled) {
			return
		}
		h.mu.Lock()
		defer h.mu.Unlock()
		if err == nil {
			h.state = DesktopHealth{Success: time.Now().UnixMilli()}
			return
		}
		h.state.Failed = time.Now().UnixMilli()
		h.state.Failures++
		var netErr net.Error
		var dns *net.DNSError
		switch {
		case errors.As(err, &dns):
			h.state.Cause = "域名解析失败"
		case errors.As(err, &netErr) && netErr.Timeout():
			h.state.Cause = "连接超时"
		case strings.Contains(err.Error(), "connection refused"):
			h.state.Cause = "连接被拒绝"
		default:
			h.state.Cause = "上游连接失败"
		}
	}, nil
}

// 只有在缺少成功终止事件且当前请求使用托管代理时，才标记内核切换。
// 这是时间相关性记录，不能单凭这一字段归因到具体节点。
func desktopStreamResult(canceled, completed, switched bool) string {
	switch {
	case canceled:
		return "client_canceled"
	case completed:
		return "completed"
	case switched:
		return "core_switched"
	default:
		return "upstream_interrupted"
	}
}
