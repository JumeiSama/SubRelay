package admin

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/desktopprofile"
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
	// 只记录上次来源更新的差异，重启和手动启停不覆盖这份摘要。
	Added, Removed int
	// 每次从 YAML 重建展示列表，避免把上游凭据或过期的选择状态返回给界面。
	nodes []string
	// 仅在内存中计算启用节点共用的上游主机数量，不返回主机名和端口。
	hosts map[string]int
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
	// 监控状态仅供本次运行使用，不写进含订阅的持久配置。
	// 只记录成功启动的配置摘要。待校验文件可能已被覆盖，不能代表运行中的进程。
	activeConfig [sha256.Size]byte
	monitor      coreMonitor
	warnings     *coreWarnings
	closed       chan struct{}
}

var core engine

// 退出时等待子进程释放监听端口，防止重启后旧节点继续处理请求。
func StopCore() {
	core.Lock()
	defer core.Unlock()
	if core.closed != nil {
		close(core.closed)
		core.closed = nil
	}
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
		// DNS 可能同时返回不可达的 IPv6 和可用的 IPv4。逐个校验并拨号，
		// 限制单地址等待，同时由外层客户端限制整次下载的时间。
		for _, a := range ips {
			ip := a.IP
			if ip.IsGlobalUnicast() && !ip.IsPrivate() && !ip.IsLoopback() && !ip.IsLinkLocalUnicast() {
				conn, dialErr := (&net.Dialer{Timeout: 4 * time.Second}).DialContext(ctx, network, net.JoinHostPort(ip.String(), port))
				if dialErr == nil {
					return conn, nil
				}
				if ctx.Err() != nil {
					break
				}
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
	defer func() { _ = res.Body.Close() }()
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
		f.hosts = make(map[string]int)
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
			if host, ok := p["server"].(string); ok && host != "" {
				f.hosts[strings.ToLower(strings.TrimSuffix(host, "."))]++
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
	// 监听器来自无序的 map，上游也可能仅调整节点排列。按内部唯一名称规范化后，
	// 只要实际端口、凭据和出站内容相同，就不会因为顺序变化中断进行中的流。
	for _, entries := range [][]nodeMap{listeners, proxies} {
		sort.Slice(entries, func(i, j int) bool {
			a, _ := entries[i]["name"].(string)
			b, _ := entries[j]["name"].(string)
			return a < b
		})
	}
	b, err := json.Marshal(nodeMap{"mode": "rule", "log-level": "warning", "tcp-concurrent": true, "authentication": []string{"desktop:" + s.Password}, "listeners": listeners, "proxies": proxies, "rules": []string{"MATCH,REJECT"}})
	return b, len(active), err
}

type portReclaimer interface {
	ReclaimDesktopPorts(context.Context, []int, string) (map[int]bool, error)
}

var errDesktopNodesInUse = errors.New("所选节点仍被账号、备用代理或回退记录引用，请先解除绑定再停用")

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
		return false, errDesktopNodesInUse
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
	previousPorts := s.Ports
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
	// 配置校验不覆盖运行文件，事务失败后重启仍可使用原始配置。
	defer func() { _ = os.Remove(pendingCorePath()) }()
	if err = validateCore(cfg); err != nil {
		return err
	}
	// 从已经解析好的节点表计算增减。仅比较同一来源，避免不同订阅的同名节点相互抵消。
	for i := range s.Feeds {
		next := &s.Feeds[i]
		for _, prev := range e.Feeds {
			if prev.ID != next.ID || prev.Updated.Equal(next.Updated) {
				continue
			}
			old := make(map[string]bool, len(prev.nodes))
			for _, name := range prev.nodes {
				old[name] = true
			}
			next.Added = 0
			for _, name := range next.nodes {
				if !old[name] {
					next.Added++
				}
				delete(old, name)
			}
			next.Removed = len(old)
		}
	}
	var removed []int
	for key, port := range previousPorts {
		if s.Ports[key] == 0 {
			removed = append(removed, port)
		}
	}
	labels := make(map[int]string, len(s.Ports))
	for name, port := range s.Ports {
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
		labels[port] = fmt.Sprintf("M · %.94s", label)
	}
	committer, ok := svc.(service.DesktopPortCommitter)
	if !ok {
		return errors.New("无法同步托管代理")
	}
	created, err := saveDesktopState(s, committer, removed, labels)
	if err != nil {
		return err
	}
	// 无有效变更时照常持久化订阅并核对数据库，只省去进程切换。若内核退出、
	// 入口复检中或仍处于阻断状态，走原有启动流程，不能靠相同的配置解除阻断。
	var launchErr error
	digest := sha256.Sum256(cfg)
	if e.alive() && e.monitor.failures == 0 && !service.DesktopCoreBlocked.Load() && e.activeConfig == digest {
		e.feedState = s
	} else {
		launchErr = e.launch(s, n, digest)
		if launchErr != nil {
			e.status = launchErr.Error()
		}
	}
	if prober, ok := svc.(interface{ ProbeDesktopPorts([]service.Proxy) }); ok && launchErr == nil {
		prober.ProbeDesktopPorts(created)
	}
	return launchErr
}

// 先准备同目录临时文件，复核数据库引用后才替换订阅。若替换完成但事务提交失败，
// 用原始字节补偿，保留原进程、选择和代理 ID。不能把错误配置带到下一次启动。
func saveDesktopState(s feedState, db service.DesktopPortCommitter, removed []int, labels map[int]string) ([]service.Proxy, error) {
	file := desktopprofile.SubscriptionPath()
	temp := strings.TrimSuffix(file, ".json") + ".tmp"
	data, err := json.Marshal(s)
	if err != nil {
		return nil, err
	}
	old, err := os.ReadFile(file)
	absent := errors.Is(err, os.ErrNotExist)
	if err != nil && !absent {
		return nil, errors.New("无法读取原订阅文件")
	}
	defer func() { _ = os.Remove(temp) }()
	if err = os.WriteFile(temp, data, 0600); err != nil { //nolint:gosec // G703: 位置由当前数据库的严格名称白名单与固定文件名决定，订阅内容不能提供路径。
		return nil, errors.New("无法写入订阅临时文件")
	}
	installed := false
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	created, err := db.CommitDesktopPorts(ctx, s.Password, removed, labels, func() error {
		if err := os.Rename(temp, file); err != nil {
			return err
		}
		installed = true
		return nil
	})
	if err == nil {
		return created, nil
	}
	if installed {
		var rollback error
		if absent {
			rollback = os.Remove(file)
		} else if rollback = os.WriteFile(temp, old, 0600); rollback == nil { //nolint:gosec // G703: 还原到同一白名单目录下的固定临时文件。
			rollback = os.Rename(temp, file)
		}
		if rollback != nil {
			return nil, errors.New("数据库提交失败且订阅文件无法恢复，请检查磁盘和权限")
		}
	}
	if errors.Is(err, service.ErrProxyInUse) {
		return nil, errors.New("保存时代理绑定已变化，请刷新后重试")
	}
	return nil, errors.New("托管代理同步失败，请检查数据库和文件权限")
}

type feedRequest struct {
	Action, URL, YAML, Name, Node string
	ID                            *int
	Nodes                         []string
	ProxyIDs                      []int64 `json:"proxyIds"`
	// 只允许服务内部填充。避免客户端以自报的下载结果跳过来源检查。
	downloaded *string
}

type disableResult struct {
	DisabledIDs []int64 `json:"disabledIds"`
	StaleIDs    []int64 `json:"staleIds"`
}

// 调用方持有内核锁。订阅可能同名，展示名称还可能被截断，旧端口也会被重新分配。
// 只用本次提交的数据库 ID 查找当前有效记录，再核对本实例的凭据和端口表。
// 已解绑且被回收的旧 ID 不会命中新占用同一端口的节点。
func (e *engine) disableProxies(ctx context.Context, svc service.AdminService, ids []int64) (disableResult, error) {
	result := disableResult{DisabledIDs: []int64{}, StaleIDs: []int64{}}
	if len(ids) == 0 || len(ids) > 2000 {
		return result, errors.New("请选择 1–2000 个托管节点")
	}
	selected := make(map[int64]string, len(ids))
	for _, id := range ids {
		if _, duplicate := selected[id]; id <= 0 || duplicate {
			return result, errors.New("代理选择无效，请刷新后重试")
		}
		selected[id] = ""
	}
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	proxies, err := svc.GetProxiesByIDs(ctx, ids)
	if err != nil {
		return result, errors.New("无法核对所选代理，请刷新后重试")
	}
	byPort := make(map[int]string, len(e.Ports))
	for key, port := range e.Ports {
		if _, duplicate := byPort[port]; duplicate {
			return result, errors.New("托管端口重复，请检查订阅配置")
		}
		byPort[port] = key
	}
	next := e.feedState
	next.disable = make(map[string]bool, len(ids))
	for _, p := range proxies {
		if _, ok := selected[p.ID]; !ok || !p.IsDesktopRoute() || p.Protocol != "http" || e.Password == "" || p.Password != e.Password {
			continue
		}
		if key := byPort[p.Port]; key != "" {
			selected[p.ID] = key
			next.disable[key] = true
		}
	}
	// 空选择不能触发常规回收。跨订阅只应用一次，复用账号、备用和回退引用的
	// 批量预检与提交前复查。全部受保护属于正常跳过，无需重启内核。
	if len(next.disable) > 0 {
		err = e.apply(next, svc)
		if errors.Is(err, errDesktopNodesInUse) {
			err = nil
		}
	}
	// 配置提交后，剩余端口仍可能因冲突而启动失败。按已提交状态反馈，
	// 保留具体错误，避免客户端继续勾选已经成功停用的旧 ID。
	for _, id := range ids {
		if key := selected[id]; key == "" {
			result.StaleIDs = append(result.StaleIDs, id)
		} else if e.Ports[key] == 0 {
			result.DisabledIDs = append(result.DisabledIDs, id)
		}
	}
	return result, err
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
				if err == nil && ln.Close() == nil {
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
	if req.downloaded != nil {
		f.YAML = *req.downloaded
	} else if f.URL != "" {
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
	if req.Action == "restart" {
		// 重启不得触发刷新、回收、创建代理或写入账号绑定。
		if err := core.restart("手动重启"); err != nil {
			return err.Error()
		}
		return ""
	}
	// 调用者持有生命周期锁。网络等待时释放它，让退出、健康检查及其他来源仍能工作。
	// 下载结束重新读取最新端口表并校验原订阅版本，避免旧请求覆盖新来源或用户勾选。
	var err error
	raw := strings.TrimSpace(req.URL)
	var before subscription
	if req.Action == "refresh" || req.Action == "replace" {
		for _, f := range core.Feeds {
			if req.ID != nil && f.ID == *req.ID {
				before = f
				break
			}
		}
		if before.Name == "" {
			return "未找到指定订阅，请刷新页面"
		}
		if req.Action == "refresh" {
			raw = before.URL
		}
	}
	if raw != "" && (req.Action == "add" || req.Action == "replace" || req.Action == "refresh") {
		closed := core.closed
		core.Unlock()
		data, downloadErr := fetchFeed(raw)
		core.Lock()
		if closed != core.closed {
			return "服务正在退出"
		}
		if before.Name != "" {
			valid := false
			for _, f := range core.Feeds {
				if f.ID == before.ID && f.Updated.Equal(before.Updated) && f.URL == before.URL {
					valid = true
					break
				}
			}
			if !valid {
				return "订阅已变更，请刷新后重试"
			}
		}
		req.downloaded = &data
		err = downloadErr
	}
	var s feedState
	if err == nil {
		s, err = core.change(req)
	}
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
	if data, err := os.ReadFile(desktopprofile.SubscriptionPath()); err == nil {
		var s feedState
		if json.Unmarshal(data, &s) == nil {
			core.feedState = s
			if err := core.apply(s, h.adminService); err != nil {
				core.status = err.Error()
			}
		}
	}
	core.closed = make(chan struct{})
	go core.watch(core.closed)
	go func(closed <-chan struct{}) {
		task := time.NewTicker(time.Minute)
		defer task.Stop()
		for {
			select {
			case <-closed:
				return
			case <-task.C:
			}
			core.Lock()
			if core.closed != closed {
				core.Unlock()
				return
			}
			// 账号稍后解绑时也要自动回收。无变更时不重启内核。
			candidate := core.feedState
			if changed, err := candidate.reclaim(h.adminService); err == nil && changed {
				if err := core.apply(core.feedState, h.adminService); err != nil {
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
	}(core.closed)
	handler := func(c *gin.Context) {
		// 先收完请求体再加锁，慢客户端不能阻塞内核监控。
		var input feedRequest
		if c.Request.Method == "POST" {
			c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 5<<20)
			if c.ShouldBindJSON(&input) != nil {
				response.BadRequest(c, "输入无效")
				return
			}
		}
		core.Lock()
		if core.closed == nil {
			core.Unlock()
			response.BadRequest(c, "服务正在退出")
			return
		}
		msg := ""
		var disabled *disableResult
		if c.Request.Method == "POST" {
			if input.Action == "disable-proxies" {
				result, err := core.disableProxies(c.Request.Context(), h.adminService, input.ProxyIDs)
				disabled = &result
				if err != nil {
					msg = err.Error()
				}
			} else {
				msg = h.syncFeed(input)
			}
		}
		summary := c.Query("summary") == "1"
		// 数据库慢查询及客户端接收数据期间不占用内核锁。摘要模式仅供菜单栏使用。
		snapshot := core.healthSnapshot(msg, summary)
		if disabled != nil && !summary {
			snapshot["disableResult"] = disabled
		}
		password := core.Password
		core.Unlock()
		if reader, ok := h.adminService.(service.DesktopBindingReader); ok && !summary {
			ctx, cancel := context.WithTimeout(c.Request.Context(), 2*time.Second)
			defer cancel()
			counts, broken, err := reader.DesktopBindings(ctx, password)
			if err != nil {
				snapshot["bindingsUnknown"] = true
			} else {
				snapshot["bindings"] = counts
				snapshot["brokenBackups"] = broken
			}
		}
		response.Success(c, snapshot)
	}
	group.GET("/mihomo", handler)
	group.POST("/mihomo", handler)
}

// 构造独立快照，区分「进程存活」「入口应答」「上游连接」。失效节点已从
// 来源列表消失，仍需单独列出绑定端口，方便用户定位可能受影响的账号。
func (e *engine) healthSnapshot(msg string, summary bool) gin.H {
	running := e.alive()
	feeds := []gin.H{}
	hosts := make(map[string]int)
	shared, abnormal := 0, 0
	missing := make(map[int]bool, len(e.Ports))
	for _, port := range e.Ports {
		missing[port] = true
	}
	conflicts := map[int]bool{}
	for _, p := range e.monitor.conflicts {
		conflicts[p] = true
	}
	for _, f := range e.Feeds {
		for host, count := range f.hosts {
			hosts[host] += count
			shared = max(shared, hosts[host])
		}
		nodes := []gin.H{}
		for _, name := range f.nodes {
			port := e.Ports[f.key(name)]
			if port == 0 {
				if !summary {
					nodes = append(nodes, gin.H{"name": name, "port": 0})
				}
				continue
			}
			delete(missing, port)
			entry := "正常"
			switch {
			case conflicts[port]:
				entry = "端口冲突"
			case !running || service.DesktopCoreBlocked.Load():
				entry = "已阻断"
			case e.monitor.unresponsive[port] > 0:
				entry = "入口复检中"
			}
			health := e.portHealth(port)
			if entry != "正常" || health.Failures > 0 {
				abnormal++
			}
			if !summary {
				nodes = append(nodes, gin.H{"name": name, "port": port, "entry": entry, "checked": e.monitor.checked[port], "health": health})
			}
		}
		if !summary {
			next := f.Updated.Add(6 * time.Hour)
			if retry := e.retry[f.ID]; retry.After(next) {
				next = retry
			}
			feeds = append(feeds, gin.H{"nodes": nodes, "id": f.ID, "name": f.Name, "auto": f.URL != "", "updated": f.Updated, "count": f.Count, "error": e.failures[f.ID], "next": next, "added": f.Added, "removed": f.Removed})
		}
	}
	result := gin.H{"running": running, "ports": len(e.Ports), "abnormal": abnormal + len(missing)}
	if summary {
		return result
	}
	var lost []int
	for p := range missing {
		lost = append(lost, p)
	}
	sort.Ints(lost)
	result["missing"] = lost
	result["status"] = e.status
	result["feeds"] = feeds
	result["error"] = msg
	result["sharedHostMax"] = shared
	result["lastRestart"] = e.monitor.lastRestart
	result["history"] = append([]string{}, e.monitor.history...)
	result["warning"] = e.notice()
	return result
}
