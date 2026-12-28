package desktopbackup

import (
	"bytes"
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func testArchive() archive {
	a := archive{
		Subscription: []byte(`{"Feeds":[{"Name":"测试"}]}`),
		TOTPKey:      strings.Repeat("ab", 32),
		Tables:       make(map[string]tableData),
	}
	for _, def := range tables {
		a.Tables[def.name] = tableData{Columns: []string{"id"}}
	}
	a.Tables["accounts"] = tableData{
		Columns: []string{"id", "credentials"},
		Rows:    []json.RawMessage{json.RawMessage(`["1","secret_token"]`)},
		Count:   1,
	}
	return a
}

func TestEncryptedArchive(t *testing.T) {
	a := testArchive()
	const password = "💡迁移密码有八字"
	first, err := seal(a, password)
	require.NoError(t, err)
	second, err := seal(a, password)
	require.NoError(t, err)
	require.NotEqual(t, first[len(magic):headerLen], second[len(magic):headerLen])
	require.NotEqual(t, first[headerLen:], second[headerLen:])
	for _, marker := range []string{"secret_token", string(a.Subscription), a.TOTPKey, password} {
		require.False(t, bytes.Contains(first, []byte(marker)))
	}
	s, err := Open(first, password)
	require.NoError(t, err)
	require.Equal(t, a.Subscription, s.Subscription)
	require.Equal(t, a.TOTPKey, s.TOTPKey)
	require.Equal(t, a.Tables, s.tables)
	counts := s.Counts()
	counts["accounts"]++
	require.Equal(t, 1, s.Counts()["accounts"])
	out, err := json.Marshal(s)
	require.NoError(t, err)
	require.Equal(t, "{}", string(out))

	_, err = Open(first, password+"!")
	require.ErrorIs(t, err, ErrInvalid)
	for _, index := range []int{0, len(magic) - 1, headerLen - 1, headerLen, len(first) - 1} {
		corrupt := bytes.Clone(first)
		corrupt[index] ^= 1
		_, err = Open(corrupt, password)
		require.ErrorIs(t, err, ErrInvalid)
	}
	for _, n := range []int{0, headerLen, len(first) - 1} {
		_, err = Open(first[:n], password)
		require.ErrorIs(t, err, ErrInvalid)
	}
}

func TestArchiveLimits(t *testing.T) {
	for _, password := range []string{"", "密码不到八字", strings.Repeat("a", 257), "password\xff"} {
		_, err := Open(nil, password)
		require.ErrorIs(t, err, ErrPassword)
		_, err = Export(context.Background(), nil, nil, "", password)
		require.ErrorIs(t, err, ErrPassword)
	}
	require.NoError(t, checkPassword(strings.Repeat("密", 256)))
	large := make([]byte, MaxFileSize+1)
	_, err := Open(large, "password")
	require.ErrorIs(t, err, ErrTooLarge)
	_, err = Export(context.Background(), nil, large[:MaxFileSize], strings.Repeat("ab", 32), "password")
	require.ErrorIs(t, err, ErrTooLarge)
	_, err = Export(context.Background(), nil, nil, strings.Repeat("!!", 32), "password")
	require.Error(t, err)
}

func TestUnknownTablesAreRejected(t *testing.T) {
	a := testArchive()
	a.Tables["settings"] = a.Tables["accounts"]
	delete(a.Tables, "accounts")
	data, err := seal(a, "password")
	require.NoError(t, err)
	_, err = Open(data, "password")
	require.ErrorIs(t, err, ErrInvalid)
}
