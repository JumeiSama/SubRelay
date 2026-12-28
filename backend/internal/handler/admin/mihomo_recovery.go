package admin

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/service"
)

// 每个进程各自接收告警。只提取失败类别和发生时间，不把目标、账号、
// 订阅地址或原始日志写入 desktop.log，也不让日志读取线程争用内核生命周期锁。
type coreWarnings struct {
	mu      sync.Mutex
	pending []byte
	latest  time.Time
	message string
	// 部分原生客户端直接使用本地端口。只保留内核生成的 exit-端口号和分类。
	routes map[int]service.DesktopHealth
}

func (w *coreWarnings) Write(p []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	n := len(p)
	for len(p) > 0 {
		line, tail, complete := bytes.Cut(p, []byte{'\n'})
		if limit := 8192 - len(w.pending); limit > 0 {
			w.pending = append(w.pending, line[:min(limit, len(line))]...)
		}
		if !complete {
			break
		}
		text := string(w.pending)
		w.pending = w.pending[:0]
		p = tail
		if !strings.Contains(text, "[TCP] dial ") {
			continue
		}
		_, cause, ok := strings.Cut(text, " error: ")
		if !ok {
			continue
		}
		var summary string
		switch {
		case strings.Contains(cause, "no such host") || strings.Contains(cause, "resolve") || strings.Contains(cause, "dns"):
			summary = "节点域名解析失败，请检查 DNS 或网络"
		case strings.Contains(cause, "dial tcp ") && strings.Contains(cause, "timeout"):
			summary = "上游连接超时，请检查网络或测试另一台服务器"
		case strings.Contains(cause, "connection refused"):
			summary = "上游连接被拒绝，请检查节点服务和端口"
		case strings.Contains(cause, "no route") || strings.Contains(cause, "unreachable"):
			summary = "无法到达上游，请检查网络路由"
		default:
			continue
		}
		w.latest = time.Now()
		w.message = summary
		if _, target, ok := strings.Cut(text, "[TCP] dial exit-"); ok {
			prefix, _, _ := strings.Cut(target, " ")
			if port, err := strconv.Atoi(prefix); err == nil && port >= 31000 && port < 33000 {
				if w.routes == nil {
					w.routes = make(map[int]service.DesktopHealth)
				}
				h := w.routes[port]
				if w.latest.UnixMilli()-h.Failed > 60000 {
					h.Failures = 0
				}
				h.Failures++
				h.Failed = w.latest.UnixMilli()
				h.Cause = summary
				w.routes[port] = h
			}
		}
	}
	return n, nil
}

// 原生内核告警常和网关错误对应同一次连接，不累加两者的次数。
// 一旦网关重新连通，或独立告警超过一分钟，就不再用旧告警判断当前状态。
func (e *engine) portHealth(port int) service.DesktopHealth {
	h := service.DesktopPortHealth(port)
	if e.warnings == nil {
		return h
	}
	e.warnings.mu.Lock()
	warning := e.warnings.routes[port]
	e.warnings.mu.Unlock()
	if warning.Failed > h.Success && time.Since(time.UnixMilli(warning.Failed)) < time.Minute {
		h.Cause = warning.Cause
		h.Failures = max(h.Failures, warning.Failures)
		h.Failed = max(h.Failed, warning.Failed)
	}
	return h
}

func (e *engine) notice() string {
	if !e.alive() && len(e.Ports) > 0 {
		return "内核未运行，托管端口已阻断，可尝试重启内核"
	}
	if len(e.monitor.conflicts) > 0 {
		return fmt.Sprintf("端口 %v 被占用，已单独阻断，释放后自动恢复", e.monitor.conflicts)
	}
	if e.monitor.failures > 0 {
		return "本机入口未响应，正在复检"
	}
	if e.warnings == nil {
		return ""
	}
	e.warnings.mu.Lock()
	defer e.warnings.mu.Unlock()
	if time.Since(e.warnings.latest) > time.Minute {
		return ""
	}
	return e.warnings.latest.Format("15:04:05") + " · " + e.warnings.message
}

func coreCommand(ctx context.Context, config string, check bool) *exec.Cmd {
	dir := os.Getenv("DATA_DIR")
	args := []string{"-d", dir, "-f", filepath.Join(dir, config)}
	if check {
		args = append([]string{"-t"}, args...)
	}
	cmd := exec.CommandContext(ctx, os.Getenv("MIHOMO_BIN"), args...) //nolint:gosec // G702: 启动器指定包内二进制与数据目录，参数为固定配置文件名，不接受订阅或请求中的命令。
	prepareCoreCommand(cmd, dir)
	return cmd
}

// 先在单独的文件中校验。候选内容不合规时保留当前内核和原来的配置文件。
func pendingCorePath() string { return filepath.Join(os.Getenv("DATA_DIR"), "core.check") }

func validateCore(cfg []byte) error {
	pending := pendingCorePath()
	if err := os.WriteFile(pending, cfg, 0600); err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
	defer cancel()
	if coreCommand(ctx, "core.check", true).Run() != nil {
		return errors.New("无法通过 Mihomo 配置校验")
	}
	return nil
}

// 不携带认证信息，请求应在本机被 HTTP 代理以 407 拦截。这样可区分真正
// 在处理请求的监听器与单纯 TCP 握手成功的僵死进程，且无需访问任何公网目标。
func coreResponds(port int, wait time.Duration) bool {
	conn, err := net.DialTimeout("tcp", fmt.Sprintf("127.0.0.1:%d", port), wait)
	if err != nil {
		return false
	}
	defer func() { _ = conn.Close() }()
	if conn.SetDeadline(time.Now().Add(wait)) != nil {
		return false
	}
	if _, err = io.WriteString(conn, "CONNECT health.invalid:443 HTTP/1.1\r\nHost: health.invalid:443\r\n\r\n"); err != nil {
		return false
	}
	line, err := bufio.NewReaderSize(conn, 256).ReadSlice('\n')
	return err == nil && (bytes.HasPrefix(line, []byte("HTTP/1.1 407 ")) || bytes.HasPrefix(line, []byte("HTTP/1.0 407 ")))
}

// 两个进程可能在预检查和实际监听之间竞争端口，另一个代理也能返回 407。
// Mac 桌面端用系统自带的 lsof 一次核对所有监听者，避免把账号的代理凭据发给
// 抢占端口的进程。只在启动时执行，轮询时无需持续创建额外进程。
func ownsCorePorts(pid int, ports []int) error {
	if runtime.GOOS != "darwin" {
		return verifyPlatformListeners(pid, ports)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	output, err := exec.CommandContext(ctx, "/usr/sbin/lsof", "-nP", "-a", "-p", strconv.Itoa(pid), "-iTCP", "-sTCP:LISTEN", "-Fn").Output()
	if err != nil {
		return errors.New("无法核对内核监听端口，已阻断托管线路")
	}
	owned := make(map[int]bool, len(ports))
	for _, line := range strings.Split(string(output), "\n") {
		if num, ok := strings.CutPrefix(line, "n127.0.0.1:"); ok {
			if port, err := strconv.Atoi(num); err == nil {
				owned[port] = true
			}
		}
	}
	for _, port := range ports {
		if !owned[port] {
			return fmt.Errorf("端口 %d 并非当前内核监听，已阻断托管线路", port)
		}
	}
	return nil
}

// 本地端口必须先由旧实例释放。整个切换期间保持托管线路阻断，避免受保护的账号
// 直连或使用其他程序抢占的端口。退出等待和新实例启动共用 engine 锁。
func (e *engine) launch(s feedState, n int, digest [sha256.Size]byte) error {
	service.DesktopCoreBlocked.Store(true)
	service.DesktopCoreGeneration.Add(1)
	e.stop()
	e.feedState = s
	e.warnings = nil
	e.monitor.failures = 0
	e.monitor.ports = nil
	e.monitor.conflicts = nil
	e.monitor.unresponsive = make(map[int]int)
	e.monitor.checked = make(map[int]time.Time)
	e.monitor.cursor = 0
	if len(s.Ports) == 0 {
		e.status = "尚未导入订阅"
		if len(s.Feeds) > 0 {
			e.status = "尚未启用节点，不占用代理端口"
		}
		e.monitor = coreMonitor{}
		return nil
	}
	for _, port := range s.Ports {
		ln, err := net.Listen("tcp", fmt.Sprintf("127.0.0.1:%d", port))
		if err != nil || ln.Close() != nil {
			e.monitor.conflicts = append(e.monitor.conflicts, port)
			continue
		}
		e.monitor.ports = append(e.monitor.ports, port)
	}
	sort.Ints(e.monitor.ports)
	sort.Ints(e.monitor.conflicts)
	if len(e.monitor.ports) == 0 {
		return fmt.Errorf("本机端口 %v 已被占用，已阻断托管线路", e.monitor.conflicts)
	}
	if len(e.monitor.conflicts) > 0 {
		// 只裁剪运行副本中的监听器，保留持久化订阅、账号引用和原始配置摘要。
		// 因此刷新同一来源时不会反复重启可用的节点，端口释放后再恢复完整配置。
		if err := excludeListeners(e.monitor.conflicts); err != nil {
			return err
		}
	}
	// 到此已有完整的持久订阅与一致的数据库记录，失败时由监控从订阅副本重试。
	if err := os.Rename(pendingCorePath(), filepath.Join(os.Getenv("DATA_DIR"), "core.next")); err != nil { //nolint:gosec // G703: 仅在启动器指定的数据目录中替换固定的 core.check 与 core.next。
		return errors.New("内核运行文件无法替换，请检查磁盘和权限")
	}
	cmd := coreCommand(context.Background(), "core.next", false)
	e.warnings = &coreWarnings{}
	cmd.Stdout = e.warnings
	cmd.Stderr = e.warnings
	if cmd.Start() != nil {
		return errors.New("无法启动内核")
	}
	done := make(chan struct{})
	e.cmd = cmd
	e.done = done
	// 只串行化这一代进程的退出和放行。不能使用 engine 自身的锁，因为 stop 会在
	// 持锁时等待 done。先阻断再关闭 done，下一代进程就不会被旧进程的退出误伤。
	var gate sync.Mutex
	go func() {
		_ = cmd.Wait()
		gate.Lock()
		service.DesktopCoreGeneration.Add(1)
		service.DesktopCoreBlocked.Store(true)
		close(done)
		gate.Unlock()
	}()
	deadline := time.Now().Add(8 * time.Second)
	for _, port := range e.monitor.ports {
		for !coreResponds(port, 300*time.Millisecond) {
			if !e.alive() || time.Now().After(deadline) {
				e.stop()
				return fmt.Errorf("内核端口 %d 未就绪，请检查端口或节点配置", port)
			}
			time.Sleep(60 * time.Millisecond)
		}
	}
	if err := ownsCorePorts(cmd.Process.Pid, e.monitor.ports); err != nil {
		e.stop()
		return err
	}
	gate.Lock()
	defer gate.Unlock()
	if !e.alive() {
		return errors.New("内核启动失败")
	}
	// 所有入口都经过应答与归属检查后，才允许后续同步复用本次进程。
	e.activeConfig = digest
	service.PublishDesktopRoutes(s.Password, e.monitor.ports)
	for _, port := range e.monitor.ports {
		e.monitor.checked[port] = time.Now()
	}
	service.DesktopCoreBlocked.Store(false)
	e.status = fmt.Sprintf("已启用 %d 个节点", n)
	if len(e.monitor.conflicts) > 0 {
		e.status += fmt.Sprintf(" · %d 个端口冲突", len(e.monitor.conflicts))
	}
	if blocked := len(s.Ports) - n; blocked > 0 {
		e.status += fmt.Sprintf(" · 已阻断 %d 个失效节点", blocked)
	}
	return nil
}

func (e *engine) restart(reason string) error {
	if len(e.Ports) == 0 {
		return errors.New("请先启用节点")
	}
	// 直接读取最后保存的订阅副本。网络不可用时也能重建，不触发订阅下载、
	// 数据库回收或新节点分配，已有密钥、账号绑定及失效端口全部沿用。
	state := e.feedState
	state.Feeds = append([]subscription(nil), state.Feeds...)
	cfg, n, err := makeConfig(&state)
	if err != nil {
		return err
	}
	defer func() { _ = os.Remove(pendingCorePath()) }()
	if err := validateCore(cfg); err != nil {
		return err
	}
	if err := e.launch(state, n, sha256.Sum256(cfg)); err != nil {
		e.status = err.Error()
		return err
	}
	e.monitor.lastRestart = time.Now().Format("15:04:05") + " · " + reason + "完成"
	e.monitor.history = append([]string{e.monitor.lastRestart}, e.monitor.history...)
	if len(e.monitor.history) > 8 {
		e.monitor.history = e.monitor.history[:8]
	}
	return nil
}

// 操作已经通过内核校验的 JSON，只过滤监听器，透传原始出站参数，避免数字精度变化。
func excludeListeners(conflicts []int) error {
	path := pendingCorePath()
	data, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	var config map[string]json.RawMessage
	var listeners []json.RawMessage
	if json.Unmarshal(data, &config) != nil || json.Unmarshal(config["listeners"], &listeners) != nil {
		return errors.New("无法读取内核配置")
	}
	keep := listeners[:0]
	for _, raw := range listeners {
		var entry struct{ Port int }
		if json.Unmarshal(raw, &entry) != nil {
			return errors.New("无法读取代理端口")
		}
		idx := sort.SearchInts(conflicts, entry.Port)
		if idx == len(conflicts) || conflicts[idx] != entry.Port {
			keep = append(keep, raw)
		}
	}
	config["listeners"], err = json.Marshal(keep)
	if err != nil {
		return err
	}
	data, err = json.Marshal(config)
	if err != nil {
		return err
	}
	return os.WriteFile(path, data, 0600)
}

type coreMonitor struct {
	conflicts    []int
	unresponsive map[int]int
	checked      map[int]time.Time
	history      []string
	ports        []int
	cursor       int
	failures     int
	attempts     []time.Time
	lastRestart  string
}

func (m *coreMonitor) allow(now time.Time) bool {
	for len(m.attempts) > 0 && now.Sub(m.attempts[0]) >= time.Minute {
		m.attempts = m.attempts[1:]
	}
	if len(m.attempts) >= 3 || (len(m.attempts) > 0 && now.Sub(m.attempts[len(m.attempts)-1]) < 8*time.Second) {
		return false
	}
	m.attempts = append(m.attempts, now)
	return true
}

// 每轮至少顺序覆盖 24 个入口，另留 8 个位置给复检、最近活动或报错的节点。
// 最多 16 个并发，避免大订阅耗尽文件描述符；故障按端口累计，不能把两次不同
// 入口的偶发超时合并为内核故障。只检查本机 407，不会向真实上游发送探测。
func (e *engine) checkBatch(now time.Time) bool {
	m := &e.monitor
	batch := make(map[int]bool)
	for port := range m.unresponsive {
		if len(batch) < 8 {
			batch[port] = true
		}
	}
	for i := 0; i < len(m.ports) && len(batch) < 8; i++ {
		p := m.ports[(m.cursor+i)%len(m.ports)]
		h := e.portHealth(p)
		if max(h.Success, h.Failed) > m.checked[p].UnixMilli() {
			batch[p] = true
		}
	}
	for i := 0; i < min(24, len(m.ports)); i++ {
		batch[m.ports[m.cursor%len(m.ports)]] = true
		m.cursor = (m.cursor + 1) % len(m.ports)
	}
	type result struct {
		port int
		ok   bool
	}
	answers := make(chan result, len(batch))
	slots := make(chan struct{}, 16)
	for port := range batch {
		slots <- struct{}{}
		go func(p int) {
			answers <- result{p, coreResponds(p, 650*time.Millisecond)}
			<-slots
		}(port)
	}
	restart := false
	for range batch {
		r := <-answers
		if r.ok {
			delete(m.unresponsive, r.port)
			m.checked[r.port] = now
			continue
		}
		m.unresponsive[r.port]++
		if m.unresponsive[r.port] >= 2 {
			restart = true
		}
	}
	m.failures = len(m.unresponsive)
	return restart
}

func (e *engine) checkCore(now time.Time, woke bool) {
	if len(e.Ports) == 0 {
		return
	}
	m := &e.monitor
	reason := "异常退出后重启"
	if e.alive() && len(m.ports) > 0 {
		switch {
		case e.checkBatch(now):
			reason = "入口无响应后重启"
		case woke:
			reason = "唤醒后重连"
		default:
			// 冲突持续期间不重启。仅在确认至少一个端口空闲后尝试一次恢复。
			if !m.released() {
				return
			}
			reason = "冲突解除后恢复"
		}
	} else if len(m.ports) == 0 && len(m.conflicts) > 0 && !m.released() {
		return
	}
	if m.allow(now) {
		if err := e.restart(reason); err != nil {
			e.status = err.Error()
		}
	}
}
func (m *coreMonitor) released() bool {
	for _, p := range m.conflicts {
		ln, err := net.Listen("tcp", fmt.Sprintf("127.0.0.1:%d", p))
		if err == nil && ln.Close() == nil {
			return true
		}
	}
	return false
}

func (e *engine) watch(closed <-chan struct{}) {
	for {
		// 单独测量等待时间。Unix 时间跨越睡眠，不把慢下载、锁等待和配置校验算进休眠。
		before := time.Now().Unix()
		select {
		case <-closed:
			return
		case <-time.After(5 * time.Second):
		}
		woke := time.Now().Unix()-before >= 30
		e.Lock()
		if e.closed != closed {
			e.Unlock()
			return
		}
		e.checkCore(time.Now(), woke)
		e.Unlock()
	}
}
