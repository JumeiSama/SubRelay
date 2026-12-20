package middleware

import (
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/service"
)

// 在两种网关协议共用的判断处覆盖旧库升级场景。否则简易模式的提前返回
// 可能将已经过期、达到上限或属于其他用户的密钥变成无限额密钥。
func TestDesktopKeyRejection(t *testing.T) {
	past := time.Now().Add(-time.Hour)
	admin := &service.User{Role: service.RoleAdmin}
	for name, key := range map[string]service.APIKey{
		"ordinary user":  {User: &service.User{Role: service.RoleUser}},
		"expired":        {User: admin, ExpiresAt: &past},
		"expired status": {User: admin, Status: service.StatusAPIKeyExpired},
		"exhausted":      {User: admin, Status: service.StatusAPIKeyQuotaExhausted},
		"budget":         {User: admin, Quota: 1},
		"rolling budget": {User: admin, RateLimit5h: 1},
	} {
		t.Run(name, func(t *testing.T) {
			if desktopKeyRejection(&key) == "" {
				t.Fatal("restricted key was accepted")
			}
		})
	}
	if reason := desktopKeyRejection(&service.APIKey{User: admin, Status: service.StatusAPIKeyActive}); reason != "" {
		t.Fatal(reason)
	}
}
