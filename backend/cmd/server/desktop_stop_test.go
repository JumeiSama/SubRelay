package main

import (
	"io"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestDesktopStopSignal(t *testing.T) {
	for _, explicit := range []bool{true, false} {
		reader, writer := io.Pipe()
		done := make(chan struct{})
		go func() {
			waitForDesktopStop(reader)
			close(done)
		}()
		if explicit {
			// 保持写端打开，确认停止不再依赖 EOF 或其他进程关闭句柄。
			n, err := writer.Write([]byte{1})
			require.NoError(t, err)
			require.Equal(t, 1, n)
		} else {
			require.NoError(t, writer.Close())
		}
		select {
		case <-done:
		case <-time.After(2 * time.Second):
			t.Fatal("网关没有响应启动器的停止信号")
		}
		require.NoError(t, reader.Close())
		require.NoError(t, writer.Close())
	}
}
