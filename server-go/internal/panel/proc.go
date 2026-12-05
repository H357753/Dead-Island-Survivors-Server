// 本文件只管服务端进程：探测监听、启停、健康检查。
// 面板不重启自己，也不托管引擎的生命周期——面板退出后引擎继续跑，
// 这样“用 bat 常驻的服务端”和“面板拉起的服务端”表现一致。
package panel

import (
	"context"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Proc 控制 dead-island-server.exe。
type Proc struct {
	Root string
	Exe  string
	Addr string // 传给 -addr，形如 ":8080"
	Base string // 传给 -base，也是健康检查的基址

	mu      sync.Mutex
	cmd     *exec.Cmd
	startAt time.Time
	lastErr string
	// stopping 标记“这次退出是面板主动停的”，用来把 exit status 1
	// 和真正的崩溃区分开，否则概览页会一直挂一条假的失败原因。
	stopping bool

	// 健康检查结果缓存：每次探测都会在服务端日志里留下 REQ/RES，
	// 面板开着的时候不该把用户的日志刷满，所以 15 秒内复用上一次结果。
	healthMu   sync.Mutex
	healthAt   time.Time
	healthLast []healthItem
}

// dialAddr 把监听地址转成可拨号地址：":8080" 不能直接用于 net.Dial。
func (p *Proc) dialAddr() string {
	if strings.HasPrefix(p.Addr, ":") {
		return "127.0.0.1" + p.Addr
	}
	return p.Addr
}

func (p *Proc) port() string {
	_, port, err := net.SplitHostPort(p.dialAddr())
	if err != nil {
		return ""
	}
	return port
}

// Listening 用 TCP 握手判断服务是否就绪。
// 比查进程名可靠：进程活着但尚未开始监听时，面板也应该显示“启动中”。
func (p *Proc) Listening() bool {
	c, err := net.DialTimeout("tcp", p.dialAddr(), 250*time.Millisecond)
	if err != nil {
		return false
	}
	_ = c.Close()
	return true
}

// FindPID 返回监听该端口的进程号与进程名。
// 自己拉起的子进程直接给 PID，省掉一次 netstat + tasklist；
// 外部启动的才按端口反查，只认 LISTENING 且本地地址以 ":<port>" 结尾的行。
func (p *Proc) FindPID() (int, string) {
	p.mu.Lock()
	own := p.cmd
	p.mu.Unlock()
	if own != nil && own.Process != nil {
		return own.Process.Pid, "dead-island-server.exe"
	}

	if runtime.GOOS != "windows" {
		return 0, ""
	}
	port := p.port()
	if port == "" {
		return 0, ""
	}
	out, err := exec.Command("netstat", "-ano", "-p", "TCP").Output()
	if err != nil {
		return 0, ""
	}
	for _, line := range strings.Split(string(out), "\n") {
		f := strings.Fields(line)
		if len(f) < 5 || f[3] != "LISTENING" {
			continue
		}
		if !strings.HasSuffix(f[1], ":"+port) {
			continue
		}
		pid, err := strconv.Atoi(f[4])
		if err != nil || pid <= 0 {
			continue
		}
		return pid, processName(pid)
	}
	return 0, ""
}

// processName 通过 tasklist 取进程名。
// 输出是 GBK 编码，但进程名本身是 ASCII，只取 CSV 的第一个字段即可。
func processName(pid int) string {
	out, err := exec.Command("tasklist", "/FI", "PID eq "+strconv.Itoa(pid), "/FO", "CSV", "/NH").Output()
	if err != nil {
		return ""
	}
	line := strings.TrimSpace(string(out))
	if !strings.HasPrefix(line, `"`) {
		return ""
	}
	rest := line[1:]
	if i := strings.IndexByte(rest, '"'); i >= 0 {
		return rest[:i]
	}
	return ""
}

func isEngineName(name string) bool { return strings.EqualFold(name, "dead-island-server.exe") }

// Start 拉起服务端，并等到端口开始监听才算成功。
// 只看 cmd.Start() 成功没有意义：参数错误、目录不对都会立刻退出。
func (p *Proc) Start() (int, error) {
	if p.Listening() {
		return 0, fmt.Errorf("端口 %s 已在监听，服务端可能已经在运行", p.Addr)
	}
	if _, err := os.Stat(p.Exe); err != nil {
		return 0, fmt.Errorf("找不到 %s，先执行 tools/build_go_engine.ps1", p.Exe)
	}

	// 子进程输出可能很多，用环形缓冲只保留最后 4KB 用于报错。
	w := &ringWriter{max: 4 << 10}
	cmd := exec.Command(p.Exe, "-addr", p.Addr, "-root", p.Root, "-base", p.Base)
	cmd.Dir = p.Root
	cmd.Stdout = w
	cmd.Stderr = w
	// 让服务端脱离面板的进程树：面板被关掉/杀掉/崩溃时，服务端要继续跑。
	// 不做这一步，Windows 会连带终止子进程，"重启面板"就等于踢掉在线玩家，
	// 与本文件开头承诺的"面板退出后引擎继续跑"相反。
	//
	// 若父进程本身不在 Job 对象里，带 BREAKAWAY 的创建会失败（访问被拒）；
	// 那种情况下父子本来也不同生共死，退回普通启动即可。
	detachFromParent(cmd)
	if err := cmd.Start(); err != nil && isBreakawayDenied(err) {
		cmd = exec.Command(p.Exe, "-addr", p.Addr, "-root", p.Root, "-base", p.Base)
		cmd.Dir = p.Root
		cmd.Stdout = w
		cmd.Stderr = w
		if err := cmd.Start(); err != nil {
			return 0, fmt.Errorf("启动失败：%v", err)
		}
	} else if err != nil {
		return 0, fmt.Errorf("启动失败：%v", err)
	}

	exited := make(chan struct{})
	p.mu.Lock()
	p.cmd = cmd
	p.startAt = time.Now()
	p.lastErr = ""
	p.mu.Unlock()
	go func() {
		err := cmd.Wait()
		p.mu.Lock()
		if p.cmd == cmd {
			p.cmd = nil
			if err != nil && !p.stopping {
				p.lastErr = err.Error()
			}
		}
		p.stopping = false
		p.mu.Unlock()
		close(exited)
	}()

	deadline := time.Now().Add(5 * time.Second)
	for {
		select {
		case <-exited:
			return 0, fmt.Errorf("服务端启动后立即退出：%s", strings.TrimSpace(w.String()))
		default:
		}
		if p.Listening() {
			p.adbReverse(false)
			return cmd.Process.Pid, nil
		}
		if time.Now().After(deadline) {
			_ = cmd.Process.Kill()
			return 0, fmt.Errorf("服务端未在 5 秒内监听 %s：%s", p.Addr, strings.TrimSpace(w.String()))
		}
		time.Sleep(100 * time.Millisecond)
	}
}

// Stop 结束服务端。
//
// 优先结束自己拉起的子进程；不是自己拉起的时候才按端口找 PID，
// 并且必须确认进程名，避免误杀恰好占用 8080 的其他程序。
func (p *Proc) Stop() error {
	// 停服后撤掉端口转发：留着会让手机以为服务端还在，实际连接被拒。
	// 失败也照常返回（没配过转发的环境本来就会报错）。
	defer p.adbReverse(true)

	p.mu.Lock()
	cmd := p.cmd
	p.stopping = cmd != nil
	p.mu.Unlock()

	if cmd != nil && cmd.Process != nil {
		_ = cmd.Process.Kill()
		if p.waitFree(5 * time.Second) {
			return nil
		}
	}

	pid, name := p.FindPID()
	if pid == 0 {
		return nil // 本来就没在跑
	}
	if !isEngineName(name) {
		return fmt.Errorf("端口 %s 被 %s (PID %d) 占用，不是本项目的服务端，已拒绝结束", p.Addr, name, pid)
	}
	if err := exec.Command("taskkill", "/PID", strconv.Itoa(pid), "/T", "/F").Run(); err != nil {
		return fmt.Errorf("结束 PID %d 失败：%v", pid, err)
	}
	if !p.waitFree(5 * time.Second) {
		return fmt.Errorf("PID %d 已结束，但端口 %s 仍在监听", pid, p.Addr)
	}
	return nil
}

func (p *Proc) waitFree(d time.Duration) bool {
	deadline := time.Now().Add(d)
	for time.Now().Before(deadline) {
		if !p.Listening() {
			return true
		}
		time.Sleep(100 * time.Millisecond)
	}
	return !p.Listening()
}

// adbReverse 把设备的 127.0.0.1:<port> 转发回宿主机同端口。
//
// 真机靠 adb reverse 访问本机服务端；面板既然要替代启动脚本，就必须补这一步，
// 否则从面板起服后手机连不上（表现为连接被拒，容易被误判成服务端没起来）。
// 找不到 adb 时静默跳过：模拟器或已配好转发的环境不需要它。
// 5 秒超时：adb server 冷启动可能慢，但不能让面板启服卡在这里。
func (p *Proc) adbReverse(remove bool) {
	adb := findADB(p.Root)
	port := p.port()
	if adb == "" || port == "" {
		return
	}
	target := "tcp:" + port
	args := []string{"reverse", target, target}
	if remove {
		args = []string{"reverse", "--remove", target}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_ = exec.CommandContext(ctx, adb, args...).Run()
}

// findADB 按启动脚本同一顺序找 adb：Android SDK → 项目自带 → 旧验证目录 → PATH。
func findADB(root string) string {
	var candidates []string
	if local := os.Getenv("LOCALAPPDATA"); local != "" {
		candidates = append(candidates, filepath.Join(local, "Android", "Sdk", "platform-tools", "adb.exe"))
	}
	candidates = append(candidates,
		filepath.Join(root, "tools", "platform-tools", "adb.exe"),
		filepath.Join(root, ".dsh_verify", "platform-tools", "adb.exe"),
	)
	for _, c := range candidates {
		if st, err := os.Stat(c); err == nil && !st.IsDir() {
			return c
		}
	}
	if path, err := exec.LookPath("adb"); err == nil {
		return path
	}
	return ""
}

// OwnedInfo 返回“是否由本面板拉起”、启动时间、已运行秒数、最近一次退出原因。
func (p *Proc) OwnedInfo() (bool, string, int64, string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.cmd == nil {
		return false, "", 0, p.lastErr
	}
	return true, p.startAt.Format("2006-01-02 15:04:05"), int64(time.Since(p.startAt).Seconds()), p.lastErr
}

// healthItem 是单个接口的自检结果。
type healthItem struct {
	Name   string `json:"name"`
	Path   string `json:"path"`
	OK     bool   `json:"ok"`
	Status int    `json:"status"`
	MS     int64  `json:"ms"`
	Bytes  int64  `json:"bytes"`
	Err    string `json:"err,omitempty"`
}

// Health 打三个客户端启动时必经的接口：任一失败都说明服务端不可用。
func (p *Proc) Health() []healthItem {
	p.healthMu.Lock()
	defer p.healthMu.Unlock()
	if time.Since(p.healthAt) < 15*time.Second && p.healthLast != nil {
		return p.healthLast
	}

	targets := []struct{ name, path string }{
		{"版本", "/version"},
		{"玩家档案", "/api/v1/di7d-revival-v1/playerProfiles/my"},
		{"岛屿状态", "/api/v1/di7d-revival-v1/islands/my"},
	}
	client := &http.Client{Timeout: 3 * time.Second}
	out := make([]healthItem, 0, len(targets))
	for _, t := range targets {
		item := healthItem{Name: t.name, Path: t.path}
		start := time.Now()
		resp, err := client.Get(strings.TrimRight(p.Base, "/") + t.path)
		item.MS = time.Since(start).Milliseconds()
		if err != nil {
			item.Err = err.Error()
			out = append(out, item)
			continue
		}
		n, _ := io.Copy(io.Discard, io.LimitReader(resp.Body, 4<<20))
		_ = resp.Body.Close()
		item.Status = resp.StatusCode
		item.Bytes = n
		item.OK = resp.StatusCode == http.StatusOK
		out = append(out, item)
	}
	p.healthAt = time.Now()
	p.healthLast = out
	return out
}

// ringWriter 只保留最后 max 字节。
// 面板会常驻数小时，无界缓冲会随着服务端日志一起涨上去。
type ringWriter struct {
	mu  sync.Mutex
	buf []byte
	max int
}

func (w *ringWriter) Write(p []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.buf = append(w.buf, p...)
	if len(w.buf) > w.max {
		w.buf = append([]byte(nil), w.buf[len(w.buf)-w.max:]...)
	}
	return len(p), nil
}

func (w *ringWriter) String() string {
	w.mu.Lock()
	defer w.mu.Unlock()
	return string(w.buf)
}
