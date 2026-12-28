package desktopbackup

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"slices"
	"strconv"
	"strings"

	"github.com/lib/pq"
)

// 顺序按外键依赖排列。表、过滤条件和排序均写死在程序内，文件不能指定查询、
// 插件、函数或任意路径。桌面端不迁移站点配置、使用历史、登录会话和缓存。
// 保留分组与代理的软删除标记，避免已有的回退引用变成指向新节点的悬空 ID。
// 父账号要在影子账号前写入，数据库的插入触发器会从父账号读取调度配置。
type tableDef struct {
	name   string
	filter string
}

const accountFilter = `WHERE deleted_at IS NULL OR id IN (
	SELECT parent_account_id FROM public.accounts WHERE deleted_at IS NULL
)`

var tables = []tableDef{
	{"users", "WHERE deleted_at IS NULL"},
	{"groups", ""},
	{"composite_model_routes", "WHERE deleted_at IS NULL"},
	// 旧版可能已软删除仍被引用的代理。保留引用链，让这类账号继续阻断；
	// 不再使用的已删除代理无需携带旧密码。使用 UNION 去重，环形备用也能终止。
	{"proxies", `WHERE id IN (
		WITH RECURSIVE needed(id) AS (
			(SELECT id FROM public.proxies WHERE deleted_at IS NULL
			 UNION SELECT proxy_id FROM public.accounts ` + accountFilter + `
			 UNION SELECT proxy_fallback_origin_id FROM public.accounts ` + accountFilter + `)
			UNION
			SELECT p.backup_proxy_id FROM public.proxies p JOIN needed n ON n.id = p.id
			WHERE p.backup_proxy_id IS NOT NULL
		) SELECT id FROM needed
	)`},
	{"tls_fingerprint_profiles", ""},
	{"accounts", accountFilter + " ORDER BY parent_account_id IS NOT NULL, id"},
	{"account_groups", "WHERE account_id IN (SELECT id FROM public.accounts WHERE deleted_at IS NULL)"},
	{"api_keys", "WHERE deleted_at IS NULL AND user_id IN (SELECT id FROM public.users WHERE deleted_at IS NULL)"},
	{"user_allowed_groups", "WHERE user_id IN (SELECT id FROM public.users WHERE deleted_at IS NULL)"},
	{"user_group_rate_multipliers", "WHERE user_id IN (SELECT id FROM public.users WHERE deleted_at IS NULL)"},
	{"scheduled_test_plans", "WHERE account_id IN (SELECT id FROM public.accounts WHERE deleted_at IS NULL)"},
}

type tableData struct {
	Columns   []string          `json:"columns"`
	Rows      []json.RawMessage `json:"rows"`
	Count     int               `json:"count"`
	HighWater int64             `json:"high_water,omitempty"`
}

// 列名只取自本机已迁移的库。按名称排序，使旧版逐次升级与全新安装的物理列顺序
// 即使不同也能互相迁移。若字段集合不匹配，宁可拒绝恢复也不漏掉绑定或权限。
func columns(ctx context.Context, tx *sql.Tx, name string) ([]string, error) {
	rows, err := tx.QueryContext(ctx, "SELECT * FROM public."+pq.QuoteIdentifier(name)+" LIMIT 0")
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	cols, err := rows.Columns()
	slices.Sort(cols)
	return cols, err
}

func readTables(ctx context.Context, db *sql.DB, remaining int) (map[string]tableData, error) {
	if remaining <= 0 {
		return nil, ErrTooLarge
	}
	// 所有表共享同一个 MVCC 快照。即使同时有用户编辑分组、后台更新凭据，
	// 归属、代理和账号数据也不会来自两次不同的数据库提交。
	tx, err := db.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelRepeatableRead, ReadOnly: true})
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()
	result := make(map[string]tableData, len(tables))
	for _, def := range tables {
		t, err := readTable(ctx, tx, def, &remaining)
		if err != nil {
			return nil, fmt.Errorf("读取 %s: %w", def.name, err)
		}
		result[def.name] = t
	}
	return result, tx.Commit()
}

func readTable(ctx context.Context, tx *sql.Tx, def tableDef, remaining *int) (tableData, error) {
	var t tableData
	cols, err := columns(ctx, tx, def.name)
	if err != nil {
		return t, err
	}
	t.Columns = cols
	if slices.Contains(cols, "id") {
		// 不能只保存 MAX(id)。最高 ID 可能已被删除，但旧路由仍引用它，复用会串号。
		err = tx.QueryRowContext(ctx, `SELECT COALESCE(pg_sequence_last_value(
			pg_get_serial_sequence($1,'id')::regclass),0)`, "public."+def.name).Scan(&t.HighWater)
		if err != nil {
			return t, err
		}
	}
	// 按 PostgreSQL 文本格式逐行读取。数值和 JSONB 不经过 float64，
	// SQL NULL、JSON null、空字符串和含换行符的密钥均可精确区分。
	exprs := make([]string, len(cols))
	for i, col := range cols {
		exprs[i] = pq.QuoteIdentifier(col) + "::text"
	}
	live := "TRUE"
	if slices.Contains(cols, "deleted_at") {
		live = "deleted_at IS NULL"
	}
	query := "SELECT array_to_json(ARRAY[" + strings.Join(exprs, ",") + "]), " +
		live + " FROM public." + pq.QuoteIdentifier(def.name) + " " + def.filter
	rows, err := tx.QueryContext(ctx, query)
	if err != nil {
		return t, err
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var raw []byte
		var active bool
		if err = rows.Scan(&raw, &active); err != nil {
			return t, err
		}
		*remaining -= len(raw) + 1
		if *remaining < 0 {
			return t, ErrTooLarge
		}
		t.Rows = append(t.Rows, raw)
		if active {
			t.Count++
		}
	}
	return t, rows.Err()
}

// Restore 仅写到调用方创建且已执行 ApplyMigrations 的新库。再次检查目标状态，
// 防止调用方误传了正在使用的连接。只有预置的默认组允许被替换，异常时整笔回滚。
func (s *Snapshot) Restore(ctx context.Context, db *sql.DB) error {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if _, err = tx.ExecContext(ctx, "SET LOCAL lock_timeout = '3s'"); err != nil {
		return err
	}
	for _, def := range tables {
		name := "public." + pq.QuoteIdentifier(def.name)
		if _, err = tx.ExecContext(ctx, "LOCK TABLE "+name+" IN SHARE ROW EXCLUSIVE MODE"); err != nil {
			return err
		}
		query := "SELECT EXISTS(SELECT FROM " + name + ")"
		if def.name == "groups" {
			query = "SELECT EXISTS(SELECT FROM public.groups WHERE id <> 1 OR name <> 'default')"
		}
		var exists bool
		if err = tx.QueryRowContext(ctx, query).Scan(&exists); err != nil {
			return err
		}
		if exists {
			return ErrNotEmpty
		}
	}
	if _, err = tx.ExecContext(ctx, "DELETE FROM public.groups WHERE id=1 AND name='default'"); err != nil {
		return err
	}
	for _, def := range tables {
		if err = writeTable(ctx, tx, def.name, s.tables[def.name]); err != nil {
			// PostgreSQL 的原始错误可能包含凭据值或完整失败行，不将其交给日志或 UI。
			return fmt.Errorf("恢复 %s 失败，请核对迁移包和软件版本", def.name)
		}
	}
	var owner bool
	err = tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT FROM public.users
		WHERE role='admin' AND status='active' AND deleted_at IS NULL)`).Scan(&owner)
	if err != nil {
		return err
	}
	if !owner {
		return errors.New("迁移包中缺少可用的本机管理员")
	}
	// 已在原库完成的桌面分组升级不应再次运行，特别是它曾依据未迁移的使用记录
	// 判断分组能否合并。此处仅写入固定标记，不导入任意 settings 键值。
	if _, err = tx.ExecContext(ctx, `INSERT INTO public.settings (key,value,updated_at)
		VALUES ('subrelay_desktop_default_groups_v1','1',NOW()) ON CONFLICT (key) DO NOTHING`); err != nil {
		return err
	}
	return tx.Commit()
}

func writeTable(ctx context.Context, tx *sql.Tx, name string, t tableData) error {
	cols, err := columns(ctx, tx, name)
	if err != nil {
		return err
	}
	if !slices.Equal(cols, t.Columns) {
		return ErrInvalid
	}
	if len(t.Rows) != 0 {
		// 同表的自引用（备用代理、回退分组、父子账号）由单条 COPY 在语句末尾检查。
		// 仅使用本地列名，由 pq 参数编码器转义每个值，不解释归档内的 SQL 或 COPY 文本。
		stmt, err := tx.PrepareContext(ctx, pq.CopyInSchema("public", name, cols...))
		if err != nil {
			return err
		}
		defer func() { _ = stmt.Close() }()
		args := make([]any, len(cols))
		for _, row := range t.Rows {
			var fields []*string
			if json.Unmarshal(row, &fields) != nil || len(fields) != len(cols) {
				return ErrInvalid
			}
			for i, field := range fields {
				args[i] = field
			}
			if _, err = stmt.ExecContext(ctx, args...); err != nil {
				return err
			}
		}
		result, err := stmt.ExecContext(ctx)
		if err != nil {
			return err
		}
		if n, err := result.RowsAffected(); err != nil || n != int64(len(t.Rows)) {
			return ErrInvalid
		}
	}
	if slices.Contains(cols, "id") {
		// ALTER ... RESTART 跟随事务回滚；setval 在回滚时仍然生效。
		// 先取实际最大 ID，兼容手动插入历史记录但序列落后的数据库。
		var high int64
		err = tx.QueryRowContext(ctx, "SELECT COALESCE(MAX(id),0) FROM public."+pq.QuoteIdentifier(name)).Scan(&high)
		if err != nil {
			return err
		}
		high = max(high, t.HighWater)
		if high == math.MaxInt64 {
			return ErrInvalid
		}
		_, err = tx.ExecContext(ctx, "ALTER SEQUENCE public."+pq.QuoteIdentifier(name+"_id_seq")+
			" RESTART WITH "+strconv.FormatInt(high+1, 10))
	}
	return err
}
