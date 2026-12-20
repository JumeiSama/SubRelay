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
type subscription struct {
	ID              int
	Name, URL, YAML string
	Updated         time.Time
	Count           int
	// 每次从 YAML 重建展示列表，避免把上游凭据或过期的选择状态返回给界面。
	nodes []string
}
type feedState struct {
	Feeds []subscription
	Next  int
	// 旧版本为所有节点分配端口。首次升级仅保留数据库仍有引用的出口。
	Manual  bool
	disable map[string]bool
	// 旧版单订阅字段仅用于首次迁移。

	URL      string
	YAML     string
	Ports    map[string]int
	Password string
	Updated  time.Time
}
type engine struct {
	sync.Mutex
	feedState
	cmd      *exec.Cmd
	done     chan struct{}
	status   string
	failures map[int]string
	retry    map[int]time.Time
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
	// 旧订阅使用 ID 0，保留原始节点键、端口及数据库中的代理 ID。
	if s.YAML != "" {
		s.Feeds = []subscription{{Name: "原有订阅", URL: s.URL, YAML: s.YAML, Updated: s.Updated}}
		s.URL = ""
		s.YAML = ""
		s.Updated = time.Time{}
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
	seen := map[string]bool{}
	active := map[string]string{}
	proxies := []nodeMap{}
	// 不允许订阅指定 DIRECT、代理链或本地证书路径。内部名称与订阅名称隔离。
	for i := range s.Feeds {
		f := &s.Feeds[i]
		var feed struct {
			Proxies []nodeMap `yaml:"proxies"`
		}
		if yaml.Unmarshal([]byte(f.YAML), &feed) != nil || feed.Proxies == nil || len(feed.Proxies) > 500 {
			return nil, 0, fmt.Errorf("%s 需要 Clash YAML，每个订阅最多 500 个节点", f.Name)
		}
		f.Count = 0
		f.nodes = nil
		for _, p := range feed.Proxies {
			switch p["type"] {
			case "http", "socks5", "ss", "ssr", "vmess", "vless", "trojan", "hysteria2", "tuic", "anytls", "snell":
			default:
				continue
			}
			name, _ := p["name"].(string)
			if strings.TrimSpace(name) == "" || len(name) > 100 || strings.ContainsRune(name, 0) {
				return nil, 0, errors.New("节点名为空、重复或过长")
			}
			key := f.key(name)
			if seen[key] {
				return nil, 0, fmt.Errorf("%s 存在重复节点名", f.Name)
			}
			seen[key] = true
			f.nodes = append(f.nodes, name)
			f.Count++
			// 端口表同时记录用户选择。导入、更新和重启都不会隐式开启新节点。
			name = key
			if s.Ports[name] == 0 {
				continue
			}
			for _, key := range []string{"dialer-proxy", "interface-name", "routing-mark", "certificate", "private-key", "ca", "ca-str", "ip-version"} {
				delete(p, key)
			}
			target := fmt.Sprintf("exit-%d", s.Ports[name])
			p["name"] = target
			active[name] = target
			proxies = append(proxies, p)
		}
		if f.Count == 0 {
			return nil, 0, fmt.Errorf("%s 没有支持的节点", f.Name)
		}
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

type portReclaimer interface {
	ReclaimDesktopPorts(context.Context, []int, string) (map[int]bool, error)
}

// 保留旧单订阅键。其他来源用不可复用的 ID 隔离同名节点。
func (f subscription) key(name string) string {
	if f.ID == 0 {
		return name
	}
	return fmt.Sprintf("\x00%d\x00%s", f.ID, name)
}

// 消失的节点只有在解绑后才能回收，否则旧账号可能误用复用此端口的新出口。
func (s *feedState) reclaim(svc service.AdminService) (bool, error) {
	live := map[string]bool{}
	for _, f := range s.Feeds {
		for _, name := range f.nodes {
			live[f.key(name)] = true
		}
	}
	candidates := []int{}
	for key, port := range s.Ports {
		if (len(s.disable) == 0 && (!s.Manual || !live[key])) || s.disable[key] {
			candidates = append(candidates, port)
		}
	}
	if len(candidates) == 0 {
		return false, nil
	}
	repo, ok := svc.(portReclaimer)
	if !ok {
		return false, errors.New("无法检查代理引用")
	}
	free, err := repo.ReclaimDesktopPorts(context.Background(), candidates, s.Password)
	if err != nil {
		return false, errors.New("无法检查代理引用")
	}
	if len(s.disable) > 0 && len(free) == 0 {
		return false, errors.New("所选节点仍被账号或备用代理引用，请先解除绑定再停用")
	}
	if len(free) == 0 {
		return false, nil
	}
	keep := map[string]int{}
	for k, v := range s.Ports {
		if !free[v] {
			keep[k] = v
		}
	}
	s.Ports = keep
	return true, nil
}

func (e *engine) apply(s feedState, svc service.AdminService) error {
	s.Feeds = append([]subscription(nil), s.Feeds...)
	cfg, n, err := makeConfig(&s)
	if err != nil {
		return err
	}

	// 先解析所有来源，再按数据库引用回收。解析失败时不删除仍在使用的记录。
	changed, err := s.reclaim(svc)
	if err != nil {
		return err
	}
	s.Manual = true
	s.disable = nil
	if changed {
		cfg, n, err = makeConfig(&s)
		if err != nil {
			return err
		}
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
	if len(s.Ports) == 0 {
		e.status = "尚未导入订阅"
		if len(s.Feeds) > 0 {
			e.status = "尚未启用节点，不占用代理端口"
		}
		return nil
	}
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
		label := name
		if parts := strings.Split(name, "\x00"); len(parts) == 3 {
			label = "已移除 #" + parts[1] + " · " + parts[2]
			for _, f := range s.Feeds {
				if fmt.Sprint(f.ID) == parts[1] {
					label = fmt.Sprintf("%s #%d · %s", f.Name, f.ID, parts[2])
					break
				}
			}
		}
		_, err = svc.CreateProxy(context.Background(), &service.CreateProxyInput{Name: fmt.Sprintf("M · %.94s", label), Protocol: "http", Host: "127.0.0.1", Port: port, Username: "desktop", Password: s.Password, FallbackMode: "none"})
		if err != nil {
			return errors.New("代理入库失败，请检查端口冲突")
		}
	}
	e.status = fmt.Sprintf("已启用 %d 个节点", n)
	if blocked := len(s.Ports) - n; blocked > 0 {
		e.status += fmt.Sprintf(" · 已阻断 %d 个失效节点", blocked)
	}
	return nil
}

type feedRequest struct {
	Action, URL, YAML, Name, Node string
	ID                            *int
	Nodes                         []string
}

// 修改副本后再生成完整配置。某个订阅下载或解析失败时，其余订阅与上次成功配置不变。
func (s feedState) change(req feedRequest) (feedState, error) {
	s.Feeds = append([]subscription(nil), s.Feeds...)
	ports := map[string]int{}
	for k, v := range s.Ports {
		ports[k] = v
	}
	s.Ports = ports
	idx := -1
	for i, f := range s.Feeds {
		if req.ID != nil && *req.ID == f.ID {
			idx = i
		}
	}
	if req.Action == "add" {
		name := strings.TrimSpace(req.Name)
		if name == "" || len([]rune(name)) > 24 || strings.ContainsAny(name, "\x00\r\n") {
			return s, errors.New("请输入 1–24 字的订阅名")
		}
		for _, f := range s.Feeds {
			if strings.EqualFold(f.Name, name) {
				return s, errors.New("订阅名已存在")
			}
		}
		s.Next++
		idx = len(s.Feeds)
		s.Feeds = append(s.Feeds, subscription{ID: s.Next, Name: name})
	}
	if idx < 0 {
		return s, errors.New("未找到指定订阅，请刷新页面")
	}
	f := &s.Feeds[idx]
	switch req.Action {
	case "enable", "disable":
		// 兼容旧客户端的单节点请求。整批先校验再分配，订阅在搜索后更新时
		// 不能只应用一部分过期选择，也不能把同名节点误选到其他来源。
		names := req.Nodes
		if names == nil && req.Node != "" {
			names = []string{req.Node}
		}
		if len(names) == 0 || len(names) > 500 || (req.Nodes != nil && req.Node != "") {
			return s, errors.New("请在同一订阅中选择 1–500 个节点")
		}
		available := make(map[string]bool, len(f.nodes))
		for _, name := range f.nodes {
			available[name] = true
		}
		for _, name := range names {
			if !available[name] {
				return s, errors.New("未找到节点，请刷新页面")
			}
		}
		if req.Action == "disable" {
			// 一次 SQL 同时检查所有引用，仍被占用的端口留在结果中供界面提示。
			s.disable = make(map[string]bool)
			for _, name := range names {
				if key := f.key(name); ports[key] != 0 {
					s.disable[key] = true
				}
			}
			return s, nil
		}

		// 整批共享一个递增游标，每个候选端口最多探测一次。失效但仍有
		// 绑定的出口也在 used 中，不能将其端口复用给新节点。
		used := make(map[int]bool, len(ports))
		for _, port := range ports {
			used[port] = true
		}
		next := 31000
		for _, name := range names {
			key := f.key(name)
			if ports[key] != 0 {
				continue
			}
			for next < 33000 {
				port := next
				next++
				if used[port] {
					continue
				}
				ln, err := net.Listen("tcp", fmt.Sprintf("127.0.0.1:%d", port))
				if err == nil {
					ln.Close()
					ports[key] = port
					break
				}
			}
			if ports[key] == 0 {
				return s, errors.New("没有可用的本机代理端口")
			}
		}
		return s, nil
	case "delete":
		s.Feeds = append(s.Feeds[:idx], s.Feeds[idx+1:]...)
		return s, nil
	case "add", "replace":
		f.URL = strings.TrimSpace(req.URL)
		f.YAML = req.YAML
	case "refresh":
	default:
		return s, errors.New("未知操作")
	}
	if f.URL != "" {
		data, err := fetchFeed(f.URL)
		if err != nil {
			return s, err
		}
		f.YAML = data
	}
	if strings.TrimSpace(f.YAML) == "" {
		return s, errors.New("订阅为空")
	}
	f.Updated = time.Now()
	return s, nil
}
func (h *ProxyHandler) syncFeed(req feedRequest) string {
	s, err := core.feedState.change(req)
	if err == nil {
		// 勾选中可能包含已处于目标状态的节点，重复提交不应打断现有连接。
		if (req.Action == "enable" || req.Action == "disable") && len(s.disable) == 0 && len(s.Ports) == len(core.Ports) {
			return ""
		}
		err = core.apply(s, h.adminService)
	}
	if req.ID != nil && req.Action != "enable" && req.Action != "disable" {
		id := *req.ID
		if err == nil {
			delete(core.failures, id)
			delete(core.retry, id)
		} else if req.Action == "refresh" {
			core.failures[id] = err.Error()
			core.retry[id] = time.Now().Add(15 * time.Minute)
		}
	}
	if err != nil {
		return err.Error()
	}
	return ""
}

func (h *ProxyHandler) RegisterCore(group *gin.RouterGroup) {
	if os.Getenv("MIHOMO_BIN") == "" {
		return
	}
	service.DesktopCoreBlocked.Store(true)
	core.status = "尚未导入订阅"
	core.failures = map[int]string{}
	core.retry = map[int]time.Time{}
	if data, err := os.ReadFile("subscription.json"); err == nil {
		var s feedState
		if json.Unmarshal(data, &s) == nil {
			core.feedState = s
			if err := core.apply(s, h.adminService); err != nil {
				core.status = err.Error()
			}
		}
	}
	go func() {
		for range time.Tick(time.Minute) {
			core.Lock()
			// 账号稍后解绑时也要自动回收。无变更时不重启内核。
			candidate := core.feedState
			if changed, err := candidate.reclaim(h.adminService); err == nil && changed {
				if err := core.apply(candidate, h.adminService); err != nil {
					core.status = err.Error()
				}
			}
			// 每次只处理一个到期来源，避免一个慢订阅拖住所有其他更新。
			for _, f := range core.Feeds {
				if f.URL != "" && time.Since(f.Updated) >= 6*time.Hour && time.Now().After(core.retry[f.ID]) {
					h.syncFeed(feedRequest{Action: "refresh", ID: &f.ID})
					break
				}
			}
			core.Unlock()
		}
	}()
	handler := func(c *gin.Context) {
		core.Lock()
		defer core.Unlock()
		msg := ""
		if c.Request.Method == "POST" {
			var input feedRequest
			c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 5<<20)
			if c.ShouldBindJSON(&input) != nil {
				response.BadRequest(c, "输入无效")
				return
			}
			msg = h.syncFeed(input)
		}
		feeds := []gin.H{}
		for _, f := range core.Feeds {
			nodes := []gin.H{}
			for _, name := range f.nodes {
				nodes = append(nodes, gin.H{"name": name, "port": core.Ports[f.key(name)]})
			}
			feeds = append(feeds, gin.H{"nodes": nodes, "id": f.ID, "name": f.Name, "auto": f.URL != "", "updated": f.Updated, "count": f.Count, "error": core.failures[f.ID]})
		}
		response.Success(c, gin.H{"running": core.alive(), "status": core.status, "feeds": feeds, "error": msg})
	}
	group.GET("/mihomo", handler)
	group.POST("/mihomo", handler)
}
