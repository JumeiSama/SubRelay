package server

import (
	"context"
	"database/sql"
	"errors"
	"io"
	"net/http"
	"sync"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/desktopbackup"
	"github.com/Wei-Shaw/sub2api/internal/desktopprofile"
	"github.com/Wei-Shaw/sub2api/internal/handler/admin"
	"github.com/Wei-Shaw/sub2api/internal/pkg/response"
	"github.com/Wei-Shaw/sub2api/internal/repository"
	"github.com/gin-gonic/gin"
	"github.com/lib/pq"
)

type desktopTransfer struct {
	mu sync.Mutex
	db config.DatabaseConfig
}

func registerDesktopTransfer(group *gin.RouterGroup, db config.DatabaseConfig) {
	transfer := &desktopTransfer{db: db}
	group.GET("/transfer", transfer.handle)
	for _, action := range []string{"export", "restore", "cancel", "revert"} {
		group.POST("/transfer/"+action, transfer.handle)
	}
}

// 按流读取严格限定的两个字段。避免默认的 multipart 解析器把大文件写入公共临时目录，
// 也不允许文件名、URL 参数或请求头充当路径、密码或数据库名。
func readTransfer(c *gin.Context, restore bool) (string, []byte, error) {
	limit := int64(16 << 10)
	if restore {
		limit += desktopbackup.MaxFileSize
	}
	if c.Request.ContentLength > limit {
		return "", nil, desktopbackup.ErrTooLarge
	}
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, limit)
	reader, err := c.Request.MultipartReader()
	if err != nil {
		return "", nil, desktopbackup.ErrInvalid
	}
	var password string
	var data []byte
	for {
		part, err := reader.NextPart()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return "", nil, desktopbackup.ErrInvalid
		}
		switch part.FormName() {
		case "password":
			if password != "" {
				return "", nil, desktopbackup.ErrInvalid
			}
			buf, err := io.ReadAll(io.LimitReader(part, 1025))
			if err != nil || len(buf) == 0 || len(buf) > 1024 {
				return "", nil, desktopbackup.ErrPassword
			}
			password = string(buf)
			clear(buf)
		case "file":
			if !restore || data != nil {
				return "", nil, desktopbackup.ErrInvalid
			}
			data, err = io.ReadAll(io.LimitReader(part, desktopbackup.MaxFileSize+1))
			if err != nil {
				return "", nil, desktopbackup.ErrInvalid
			}
			if len(data) > desktopbackup.MaxFileSize {
				return "", nil, desktopbackup.ErrTooLarge
			}
		default:
			return "", nil, desktopbackup.ErrInvalid
		}
	}
	if password == "" || (restore && len(data) == 0) {
		return "", nil, desktopbackup.ErrInvalid
	}
	return password, data, nil
}

func transferError(c *gin.Context, err error) {
	// 不向 WebView 或日志转发 SQL 错误，其中可能包含账号字段或订阅原文。
	switch {
	case errors.Is(err, desktopbackup.ErrTooLarge):
		response.Error(c, http.StatusRequestEntityTooLarge, desktopbackup.ErrTooLarge.Error())
	case errors.Is(err, desktopbackup.ErrPassword):
		response.BadRequest(c, desktopbackup.ErrPassword.Error())
	case errors.Is(err, desktopbackup.ErrInvalid):
		response.BadRequest(c, desktopbackup.ErrInvalid.Error())
	default:
		response.Error(c, http.StatusInternalServerError, "无法完成备份或恢复，请检查磁盘空间和数据文件")
	}
}

func (d *desktopTransfer) handle(c *gin.Context) {
	c.Header("Cache-Control", "no-store")
	// 与局域网网关、普通服务端使用完全不同的注册表。再核对会话来源，防止将来误挂载。
	if c.GetString("auth_method") != "desktop" || d.db.Host != "127.0.0.1" {
		c.AbortWithStatus(http.StatusForbidden)
		return
	}
	// 限制并发解密的内存开销，也防止两次恢复同时覆盖待切换指针。
	if !d.mu.TryLock() {
		response.Error(c, http.StatusConflict, "正在备份或恢复，请稍后重试")
		return
	}
	defer d.mu.Unlock()
	s, err := desktopprofile.Read()
	if err != nil || s.Active != d.db.DBName {
		transferError(c, errors.New("profile unavailable"))
		return
	}
	status := func(counts map[string]int) {
		response.Success(c, gin.H{"pending": s.Pending != "", "canRevert": s.Previous != "" && s.Pending == "", "counts": counts})
	}
	switch c.FullPath() {
	case "/api/v1/admin/transfer":
		status(nil)
		return
	case "/api/v1/admin/transfer/cancel", "/api/v1/admin/transfer/revert":
		if c.FullPath() == "/api/v1/admin/transfer/cancel" && s.Pending != "" {
			name, err := s.Cancel()
			if err != nil {
				transferError(c, err)
				return
			}
			if name != "" {
				// 取消已落盘。即便前端此时关闭，也要清理本次未生效的迁移库。
				db, err := sql.Open("postgres", d.db.DSN())
				if err == nil {
					defer func() { _ = db.Close() }()
					discardStagedDatabase(db, name)
				}
			}
			status(nil)
			return
		} else if c.FullPath() == "/api/v1/admin/transfer/revert" && s.Pending == "" && s.Previous != "" {
			s.Pending = s.Previous
		} else {
			response.Error(c, http.StatusConflict, "数据选择已变更，请重新打开迁移窗口")
			return
		}
		if err := s.Save(); err != nil {
			transferError(c, err)
			return
		}
		status(nil)
		return
	}
	restore := c.FullPath() == "/api/v1/admin/transfer/restore"
	if restore && s.Pending != "" {
		response.Error(c, http.StatusConflict, "已有待切换的数据，请先重启或取消")
		return
	}
	password, data, err := readTransfer(c, restore)
	if err != nil {
		transferError(c, err)
		return
	}
	ctx, cancel := context.WithTimeout(c.Request.Context(), 2*time.Minute)
	defer cancel()
	db, err := sql.Open("postgres", d.db.DSN())
	if err != nil {
		transferError(c, err)
		return
	}
	defer func() { _ = db.Close() }()
	if !restore {
		payload, err := admin.ExportDesktopData(ctx, db, password)
		if err != nil {
			transferError(c, err)
			return
		}
		c.Header("Content-Disposition", `attachment; filename="SubRelay.subrelay"`)
		c.Data(http.StatusOK, "application/octet-stream", payload)
		return
	}
	archive, err := desktopbackup.Open(data, password)
	if err != nil {
		transferError(c, err)
		return
	}
	counts, err := d.stage(ctx, db, &s, archive)
	if err != nil {
		transferError(c, err)
		return
	}
	status(counts)
}

// name 只来自本机创建的随机名称或 Cancel 返回的待清理副本，绝不采用请求中的名称。
func discardStagedDatabase(db *sql.DB, name string) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	_, _ = db.ExecContext(ctx, "DROP DATABASE "+pq.QuoteIdentifier(name))
}

// 在本机新库重建结构和全部关系，完成后只安排下次启动切换，现有服务无需热换连接池。
// 失败清理严格限于本次 CREATE 成功、尚未被选中的新库，不能删除用户的任何既有数据库。
func (d *desktopTransfer) stage(ctx context.Context, db *sql.DB, s *desktopprofile.Selection, archive *desktopbackup.Snapshot) (map[string]int, error) {
	name, err := desktopprofile.NewName()
	if err != nil {
		return nil, err
	}
	if _, err = db.ExecContext(ctx, "CREATE DATABASE "+pq.QuoteIdentifier(name)); err != nil {
		return nil, err
	}
	committed := false
	defer func() {
		if !committed {
			discardStagedDatabase(db, name)
		}
	}()
	cfg := d.db
	cfg.DBName = name
	fresh, err := sql.Open("postgres", cfg.DSN())
	if err != nil {
		return nil, err
	}
	defer func() { _ = fresh.Close() }()
	if err = repository.ApplyMigrations(ctx, fresh); err != nil {
		return nil, err
	}
	if err = archive.Restore(ctx, fresh); err != nil {
		return nil, desktopbackup.ErrInvalid
	}
	feeds, nodes, err := admin.CheckDesktopSubscription(ctx, fresh, archive.Subscription)
	if err != nil {
		return nil, err
	}
	if err = s.Stage(name, archive.TOTPKey, archive.Subscription); err != nil {
		return nil, err
	}
	committed = true
	counts := archive.Counts()
	counts["subscriptions"], counts["nodes"] = feeds, nodes
	return counts, nil
}
