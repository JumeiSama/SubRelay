package admin

import (
	"errors"
	"os"
	"os/exec"
	"syscall"

	processnet "github.com/shirou/gopsutil/v4/net"
)

// 只传递 Windows 运行库需要的路径，绝不把会话、数据库密码和 TOTP 密钥
// 从服务环境继承给内核。隐藏独立控制台，重启线路时不会弹出命令提示符。
func prepareCoreCommand(cmd *exec.Cmd, dir string) {
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: 0x08000000}
	cmd.Env = []string{"HOME=" + dir, "USERPROFILE=" + dir, "SystemRoot=" + os.Getenv("SystemRoot"),
		"TEMP=" + os.TempDir(), "TMP=" + os.TempDir()}
}

func verifyPlatformListeners(pid int, ports []int) error {
	// gopsutil 在 Windows 通过 GetExtendedTcpTable 一次取得 IPv4 监听者 PID。
	// 仅收到 407 不足以证明监听者是当前内核，端口抢占时必须在发出凭据前阻断。
	conns, err := processnet.ConnectionsPid("tcp4", int32(pid))
	if err != nil {
		return errors.New("无法核对内核监听端口，已阻断托管线路")
	}
	owned := make(map[int]bool, len(ports))
	for _, c := range conns {
		if c.Status == "LISTEN" && c.Laddr.IP == "127.0.0.1" && int(c.Pid) == pid {
			owned[int(c.Laddr.Port)] = true
		}
	}
	for _, p := range ports {
		if !owned[p] {
			return errors.New("监听者不属于当前内核，已阻断托管线路")
		}
	}
	return nil
}
