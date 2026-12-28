package server

import (
	"context"
	"errors"
	"log"
	"net"
	"net/http"
	"net/netip"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/pkg/response"
	"github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/gin-gonic/gin"
)

// 保留主机位用于绑定指定网卡，掩码用于检查实际 TCP 来源。Mac 沿用 en 接口。
// Windows 网卡名称可本地化或改名，按链路属性筛选，始终要求用户明确选择私网 IPv4。
type lanAddress struct {
	Device string       `json:"device"`
	Prefix netip.Prefix `json:"prefix"`
}

func lanAddresses() []lanAddress {
	result := []lanAddress{}
	interfaces, _ := net.Interfaces()
	for _, iface := range interfaces {
		if (runtime.GOOS != "windows" && !strings.HasPrefix(iface.Name, "en")) || iface.Flags&net.FlagUp == 0 ||
			iface.Flags&(net.FlagLoopback|net.FlagPointToPoint) != 0 {
			continue
		}
		addrs, err := iface.Addrs()
		if err != nil {
			continue
		}
		for _, addr := range addrs {
			p, err := netip.ParsePrefix(addr.String())
			if err == nil && p.Addr().Is4() && p.Addr().IsPrivate() && p.Bits() > 0 {
				result = append(result, lanAddress{iface.Name, p})
			}
		}
	}
	return result
}

// 在 HTTP 解析之前拒绝其他网段。不能从 X-Forwarded-For 或 Host 判断来源。
type lanListener struct {
	net.Listener
	address lanAddress
	ctx     context.Context
	cancel  context.CancelFunc
}

func (l *lanListener) Accept() (net.Conn, error) {
	for {
		conn, err := l.Listener.Accept()
		if err != nil {
			return nil, err
		}
		// 来源必须是底层 TCP 地址，无法核对的连接与网段外连接一律拒绝。
		remote, ok := conn.RemoteAddr().(*net.TCPAddr)
		if !ok || remote == nil {
			_ = conn.Close()
			continue
		}
		peer := remote.AddrPort().Addr().Unmap()
		if !peer.IsPrivate() || !l.address.Prefix.Contains(peer) {
			_ = conn.Close()
			continue
		}
		// HTTP 升级后的 WebSocket 已脱离 http.Server.Close 管理。每条连接
		// 随本次监听一起取消，普通短连接关闭时及时移除回调，避免累积。
		return &lanConn{conn, context.AfterFunc(l.ctx, func() { _ = conn.Close() })}, nil
	}
}

type lanConn struct {
	net.Conn
	unregister func() bool
}

func (c *lanConn) Close() error {
	c.unregister()
	return c.Conn.Close()
}

func (l *lanListener) Close() error {
	l.cancel()
	return l.Listener.Close()
}

// 每次启动默认关闭。多张网卡只共享用户明确选中的一个地址，切换开关
// 不重启本机服务，不影响本机正在进行的流式请求。
type desktopLAN struct {
	mu      sync.Mutex
	active  *lanListener
	cfg     *config.Config
	gateway *gin.Engine
}

func newLANGateway(cfg *config.Config) *gin.Engine {
	r := gin.New()
	_ = r.SetTrustedProxies(nil)
	// 局域网直连没有可信前置代理。使用空的转发配置，使密钥 IP 白名单、
	// 限流及用量记录都使用 TCP 对端，即使旧配置开启了兼容转发头。
	r.Use(middleware.Recovery(), middleware.RequestLogger(), middleware.SessionBindingContext(nil),
		middleware.Logger(), middleware.CORS(cfg.CORS), middleware.SecurityHeaders(cfg.Security.CSP, nil),
		middleware.ServerTiming(cfg.Server.EnableServerTiming))
	return r
}

func (d *desktopLAN) stopLocked() {
	if d.active != nil {
		_ = d.active.Close()
		d.active = nil
	}
}

func (d *desktopLAN) startLocked(address lanAddress) error {
	if d.active != nil {
		if d.active.address == address {
			return nil
		}
		return errors.New("another LAN interface is active")
	}
	addr := net.JoinHostPort(address.Prefix.Addr().String(), strconv.Itoa(d.cfg.Server.Port))
	socket, err := net.Listen("tcp4", addr)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithCancel(context.Background())
	l := &lanListener{socket, address, ctx, cancel}
	d.active = l
	// 复用主服务的请求大小、超时及 HTTP/2 设置。每次开启使用独立的
	// Server，关闭旧实例不会打断刚刚重新开启的共享。
	srv := ProvideHTTPServer(d.cfg, d.gateway)
	go func() {
		if err := srv.Serve(l); err != nil && !errors.Is(err, net.ErrClosed) {
			log.Printf("LAN gateway stopped: %v", err)
		}
		d.mu.Lock()
		defer d.mu.Unlock()
		if d.active == l {
			d.stopLocked()
		}
	}()
	go func() {
		ticker := time.NewTicker(3 * time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				// DHCP 地址或网段变化后停止共享，不能自动迁到另一张网卡。
				if !slices.Contains(lanAddresses(), address) {
					d.mu.Lock()
					if d.active == l {
						d.stopLocked()
					}
					d.mu.Unlock()
					return
				}
			}
		}
	}()
	return nil
}

func (d *desktopLAN) handle(c *gin.Context) {
	var req struct {
		Enabled *bool      `json:"enabled" binding:"required"`
		Address lanAddress `json:"address"`
	}
	update := c.Request.Method == http.MethodPut
	if update && c.ShouldBindJSON(&req) != nil {
		response.BadRequest(c, "Invalid LAN settings")
		return
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	addresses := lanAddresses()
	if d.active != nil && !slices.Contains(addresses, d.active.address) {
		d.stopLocked()
	}
	if update {
		if !*req.Enabled {
			d.stopLocked()
		} else {
			// 必须重新匹配系统枚举的网卡、IP 和掩码，拒绝任意绑定地址及伪造的宽掩码。
			if !slices.Contains(addresses, req.Address) {
				response.BadRequest(c, "LAN address unavailable")
				return
			}
			if err := d.startLocked(req.Address); err != nil {
				response.Error(c, http.StatusConflict, "Cannot bind LAN address")
				return
			}
		}
	}
	var active *lanAddress
	url := ""
	if d.active != nil {
		active = &d.active.address
		url = "http://" + d.active.Addr().String() + "/v1"
	}
	response.Success(c, gin.H{"addresses": addresses, "active": active, "url": url})
}
