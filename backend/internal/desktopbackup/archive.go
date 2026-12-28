// Package desktopbackup transfers the local console's account pool between
// desktop installations. It never includes executable SQL or server plugins.
package desktopbackup

import (
	"bytes"
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"database/sql"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"unicode/utf8"

	"golang.org/x/crypto/argon2"
)

const (
	// MaxFileSize 限制整个文件，包括版本、盐、随机 nonce 和认证标签。
	// 不接受压缩流，以免一个小文件在恢复时解压出远超限制的内容。
	MaxFileSize = 64 << 20
	magic       = "SubRelay\x00\x01"
	saltLen     = 16
	headerLen   = len(magic) + saltLen
)

var (
	ErrPassword = errors.New("迁移密码需为 8 至 256 个字符")
	ErrTooLarge = errors.New("迁移包超过 64 MiB 上限")
	ErrInvalid  = errors.New("迁移密码错误、文件损坏或格式不兼容")
	ErrNotEmpty = errors.New("仅允许恢复到新建的空数据库")
)

// Snapshot 敏感字段不参与默认 JSON 序列化。预览接口只应返回 Counts()，
// 不向控制台发送数据库原始凭据、订阅地址或 TOTP 密钥。
type Snapshot struct {
	Subscription []byte `json:"-"`
	TOTPKey      string `json:"-"`
	tables       map[string]tableData
}

type archive struct {
	Subscription []byte               `json:"subscription"`
	TOTPKey      string               `json:"totp_key"`
	Tables       map[string]tableData `json:"tables"`
}

// Counts 返回单独的计数副本。软删除的记录不会重新激活或计入可见数据。
func (s *Snapshot) Counts() map[string]int {
	counts := make(map[string]int, len(s.tables))
	for name, t := range s.tables {
		counts[name] = t.Count
	}
	return counts
}

func checkPassword(password string) error {
	n := utf8.RuneCountInString(password)
	if n < 8 || n > 256 || !utf8.ValidString(password) {
		return ErrPassword
	}
	return nil
}

func validKey(key string) bool {
	if len(key) != 64 {
		return false
	}
	_, err := hex.DecodeString(key)
	return err == nil
}

// 每个版本的派生参数固定在本机代码，文件无法指定任意内存或迭代次数。
// 每次导出单独生成盐；Go 的随机 nonce GCM 会自行生成、封装和读取 nonce。
func newAEAD(password string, salt []byte) (cipher.AEAD, error) {
	key := argon2.IDKey([]byte(password), salt, 3, 64*1024, 2, 32)
	defer clear(key)
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	return cipher.NewGCMWithRandomNonce(block)
}

// Export 由调用方在订阅变更锁下提供同一时间点的订阅文件。数据库部分只读，
// 先完成快照、释放数据库事务再执行密码派生，避免长时间占用数据库连接。
func Export(ctx context.Context, db *sql.DB, subscription []byte, totpKey, password string) ([]byte, error) {
	if err := checkPassword(password); err != nil {
		return nil, err
	}
	if !validKey(totpKey) {
		return nil, errors.New("本机两步验证密钥无效")
	}
	if len(subscription) > MaxFileSize {
		return nil, ErrTooLarge
	}
	tables, err := readTables(ctx, db, MaxFileSize-base64.StdEncoding.EncodedLen(len(subscription)))
	if err != nil {
		return nil, err
	}
	return seal(archive{subscription, totpKey, tables}, password)
}

func seal(contents archive, password string) ([]byte, error) {
	plain, err := json.Marshal(contents)
	if err != nil {
		return nil, err
	}
	defer clear(plain)
	header := make([]byte, headerLen)
	copy(header, magic)
	if _, err = rand.Read(header[len(magic):]); err != nil {
		return nil, err
	}
	aead, err := newAEAD(password, header[len(magic):])
	if err != nil {
		return nil, err
	}
	if len(plain)+len(header)+aead.Overhead() > MaxFileSize {
		return nil, ErrTooLarge
	}
	// 文件头也受认证，密码和派生密钥均不写入文件。密文之前仅有格式标识和随机盐。
	return aead.Seal(header, nil, plain, header), nil //nolint:gosec // G407: NewGCMWithRandomNonce 要求传 nil，标准库为每次 Seal 生成独立随机 nonce。
}

// Open 在任何数据库写入前验证整个迁移包。相同的失败提示不泄露哪部分凭据有误。
func Open(data []byte, password string) (*Snapshot, error) {
	if err := checkPassword(password); err != nil {
		return nil, err
	}
	if len(data) > MaxFileSize {
		return nil, ErrTooLarge
	}
	if len(data) <= headerLen || !bytes.HasPrefix(data, []byte(magic)) {
		return nil, ErrInvalid
	}
	aead, err := newAEAD(password, data[len(magic):headerLen])
	if err != nil {
		return nil, err
	}
	plain, err := aead.Open(nil, nil, data[headerLen:], data[:headerLen])
	if err != nil {
		return nil, ErrInvalid
	}
	defer clear(plain)
	var a archive
	if json.Unmarshal(plain, &a) != nil || !validKey(a.TOTPKey) || len(a.Tables) != len(tables) {
		return nil, ErrInvalid
	}
	for _, def := range tables {
		t, ok := a.Tables[def.name]
		if !ok || len(t.Columns) == 0 || t.Count < 0 || t.Count > len(t.Rows) || t.HighWater < 0 {
			return nil, ErrInvalid
		}
	}
	return &Snapshot{Subscription: a.Subscription, TOTPKey: a.TOTPKey, tables: a.Tables}, nil
}
