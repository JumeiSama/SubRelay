package server

import (
	"context"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/handler"
	"github.com/Wei-Shaw/sub2api/internal/pkg/ip"
	"github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/server/routes"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

// 用内存连接提供指定的 TCP 对端，不依赖 CI 主机的真实网卡，也不会开放测试端口。
type lanTestConn struct {
	net.Conn
	addr string
}

func (c lanTestConn) RemoteAddr() net.Addr {
	return &net.TCPAddr{IP: net.ParseIP(c.addr), Port: 12345}
}

type lanTestQueue struct {
	net.Listener
	queue []net.Conn
}

func (q *lanTestQueue) Accept() (net.Conn, error) {
	if len(q.queue) == 0 {
		return nil, net.ErrClosed
	}
	conn := q.queue[0]
	q.queue = q.queue[1:]
	return conn, nil
}

func (q *lanTestQueue) Close() error { return nil }

func TestDesktopLANAcceptAndDisconnect(t *testing.T) {
	q := &lanTestQueue{}
	// net.Pipe 的地址不是 TCP。该连接应关闭，后面的合法对端仍能被接受。
	unknown, rejected := net.Pipe()
	t.Cleanup(func() { _ = rejected.Close() })
	q.queue = append(q.queue, unknown)
	clients := []net.Conn{rejected}
	for _, addr := range []string{"192.168.2.2", "203.0.113.2", "127.0.0.1", "192.168.1.2"} {
		server, client := net.Pipe()
		t.Cleanup(func() { _ = client.Close() })
		q.queue = append(q.queue, lanTestConn{server, addr})
		clients = append(clients, client)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	l := &lanListener{q, lanAddress{"en0", netip.MustParsePrefix("192.168.1.25/24")}, ctx, cancel}
	accepted, err := l.Accept()
	require.NoError(t, err)
	require.Equal(t, "192.168.1.2:12345", accepted.RemoteAddr().String())
	// 即使处理器已升级连接，关闭共享也必须断开已接受的客户端。
	require.NoError(t, l.Close())
	for _, client := range clients {
		_ = client.SetReadDeadline(time.Now().Add(time.Second))
		_, err := client.Read(make([]byte, 1))
		require.ErrorIs(t, err, io.EOF)
	}
}

func TestDesktopLANGatewayIgnoresForwardedIP(t *testing.T) {
	cfg := &config.Config{}
	cfg.SetForwardedClientIPSettings(true, []string{"X-Custom-IP"})
	r := newLANGateway(cfg)
	// 走实际网关路由，使用鉴权替身在进入上游前截断请求。管理路径必须
	// 完全不存在，而模型路径必须经过密钥鉴权并使用真实的连接地址。
	auth := middleware.APIKeyAuthMiddleware(func(c *gin.Context) {
		require.Equal(t, "192.168.1.42", ip.GetSecurityClientIP(c, true))
		require.Equal(t, "192.168.1.42", ip.GetClientIP(c))
		c.AbortWithStatus(http.StatusUnauthorized)
	})
	routes.RegisterGatewayRoutes(r, &handler.Handlers{
		Gateway: &handler.GatewayHandler{}, OpenAIGateway: &handler.OpenAIGatewayHandler{},
		AsyncImage: handler.NewAsyncImageHandler(nil, nil),
	}, auth, nil, nil, nil, nil, nil, cfg)
	for path, want := range map[string]int{"/v1/models": 401, "/": 404, "/health": 404, "/api/v1/admin/lan": 404} {
		req := httptest.NewRequest("GET", path, nil)
		req.RemoteAddr = "192.168.1.42:1234"
		for _, header := range []string{"X-Forwarded-For", "CF-Connecting-IP", "X-Real-IP", "X-Custom-IP"} {
			req.Header.Set(header, "1.2.3.4")
		}
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)
		require.Equal(t, want, w.Code, path)
	}
}

func TestDesktopLANRejectsArbitraryBinding(t *testing.T) {
	d := &desktopLAN{}
	r := gin.New()
	r.GET("/", d.handle)
	r.PUT("/", d.handle)
	for _, tc := range []struct {
		method, body string
		status       int
	}{
		{"GET", "", 200},
		{"PUT", "{}", 400},
		{"PUT", `{"enabled":true,"address":{"device":"en0","prefix":"0.0.0.0/0"}}`, 400},
		{"PUT", `{"enabled":true,"address":{"device":"utun8","prefix":"10.0.0.2/8"}}`, 400},
		{"PUT", `{"enabled":false}`, 200},
	} {
		rec := httptest.NewRecorder()
		r.ServeHTTP(rec, httptest.NewRequest(tc.method, "/", strings.NewReader(tc.body)))
		require.Equal(t, tc.status, rec.Code)
		require.Nil(t, d.active)
	}
}
