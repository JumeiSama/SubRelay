//go:build !windows

package admin

import "os/exec"

func prepareCoreCommand(cmd *exec.Cmd, dir string) {
	cmd.Env = []string{"HOME=" + dir, "PATH=/usr/bin:/bin"}
}

// macOS 由 ownsCorePorts 的 lsof 分支核验，其余非桌面平台沿用原来的行为。
func verifyPlatformListeners(_ int, _ []int) error { return nil }
