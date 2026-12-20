package middleware

import (
	"context"
	"crypto/subtle"
	"net"
	"os"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
)

type desktopOwnerReader interface {
	GetFirstAdmin(context.Context) (*service.User, error)
}

// 本机控制台和网关共享监听地址，不能把来自回环地址的任意请求当作可信请求。
// 两组面板接口只接受启动器本次生成的会话，网关仍由原有 API 密钥中间件保护。
func desktopAuth(users desktopOwnerReader) gin.HandlerFunc {
	session := os.Getenv("SUBRELAY_SESSION")
	return func(c *gin.Context) {
		host, _, err := net.SplitHostPort(c.Request.RemoteAddr)
		if err != nil || !net.ParseIP(host).IsLoopback() || len(session) != 64 ||
			subtle.ConstantTimeCompare([]byte(c.GetHeader("Authorization")), []byte("Bearer "+session)) != 1 {
			AbortWithError(c, 401, "DESKTOP_SESSION_REQUIRED", "请从 SubRelay 应用打开控制台")
			return
		}
		// 旧版密钥、用量和合规确认都引用同一个用户 ID，沿用这条内部记录
		// 可保留归属关系，无需迁移或重新签发客户端密钥。
		owner, err := users.GetFirstAdmin(c.Request.Context())
		if err != nil || owner == nil || !owner.IsActive() || !owner.IsAdmin() {
			AbortWithError(c, 503, "DESKTOP_OWNER_UNAVAILABLE", "无法读取本机数据")
			return
		}
		c.Set(string(ContextKeyUser), AuthSubject{UserID: owner.ID, Concurrency: owner.Concurrency})
		c.Set(string(ContextKeyUserRole), owner.Role)
		c.Set("auth_method", "desktop")
		c.Next()
	}
}
