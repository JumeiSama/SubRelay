package routes

import (
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/handler"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
)

// 直接检查 Gin 注册表，区分“未注册”和“仍能进入处理器但当前没有登录”。
// 两种构建共用服务端代码，因此也需要验证普通简易版仍保留原有入口。
func TestDesktopPanelRoutes(t *testing.T) {
	for _, desktop := range []bool{true, false} {
		r := gin.New()
		group := r.Group("/api/v1")
		settings := service.NewSettingService(nil, &config.Config{RunMode: config.RunModeSimple, LocalDesktop: desktop})
		h := &handler.Handlers{Auth: &handler.AuthHandler{}, Setting: &handler.SettingHandler{}}
		next := func(c *gin.Context) { c.Next() }
		RegisterAuthRoutes(group, h, next, next, nil, settings, nil)
		RegisterUserRoutes(group, h, next, next, settings, nil)
		paths := map[string]bool{}
		for _, route := range r.Routes() {
			paths[route.Path] = true
		}
		for _, path := range []string{"/auth/me", "/keys", "/usage", "/groups/available"} {
			if !paths["/api/v1"+path] {
				t.Errorf("missing %s (desktop=%v)", path, desktop)
			}
		}
		for _, path := range []string{"/auth/login", "/auth/login/2fa", "/auth/refresh", "/auth/logout", "/auth/revoke-all-sessions", "/user/password", "/user/profile", "/user/totp/status", "/user/passkeys", "/auth/register", "/auth/oauth/wechat/payment/callback", "/auth/validate-promo-code", "/user/aff", "/groups/rates", "/subscriptions", "/redeem", "/announcements"} {
			if paths["/api/v1"+path] == desktop {
				t.Errorf("unexpected registration for %s (desktop=%v)", path, desktop)
			}
		}
	}
}
