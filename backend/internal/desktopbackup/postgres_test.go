//go:build integration

package desktopbackup

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/repository"
	"github.com/stretchr/testify/require"
)

// SUBRELAY_TEST_PG_BIN 指向已安装的 PostgreSQL bin 目录，而非用户正在运行的库。
// 只在临时私有目录创建 Unix socket，不监听 TCP，也不读取开发者的连接字符串。
func newDatabases(t *testing.T, ctx context.Context) (*sql.DB, *sql.DB) {
	t.Helper()
	bin := os.Getenv("SUBRELAY_TEST_PG_BIN")
	if bin == "" {
		t.Skip("set SUBRELAY_TEST_PG_BIN to a PostgreSQL 17 bin directory")
	}
	root, err := os.MkdirTemp("/tmp", "subrelay-backup-")
	require.NoError(t, err)
	t.Cleanup(func() { _ = os.RemoveAll(root) })
	data := filepath.Join(root, "db")
	run := func(name string, args ...string) {
		t.Helper()
		cmd := exec.Command(filepath.Join(bin, name), args...)
		out, err := cmd.CombinedOutput()
		require.NoError(t, err, "%s: %s", name, out)
	}
	run("initdb", "-D", data, "-E", "UTF8", "--locale=C", "-U", "postgres", "-A", "trust")
	run("pg_ctl", "-D", data, "-o", "-h '' -F -k "+root, "-l", filepath.Join(root, "log"), "-w", "start")
	t.Cleanup(func() { run("pg_ctl", "-D", data, "-m", "fast", "-w", "stop") })
	open := func(name string) *sql.DB {
		t.Helper()
		db, err := sql.Open("postgres", fmt.Sprintf("host=%s dbname=%s user=postgres sslmode=disable", root, name))
		require.NoError(t, err)
		t.Cleanup(func() { _ = db.Close() })
		return db
	}
	src := open("postgres")
	_, err = src.ExecContext(ctx, "CREATE DATABASE destination")
	require.NoError(t, err)
	dst := open("destination")
	for _, db := range []*sql.DB{src, dst} {
		require.NoError(t, repository.ApplyMigrations(ctx, db))
	}
	return src, dst
}

func TestPostgresRoundTrip(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	src, dst := newDatabases(t, ctx)
	_, err := src.ExecContext(ctx, `
		INSERT INTO users (id,email,password_hash,role) VALUES (9,'owner@example.invalid','hash','admin');
		INSERT INTO groups (id,name,platform,fallback_group_id) VALUES (12,'团队','openai',13),(13,'备用','openai',NULL);
		INSERT INTO groups (id,name,platform) VALUES (14,'模型组','composite');
		INSERT INTO composite_model_routes (group_id,public_model,target_platform,upstream_model)
			VALUES (14,'alias','openai','test-upstream');
		INSERT INTO proxies (id,name,protocol,host,port,username,password,backup_proxy_id,fallback_mode)
			VALUES (22,'primary','http','192.0.2.1',3000,'x','p',23,'proxy'),
			(23,'备用','http','127.0.0.1',31000,'desktop','LOCAL_SECRET',NULL,'none');
		INSERT INTO proxies (id,name,protocol,host,port,password,deleted_at)
			VALUES (24,'已删除但被引用','http','192.0.2.2',3001,'retain',NOW()),
				(25,'未引用','http','192.0.2.3',3002,'OLD_PROXY_SECRET',NOW());
		UPDATE proxies SET backup_proxy_id=24 WHERE id=23;
		INSERT INTO tls_fingerprint_profiles (id,name,cipher_suites) VALUES (42,'mobile','[1,2,3]');
		INSERT INTO accounts (id,name,type,platform,credentials,extra,proxy_id,proxy_fallback_origin_id,priority,schedulable)
			VALUES (87,'主账号','oauth','openai','{"refresh_token":"REFRESH_SECRET","version":9007199254740993}',
			  '{"tls_fingerprint_profile_id":42,"openai_long_context_billing_enabled":true}',23,22,17,false);
		INSERT INTO accounts (id,name,type,platform,parent_account_id,quota_dimension)
			VALUES (72,'子账号','oauth','openai',87,'spark');
		INSERT INTO accounts (id,name,type,platform,deleted_at,credentials)
			VALUES (89,'deleted','oauth','openai',NOW(),'{"token":"OLD_SECRET"}');
		SELECT setval('accounts_id_seq',130);
		INSERT INTO account_groups (account_id,group_id,priority) VALUES (87,12,31);
		INSERT INTO user_allowed_groups (user_id,group_id) VALUES (9,12);
		INSERT INTO user_group_rate_multipliers (user_id,group_id,rate_multiplier) VALUES (9,12,1.1234);
		INSERT INTO scheduled_test_plans (account_id,model_id,enabled) VALUES (87,'example',false);
		INSERT INTO api_keys (id,user_id,key,name,group_id,ip_whitelist) VALUES (50,9,'sk-LOCAL_API_KEY','test',12,'["127.0.0.1"]');
		INSERT INTO settings (key,value) VALUES ('fake_server_setting','DO_NOT_EXPORT');
	`)
	require.NoError(t, err)
	// 这些内容在 SQL 和 COPY 中各有特殊意义，迁移后必须仍是普通字符串。
	notes := "\\N\t\\.\r\n');DROP TABLE accounts;-- 😺"
	_, err = src.ExecContext(ctx, "UPDATE accounts SET notes=$1 WHERE id=87", notes)
	require.NoError(t, err)
	sub := []byte(`{"Feeds":[{"URL":"https://example.invalid/?token=SUB_SECRET"}]}`)
	key := strings.Repeat("cd", 32)
	password := "跨平台迁移密码🔑"
	data, err := Export(ctx, src, sub, key, password)
	require.NoError(t, err)
	for _, marker := range []string{"SUB_SECRET", "REFRESH_SECRET", "LOCAL_SECRET", "LOCAL_API_KEY", password, key} {
		require.False(t, bytes.Contains(data, []byte(marker)))
	}
	snapshot, err := Open(data, password)
	require.NoError(t, err)
	require.Equal(t, 2, snapshot.Counts()["accounts"])
	require.Equal(t, 2, snapshot.Counts()["proxies"])
	require.Equal(t, 1, snapshot.Counts()["api_keys"])
	require.Equal(t, key, snapshot.TOTPKey)
	require.Equal(t, sub, snapshot.Subscription)
	raw, err := json.Marshal(snapshot.tables)
	require.NoError(t, err)
	require.NotContains(t, string(raw), "OLD_SECRET")
	require.NotContains(t, string(raw), "OLD_PROXY_SECRET")
	require.Len(t, snapshot.tables["proxies"].Rows, 3)
	require.NotContains(t, string(raw), "DO_NOT_EXPORT")

	// 故意破坏后置表的列名。前面已写入的行和序列都必须一起撤销。
	last := snapshot.tables["api_keys"]
	saved := last.Columns[0]
	last.Columns[0] = "id); DROP TABLE accounts;--"
	require.Error(t, snapshot.Restore(ctx, dst))
	last.Columns[0] = saved
	var restored bool
	err = dst.QueryRowContext(ctx, `SELECT NOT EXISTS(SELECT FROM users)
		AND NOT EXISTS(SELECT FROM accounts) AND EXISTS(SELECT FROM groups WHERE id=1 AND name='default')
		AND (SELECT NOT is_called FROM accounts_id_seq)`).Scan(&restored)
	require.NoError(t, err)
	require.True(t, restored)
	// 再测试数据库真实外键失败。错误信息不能回显失败记录中的密钥。
	first := snapshot.tables["proxies"]
	deleteBackup := first.Rows
	first.Rows = nil
	snapshot.tables["proxies"] = first
	err = snapshot.Restore(ctx, dst)
	require.Error(t, err)
	require.NotContains(t, err.Error(), "REFRESH_SECRET")
	first.Rows = deleteBackup
	snapshot.tables["proxies"] = first
	require.NoError(t, snapshot.Restore(ctx, dst))
	require.ErrorIs(t, snapshot.Restore(ctx, dst), ErrNotEmpty)

	// 比较每个表所有字段，覆盖 JSONB、父子账号触发器、链接、密钥限制和定时计划。
	for _, def := range tables {
		q := "SELECT COALESCE(jsonb_agg(to_jsonb(q) ORDER BY to_jsonb(q))::text,'[]') FROM (SELECT * FROM public." +
			def.name + " " + def.filter + ") q"
		var before, after string
		require.NoError(t, src.QueryRowContext(ctx, q).Scan(&before))
		require.NoError(t, dst.QueryRowContext(ctx, q).Scan(&after))
		require.Equal(t, before, after, def.name)
	}
	var id int64
	err = dst.QueryRowContext(ctx, `INSERT INTO accounts (name,type,platform)
		VALUES ('new','oauth','openai') RETURNING id`).Scan(&id)
	require.NoError(t, err)
	require.EqualValues(t, 131, id)
}
