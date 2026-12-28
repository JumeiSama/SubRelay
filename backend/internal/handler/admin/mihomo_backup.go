package admin

import (
	"context"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/url"
	"os"

	"github.com/Wei-Shaw/sub2api/internal/desktopbackup"
	"github.com/Wei-Shaw/sub2api/internal/desktopprofile"
)

// 导出期间与订阅保存使用同一把锁，避免恰好在数据库提交前读取到新订阅和旧端口。
// 普通账号、分组变更仍可继续，数据库组件通过只读的一致性快照保留它们之间的关系。
func ExportDesktopData(ctx context.Context, db *sql.DB, password string) ([]byte, error) {
	core.Lock()
	defer core.Unlock()
	data, err := os.ReadFile(desktopprofile.SubscriptionPath())
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	if _, _, err = CheckDesktopSubscription(ctx, db, data); err != nil {
		return nil, err
	}
	return desktopbackup.Export(ctx, db, data, os.Getenv("TOTP_ENCRYPTION_KEY"), password)
}

// 恢复不能把数据库中的一个托管代理指向另一份订阅，也不能在订阅缺失时退回直连。
// 对照持久化凭据和端口，不按名称猜测。同时允许已从订阅消失但仍被引用的阻断端口。
func CheckDesktopSubscription(ctx context.Context, db *sql.DB, data []byte) (int, int, error) {
	var s feedState
	if len(data) > 0 {
		if json.Unmarshal(data, &s) != nil || len(s.Ports) > 2000 || len(s.Password) != 48 || !s.Manual {
			return 0, 0, desktopbackup.ErrInvalid
		}
		if _, err := hex.DecodeString(s.Password); err != nil {
			return 0, 0, desktopbackup.ErrInvalid
		}
		if _, _, err := makeConfig(&s); err != nil {
			return 0, 0, desktopbackup.ErrInvalid
		}
		seen := make(map[int]bool, len(s.Feeds))
		for _, f := range s.Feeds {
			if f.ID < 0 || f.ID > s.Next || seen[f.ID] || f.Name == "" {
				return 0, 0, desktopbackup.ErrInvalid
			}
			seen[f.ID] = true
			if f.URL != "" {
				u, err := url.Parse(f.URL)
				if err != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil {
					return 0, 0, desktopbackup.ErrInvalid
				}
			}
		}
	}
	ports := make(map[int]bool, len(s.Ports))
	for name, p := range s.Ports {
		if name == "" || p < 31000 || p >= 33000 || ports[p] {
			return 0, 0, desktopbackup.ErrInvalid
		}
		ports[p] = true
	}
	rows, err := db.QueryContext(ctx, `SELECT port,protocol='http' AND COALESCE(password,'')=$1
        FROM public.proxies WHERE host='127.0.0.1' AND username='desktop'
        AND port BETWEEN 31000 AND 32999 AND deleted_at IS NULL`, s.Password)
	if err != nil {
		return 0, 0, err
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var p int
		var valid bool
		if err := rows.Scan(&p, &valid); err != nil {
			return 0, 0, err
		}
		if !valid || !ports[p] {
			return 0, 0, desktopbackup.ErrInvalid
		}
		delete(ports, p)
	}
	if err = rows.Err(); err != nil {
		return 0, 0, err
	}
	if len(ports) != 0 {
		return 0, 0, desktopbackup.ErrInvalid
	}
	return len(s.Feeds), len(s.Ports), nil
}
