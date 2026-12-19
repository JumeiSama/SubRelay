package admin

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"strings"
	"sync"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/pkg/response"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"gopkg.in/yaml.v3"
)

// 订阅仅提供出站节点。控制端口、DNS、脚本与分流规则均由桌面端控制。
type feedState struct {
	URL      string
	YAML     string
	Ports    map[string]int
	Password string
	Updated  time.Time
}
type engine struct {
	sync.Mutex
	feedState
	cmd    *exec.Cmd
	done   chan struct{}
	status string
}

var core engine

// 退出时等待子进程释放监听端口，防止重启后旧节点继续处理请求。
func StopCore() {
	core.Lock()
	defer core.Unlock()
	core.stop()
}
func (e *engine) stop() {
	if e.cmd != nil {
		_ = e.cmd.Process.Kill()
		<-e.done
		e.cmd = nil
	}
}
func (e *engine) alive() bool {
	if e.cmd == nil {
		return false
	}
	select {
	case <-e.done:
		return false
	default:
		return true
	}
}

// 每一次实际连接都检查解析结果，避免订阅跳转或 DNS 重绑定访问本机服务。
func fetchFeed(raw string) (string, error) {
	bad := errors.New("订阅下载失败，请检查公网 HTTPS 地址")
	tr := &http.Transport{DialContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
		host, port, err := net.SplitHostPort(addr)
		if err != nil {
			return nil, bad
		}
		ips, err := net.DefaultResolver.LookupIPAddr(ctx, host)
		if err != nil {
			return nil, bad
		}
		for _, a := range ips {
			ip := a.IP
			if ip.IsGlobalUnicast() && !ip.IsPrivate() && !ip.IsLoopback() && !ip.IsLinkLocalUnicast() {
				return (&net.Dialer{}).DialContext(ctx, network, net.JoinHostPort(ip.String(), port))
			}
		}
		return nil, bad
	}}
	defer tr.CloseIdleConnections()
	client := http.Client{Transport: tr, Timeout: 18 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return bad }}
	req, err := http.NewRequest("GET", raw, nil)
	if err != nil || req.URL.Scheme != "https" || req.URL.User != nil {
		return "", bad
	}
	req.Header.Set("User-Agent", "clash.meta")
	res, err := client.Do(req)
	if err != nil {
		return "", bad
	}
	defer res.Body.Close()
	data, err := io.ReadAll(io.LimitReader(res.Body, 4<<20+1))
	if err != nil || res.StatusCode != 200 || len(data) > 4<<20 {
		return "", bad
	}
	return string(data), nil
}

type nodeMap = map[string]any

func makeConfig(s *feedState) ([]byte, int, error) {
	var feed struct {
		Proxies []nodeMap `yaml:"proxies"`
	}
	if yaml.Unmarshal([]byte(s.YAML), &feed) != nil || len(feed.Proxies) > 500 {
		return nil, 0, errors.New("需要 Clash YAML，最多 500 个节点")
	}
	if s.Ports == nil {
		s.Ports = map[string]int{}
	}
	if s.Password == "" {
		var key [24]byte
		if _, err := rand.Read(key[:]); err != nil {
			return nil, 0, err
		}
		s.Password = hex.EncodeToString(key[:])
	}
	active := map[string]string{}
	proxies := []nodeMap{}
	// 不允许订阅指定 DIRECT、代理链或本地证书路径。内部名称与订阅名称隔离。
	for _, p := range feed.Proxies {
		switch p["type"] {
		case "http", "socks5", "ss", "ssr", "vmess", "vless", "trojan", "hysteria2", "tuic", "anytls", "snell":
		default:
			continue
		}
		name, _ := p["name"].(string)
		if strings.TrimSpace(name) == "" || len(name) > 100 || active[name] != "" {
			return nil, 0, errors.New("节点名为空、重复或过长")
		}
		for _, key := range []string{"dialer-proxy", "interface-name", "routing-mark", "certificate", "private-key", "ca", "ca-str", "ip-version"} {
			delete(p, key)
		}
		if s.Ports[name] == 0 {
			if len(s.Ports) >= 2000 {
				return nil, 0, errors.New("历史端口已满")
			}
			s.Ports[name] = 31000 + len(s.Ports)
		}
		target := fmt.Sprintf("exit-%d", s.Ports[name])
		p["name"] = target
		active[name] = target
		proxies = append(proxies, p)
	}
	if len(active) == 0 && (feed.Proxies == nil || len(s.Ports) == 0) {
		return nil, 0, errors.New("未找到支持的 proxies 节点")
	}
	listeners := []nodeMap{}
	for name, port := range s.Ports {
		// 消失的节点保留原端口并显式拒绝，不让账号悄悄切换到同端口的新节点。
		target := active[name]
		if target == "" {
			target = "REJECT"
		}
		listeners = append(listeners, nodeMap{"type": "http", "name": fmt.Sprintf("in-%d", port), "listen": "127.0.0.1", "port": port, "proxy": target})
	}
	b, err := json.Marshal(nodeMap{"mode": "rule", "log-level": "silent", "authentication": []string{"desktop:" + s.Password}, "listeners": listeners, "proxies": proxies, "rules": []string{"MATCH,REJECT"}})
	return b, len(active), err
}

func (e *engine) apply(s feedState, svc service.AdminService) error {
	cfg, n, err := makeConfig(&s)
	if err != nil {
		return err
	}
	if n == 0 && len(s.Ports) == 0 {
		return errors.New("请输入订阅")
	}
	bin := os.Getenv("MIHOMO_BIN")
	if err = os.WriteFile("core.next", cfg, 0600); err != nil {
		return err
	}
	run := func(args ...string) *exec.Cmd {
		cmd := exec.Command(bin, args...)
		cmd.Env = []string{"HOME=" + os.Getenv("DATA_DIR"), "PATH=/usr/bin:/bin"}
		return cmd
	}
	dir := os.Getenv("DATA_DIR")
	if run("-t", "-d", dir, "-f", dir+"/core.next").Run() != nil {
		return errors.New("Mihomo 配置校验失败")
	}
	data, err := json.Marshal(s)
	if err != nil {
		return err
	}
	if err = os.WriteFile("subscription.tmp", data, 0600); err != nil {
		return err
	}
	if err = os.Rename("subscription.tmp", "subscription.json"); err != nil {
		return err
	}
	service.DesktopCoreBlocked.Store(true)
	e.stop()
	e.feedState = s
	// 端口预检避免把其它进程的监听误认为是当前订阅的代理。
	for _, port := range s.Ports {
		ln, err := net.Listen("tcp", fmt.Sprintf("127.0.0.1:%d", port))
		if err != nil {
			return fmt.Errorf("本机端口 %d 已被占用，已阻断托管线路", port)
		}
		ln.Close()
	}
	cmd := run("-d", dir, "-f", dir+"/core.next")
	if err = cmd.Start(); err != nil {
		return errors.New("无法启动内核")
	}
	done := make(chan struct{})
	e.cmd = cmd
	e.done = done
	go func() { cmd.Wait(); service.DesktopCoreBlocked.Store(true); close(done) }()
	// 仅在所有端口由本次内核成功提供服务后才写入账号可选代理。
	deadline := time.Now().Add(5 * time.Second)
	for _, port := range s.Ports {
		for {
			conn, err := net.DialTimeout("tcp", fmt.Sprintf("127.0.0.1:%d", port), 150*time.Millisecond)
			if err == nil {
				conn.Close()
				break
			}
			if !e.alive() || time.Now().After(deadline) {
				e.stop()
				return errors.New("内核未就绪，请检查端口或节点配置")
			}
			time.Sleep(60 * time.Millisecond)
		}
	}
	service.DesktopCoreBlocked.Store(false)
	if !e.alive() {
		service.DesktopCoreBlocked.Store(true)
		return errors.New("内核启动失败")
	}
	all, err := svc.GetAllProxies(context.Background())
	if err != nil {
		return errors.New("读取代理失败")
	}
	existing := map[int]bool{}
	for _, p := range all {
		if p.Username == "desktop" && p.Password == s.Password {
			existing[p.Port] = true
		}
	}
	for name, port := range s.Ports {
		if existing[port] {
			continue
		}
		_, err = svc.CreateProxy(context.Background(), &service.CreateProxyInput{Name: "M · " + name, Protocol: "http", Host: "127.0.0.1", Port: port, Username: "desktop", Password: s.Password, FallbackMode: "none"})
		if err != nil {
			return errors.New("代理入库失败，请检查端口冲突")
		}
	}
	e.status = fmt.Sprintf("%d 个可用配置 · %d 个已移除并阻断", n, len(s.Ports)-n)
	return nil
}

func (h *ProxyHandler) syncFeed(raw, content string, refresh bool) {
	s := core.feedState
	s.Ports = map[string]int{}
	for k, v := range core.Ports {
		s.Ports[k] = v
	}
	if !refresh {
		s.URL = raw
		s.YAML = content
	}
	if s.URL != "" {
		data, err := fetchFeed(s.URL)
		if err != nil {
			core.status = err.Error()
			return
		}
		s.YAML = data
	}
	if strings.TrimSpace(s.YAML) == "" {
		core.status = "订阅为空"
		return
	}
	s.Updated = time.Now()
	if err := core.apply(s, h.adminService); err != nil {
		core.status = err.Error()
	}
}

func (h *ProxyHandler) RegisterCore(group *gin.RouterGroup) {
	if os.Getenv("MIHOMO_BIN") == "" {
		return
	}
	service.DesktopCoreBlocked.Store(true)
	core.status = "尚未导入订阅"
	if data, err := os.ReadFile("subscription.json"); err == nil {
		var s feedState
		if json.Unmarshal(data, &s) == nil {
			if err := core.apply(s, h.adminService); err != nil {
				core.status = err.Error()
			}
		}
	}
	go func() {
		for range time.Tick(time.Minute) {
			core.Lock()
			if core.URL != "" && time.Since(core.Updated) >= 6*time.Hour {
				h.syncFeed("", "", true)
			}
			core.Unlock()
		}
	}()
	handler := func(c *gin.Context) {
		core.Lock()
		defer core.Unlock()
		if c.Request.Method == "POST" {
			var input struct{ URL, YAML, Action string }
			c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 5<<20)
			if c.ShouldBindJSON(&input) != nil {
				response.BadRequest(c, "输入无效")
				return
			}
			h.syncFeed(strings.TrimSpace(input.URL), input.YAML, input.Action == "refresh")
		}
		response.Success(c, gin.H{"running": core.alive(), "status": core.status, "auto": core.URL != "", "updated": core.Updated})
	}
	group.GET("/mihomo", handler)
	group.POST("/mihomo", handler)
}
