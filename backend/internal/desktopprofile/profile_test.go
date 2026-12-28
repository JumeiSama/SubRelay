package desktopprofile

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/alicebob/miniredis/v2"
	"github.com/stretchr/testify/require"
)

func TestStageCancelPreservesHistory(t *testing.T) {
	t.Chdir(t.TempDir())
	s, err := Read()
	require.NoError(t, err)
	require.Equal(t, Original, s.Active)
	name, err := NewName()
	require.NoError(t, err)
	require.Error(t, s.Stage("../outside", "x", nil))
	require.Error(t, s.Stage(Original, "x", nil))
	require.NoError(t, s.Stage(name, strings.Repeat("ab", 32), []byte("{}")))
	require.FileExists(t, filepath.Join(directory(name), "subscription.json"))
	before, err := Read()
	require.NoError(t, err)
	require.Equal(t, s, before)
	drop, err := s.Cancel()
	require.NoError(t, err)
	require.Equal(t, name, drop)
	require.NoDirExists(t, directory(name))
	require.NoError(t, s.Stage(name, strings.Repeat("ab", 32), nil))

	// 模拟已完成两次切换后取消回退。回退目标有真实数据，不允许交给调用者 DROP。
	s.Previous = s.Pending
	require.NoError(t, s.Save())
	drop, err = s.Cancel()
	require.NoError(t, err)
	require.Empty(t, drop)
	require.FileExists(t, filepath.Join(directory(name), "totp.key"))
	require.Error(t, s.Stage(name, "new", nil))
}

func TestStageCommitFailureRemovesOnlyNewFiles(t *testing.T) {
	t.Chdir(t.TempDir())
	s := Selection{Active: Original}
	name, err := NewName()
	require.NoError(t, err)
	// 让原子替换失败，复现目录权限或目标文件异常时出现的半成品。
	require.NoError(t, os.Mkdir(selectionFile, 0700))
	require.Error(t, s.Stage(name, "test", []byte("{}")))
	require.Empty(t, s.Pending)
	require.NoDirExists(t, directory(name))
	require.NoError(t, os.Mkdir(directory(name), 0700))
	old := filepath.Join(directory(name), "totp.key")
	require.NoError(t, os.WriteFile(old, []byte("keep"), 0600))
	require.Error(t, s.Stage(name, "new", nil))
	data, err := os.ReadFile(old)
	require.NoError(t, err)
	require.Equal(t, "keep", string(data))
}

func TestPrepareSwitchesProfileAndIsolatesCache(t *testing.T) {
	t.Chdir(t.TempDir())
	cache := miniredis.RunT(t)
	cache.RequireAuth("test")
	require.NoError(t, cache.DB(0).Set("cached", "original"))
	require.NoError(t, cache.DB(1).Set("cached", "old"))
	t.Setenv("REDIS_PORT", cache.Port())
	t.Setenv("REDIS_PASSWORD", "test")
	t.Setenv("REDIS_HOST", "127.0.0.1")
	t.Setenv("DATABASE_DBNAME", Original)
	t.Setenv("REDIS_DB", "0")
	t.Setenv("TOTP_ENCRYPTION_KEY", "")
	s := Selection{Active: Original}
	name, err := NewName()
	require.NoError(t, err)
	require.NoError(t, s.Stage(name, strings.Repeat("ab", 32), []byte("{}")))
	require.Equal(t, "subscription.json", SubscriptionPath())
	require.NoError(t, Prepare())
	require.Equal(t, filepath.Join(directory(name), "subscription.json"), SubscriptionPath())
	require.Equal(t, "1", os.Getenv("REDIS_DB"))
	require.Equal(t, strings.Repeat("ab", 32), os.Getenv("TOTP_ENCRYPTION_KEY"))
	require.True(t, cache.DB(0).Exists("cached"))
	require.False(t, cache.DB(1).Exists("cached"))
	s, err = Read()
	require.NoError(t, err)
	require.Equal(t, Selection{Active: name, Previous: Original}, s)
}
