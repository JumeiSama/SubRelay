// Package desktopprofile keeps each restored database and its subscription
// together. Both desktop launchers retain their original data directory.
package desktopprofile

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/redis/go-redis/v9"
)

const (
	Original      = "sub2api"
	selectionFile = "desktop-profiles.json"
)

// 只接受本机生成的数据库名称。迁移文件没有选择数据库、文件路径或执行命令的能力。
var restoredName = regexp.MustCompile("^relay_[0-9a-f]{24}$")

type Selection struct {
	Active   string
	Previous string
	Pending  string
}

func NewName() (string, error) {
	var id [12]byte
	if _, err := rand.Read(id[:]); err != nil {
		return "", err
	}
	return "relay_" + hex.EncodeToString(id[:]), nil
}

func (s Selection) valid() bool {
	for _, name := range []string{s.Active, s.Previous, s.Pending} {
		if name != "" && name != Original && !restoredName.MatchString(name) {
			return false
		}
	}
	return s.Active != "" && s.Active != s.Pending && s.Active != s.Previous
}

func Read() (Selection, error) {
	data, err := os.ReadFile(selectionFile)
	if errors.Is(err, os.ErrNotExist) {
		return Selection{Active: Original}, nil
	}
	var s Selection
	if err != nil || json.Unmarshal(data, &s) != nil || !s.valid() {
		return Selection{}, errors.New("无法读取桌面数据选择文件")
	}
	return s, nil
}

// 只在新数据库、密钥、订阅均落盘后才提交这一份指针。中途失败时原来的实例仍然
// 使用原数据库和原订阅，重启也不会把不同来源的账号和代理端口拼在一起。
func (s Selection) Save() error {
	if !s.valid() {
		return errors.New("无效的桌面数据选择")
	}
	data, err := json.Marshal(s)
	if err != nil {
		return err
	}
	f, err := os.CreateTemp(".", ".desktop-profiles-*")
	if err != nil {
		return err
	}
	defer func() { _ = os.Remove(f.Name()) }()
	if _, err = f.Write(data); err == nil {
		err = f.Sync()
	}
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return err
	}
	return os.Rename(f.Name(), selectionFile)
}

func directory(name string) string {
	if !restoredName.MatchString(name) {
		return "."
	}
	return filepath.Join("profiles", name)
}

// 在启动阶段绑定目录，运行中提交待恢复项不会影响正在刷新的订阅。
func SubscriptionPath() string {
	return filepath.Join(directory(os.Getenv("DATABASE_DBNAME")), "subscription.json")
}

// Stage 只接收本次新建的独立数据库。若写入文件或提交指针时中断，
// 只清理本次确实创建成功的目录，避免碰到已有账号的密钥。
func (s *Selection) Stage(name, key string, subscription []byte) (err error) {
	if !restoredName.MatchString(name) || s.Pending != "" || name == s.Active || name == s.Previous {
		return errors.New("无效的迁移目录")
	}
	if err := os.MkdirAll("profiles", 0700); err != nil {
		return err
	}
	dir := directory(name)
	if err := os.Mkdir(dir, 0700); err != nil {
		return err
	}
	defer func() {
		if err != nil {
			discardFiles(name)
		}
	}()
	if err := os.WriteFile(filepath.Join(dir, "totp.key"), []byte(key), 0600); err != nil {
		return err
	}
	if len(subscription) > 0 {
		if err := os.WriteFile(filepath.Join(dir, "subscription.json"), subscription, 0600); err != nil {
			return err
		}
	}
	next := *s
	next.Pending = name
	if err := next.Save(); err != nil {
		return err
	}
	*s = next
	return nil
}

// Cancel 持久化取消后才允许清理新建且从未激活的副本。取消“切回上一份”
// 时 Pending 指向真实的历史数据，必须同时保留密钥、订阅和数据库。
func (s *Selection) Cancel() (string, error) {
	if !s.valid() || s.Pending == "" {
		return "", errors.New("没有可取消的切换")
	}
	name := s.Pending
	next := *s
	next.Pending = ""
	if err := next.Save(); err != nil {
		return "", err
	}
	*s = next
	if name == s.Previous || !restoredName.MatchString(name) {
		return "", nil
	}
	discardFiles(name)
	return name, nil
}

func discardFiles(name string) {
	if !restoredName.MatchString(name) {
		return
	}
	// 只移除应用自己写入的两个文件。绝不递归删除用户后来放入的文件。
	dir := directory(name)
	_ = os.Remove(filepath.Join(dir, "subscription.json"))
	_ = os.Remove(filepath.Join(dir, "totp.key"))
	_ = os.Remove(dir)
}

// 只在切换时清空本机为迁移数据预留的 Redis 1 号库。默认库保留给原数据。
// 即使两个来源使用同一个数字 ID，也不能沿用上一套账号的调度、授权或代理缓存。
func resetRestoredCache(ctx context.Context) error {
	port, err := strconv.ParseUint(os.Getenv("REDIS_PORT"), 10, 16)
	secret := os.Getenv("REDIS_PASSWORD")
	if err != nil || port == 0 || secret == "" || os.Getenv("REDIS_HOST") != "127.0.0.1" {
		return errors.New("找不到桌面缓存")
	}
	client := redis.NewClient(&redis.Options{Addr: net.JoinHostPort("127.0.0.1", strconv.Itoa(int(port))), Password: secret, DB: 1})
	defer func() { _ = client.Close() }()
	return client.FlushDB(ctx).Err()
}

// Prepare 在配置加载和所有后台任务之前运行。不完整的选择文件或密钥会阻止启动，
// 避免读取失败后静默使用另一套账号。原版启动器每次启动都传入原始 totp.key。
func Prepare() error {
	s, err := Read()
	if err != nil {
		return err
	}
	target := s.Active
	if s.Pending != "" {
		target = s.Pending
	}
	if target != Original {
		key, err := os.ReadFile(filepath.Join(directory(target), "totp.key"))
		if err != nil {
			return errors.New("无法读取已迁移数据的密钥")
		}
		secret := strings.TrimSpace(string(key))
		if raw, err := hex.DecodeString(secret); err != nil || len(raw) != 32 {
			return errors.New("已迁移数据的密钥无效")
		}
		if s.Pending != "" {
			ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
			defer cancel()
			if err := resetRestoredCache(ctx); err != nil {
				return errors.New("迁移缓存初始化失败，请重启应用")
			}
		}
		if err = os.Setenv("TOTP_ENCRYPTION_KEY", secret); err != nil {
			return err
		}
		if err = os.Setenv("REDIS_DB", "1"); err != nil {
			return err
		}
	}
	if err = os.Setenv("DATABASE_DBNAME", target); err != nil {
		return err
	}
	if s.Pending != "" {
		s.Previous, s.Active, s.Pending = s.Active, target, ""
		return s.Save()
	}
	return nil
}
