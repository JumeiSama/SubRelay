package middleware

import (
	"context"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
)

type desktopOwnerFixture struct{}

func (desktopOwnerFixture) GetFirstAdmin(context.Context) (*service.User, error) {
	return &service.User{ID: 42, Role: service.RoleAdmin, Status: service.StatusActive}, nil
}

func TestDesktopSession(t *testing.T) {
	token := strings.Repeat("a", 64)
	for _, test := range []struct {
		session, bearer, peer string
		want                  int
	}{
		{token, token, "127.0.0.1:10000", 204},
		{token, "", "127.0.0.1:10000", 401},
		{token, strings.Repeat("b", 64), "127.0.0.1:10000", 401},
		{"", "", "127.0.0.1:10000", 401},
		{token, token, "192.0.2.34:10000", 401},
	} {
		t.Setenv("SUBRELAY_SESSION", test.session)
		r := gin.New()
		r.GET("/", desktopAuth(desktopOwnerFixture{}), func(c *gin.Context) {
			owner, ok := GetAuthSubjectFromContext(c)
			if !ok || owner.UserID != 42 {
				t.Fatal("data owner lost")
			}
			c.Status(204)
		})
		req := httptest.NewRequest("GET", "/", nil)
		req.RemoteAddr = test.peer
		// 反向代理头不能将非本机连接伪装成来自本机的会话。
		req.Header.Set("X-Forwarded-For", "127.0.0.1")
		req.Header.Set("Authorization", "Bearer "+test.bearer)
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)
		if w.Code != test.want {
			t.Fatalf("got %d, want %d", w.Code, test.want)
		}
	}
}
