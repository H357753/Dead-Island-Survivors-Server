// Package applog 把服务端运行记录落到按天切分的日志文件。
//
// 目标：进程被杀、崩溃或重启之后，仍能回答“哪个请求在什么时候改了什么”。
// 三类记录共用一条时间线：
//
//	REQ   每个 HTTP 请求：方法、路径、状态码、耗时、响应字节、请求体摘要
//	SAVE  每次写存档：文件名、字节数、字段级 diff（旧值 → 新值）
//	EVT   业务事件（换岛、幸存者库存变化、每日重置……）
//
// 另外把标准库 log 的输出重定向到同一个文件（控制台同时保留），
// 这样已有的 log.Printf（袭击结算、UNHANDLED 等）天然落盘。
//
// 文件按本地日期切分：logs/server-2026-10-25.log；
// 单文件超过 32MB 时改用 server-2026-10-25.2.log 继续写；
// 启动时清理 14 天前的日志。
package applog

import (
	"fmt"
	"io"
	"log"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	// retentionDays 是日志保留天数（按文件名里的日期判断）。
	retentionDays = 14
	// maxFileBytes 是单文件上限；超过后换到带序号的文件继续写。
	maxFileBytes = 32 << 20
	// timeLayout 带毫秒与时区，便于和客户端 logcat 对齐。
	timeLayout = "2006-01-02T15:04:05.000-07:00"
	// filePrefix 是日志文件名前缀。
	filePrefix = "server-"
)

// Logger 是按天切分的追加写入器；实现 io.Writer 供标准库 log 使用。
type Logger struct {
	dir string
	now func() time.Time // 测试可注入；nil 用 time.Now

	mu   sync.Mutex
	f    *os.File
	day  string // 当前文件对应的日期（2006-01-02）
	size int64  // 当前文件已写字节数
	seq  int    // 当天的分段序号：0=server-YYYY-MM-DD.log，1=.1.log …
}

// Open 打开（必要时创建）日志目录，接到标准库 log 上并立即返回。
//
// 目录不可写时返回错误，调用方决定是否降级为只写控制台。
func Open(dir string) (*Logger, error) {
	l := &Logger{dir: dir, now: time.Now}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, err
	}
	l.mu.Lock()
	err := l.openLocked(l.now())
	l.mu.Unlock()
	if err != nil {
		return nil, err
	}
	l.cleanupOld()

	// 标准库 log：去掉自带时间戳（本包统一加 ISO 时间），同时写控制台与文件。
	log.SetFlags(0)
	log.SetPrefix("")
	log.SetOutput(io.MultiWriter(os.Stderr, l))
	return l, nil
}

// Close 关闭当前文件并恢复标准库 log 的默认输出。
func (l *Logger) Close() {
	l.mu.Lock()
	if l.f != nil {
		_ = l.f.Close()
		l.f = nil
	}
	l.mu.Unlock()
	log.SetOutput(os.Stderr)
	log.SetFlags(log.LstdFlags)
}

// SetClock 替换时间源；只应在测试里使用（验证跨天切分）。
func (l *Logger) SetClock(now func() time.Time) {
	l.mu.Lock()
	l.now = now
	l.mu.Unlock()
}

// Write 实现 io.Writer：给标准库 log 的每条消息加时间戳后落盘。
// 返回 len(p) 以配合 io.MultiWriter（否则会被判定为短写）。
func (l *Logger) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if len(p) == 0 {
		return 0, nil
	}
	if err := l.ensureLocked(l.now()); err != nil {
		return len(p), nil
	}
	ts := l.now().Format(timeLayout)
	var b strings.Builder
	b.Grow(len(p) + 40)
	for _, line := range strings.Split(strings.TrimRight(string(p), "\n"), "\n") {
		b.WriteString(ts)
		b.WriteByte(' ')
		b.WriteString(line)
		b.WriteByte('\n')
	}
	n, err := l.f.Write([]byte(b.String()))
	l.size += int64(n)
	if err != nil {
		return len(p), nil
	}
	return len(p), nil
}

// line 写一行带标签的结构化记录（REQ / SAVE / EVT）。
func (l *Logger) line(tag, msg string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if err := l.ensureLocked(l.now()); err != nil {
		return
	}
	n, err := l.f.Write([]byte(l.now().Format(timeLayout) + " " + tag + " " + msg + "\n"))
	l.size += int64(n)
	if err != nil && current() == l {
		// 落盘失败不能影响业务；保留控制台可读性由标准 log 负责。
		fmt.Fprintf(os.Stderr, "applog: write failed: %v\n", err)
	}
}

// ensureLocked 在跨天或超过单文件上限时切换到新文件。
func (l *Logger) ensureLocked(now time.Time) error {
	day := now.Format("2006-01-02")
	if l.f != nil && l.day == day && l.size < maxFileBytes {
		return nil
	}
	if l.f != nil {
		_ = l.f.Close()
		l.f = nil
	}
	if l.day != day {
		l.day = day
		l.seq = 0
		l.size = 0
	}
	return l.openLocked(now)
}

// openLocked 打开当天第 seq 段文件；已存在且非空时顺延到下一段。
func (l *Logger) openLocked(now time.Time) error {
	day := now.Format("2006-01-02")
	if l.day != day {
		l.day = day
		l.seq = 0
		l.size = 0
	}
	for {
		path := l.pathFor(day, l.seq)
		f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
		if err != nil {
			return err
		}
		st, statErr := f.Stat()
		size := int64(0)
		if statErr == nil {
			size = st.Size()
		}
		// 已存在的分段写满了就换下一段，避免单文件无限增长。
		if l.seq > 0 && size >= maxFileBytes {
			_ = f.Close()
			l.seq++
			continue
		}
		l.f, l.size = f, size
		return nil
	}
}

// pathFor 拼出某天第 seq 段的文件名。
func (l *Logger) pathFor(day string, seq int) string {
	name := filePrefix + day
	if seq > 0 {
		name += "." + strconv.Itoa(seq)
	}
	return filepath.Join(l.dir, name+".log")
}

// cleanupOld 删除超过保留期的日志（按文件名日期，不看 mtime）。
func (l *Logger) cleanupOld() {
	entries, err := os.ReadDir(l.dir)
	if err != nil {
		return
	}
	cutoff := l.now().AddDate(0, 0, -retentionDays).Format("2006-01-02")
	for _, e := range entries {
		name := e.Name()
		if e.IsDir() || !strings.HasPrefix(name, filePrefix) || !strings.HasSuffix(name, ".log") {
			continue
		}
		day := strings.TrimSuffix(strings.TrimPrefix(name, filePrefix), ".log")
		if i := strings.IndexByte(day, '.'); i >= 0 {
			day = day[:i]
		}
		if len(day) != len("2006-01-02") || day >= cutoff {
			continue
		}
		_ = os.Remove(filepath.Join(l.dir, name))
	}
}

// ---- 进程级单例：业务代码不需要到处传 Logger ----

var (
	globalMu sync.RWMutex
	global   *Logger
)

func current() *Logger {
	globalMu.RLock()
	defer globalMu.RUnlock()
	return global
}

// SetGlobal 把 l 设为进程日志出口；Close 后为 nil。
func SetGlobal(l *Logger) {
	globalMu.Lock()
	global = l
	globalMu.Unlock()
}

// CloseGlobal 关闭并注销进程日志出口。
func CloseGlobal() {
	globalMu.Lock()
	l := global
	global = nil
	globalMu.Unlock()
	if l != nil {
		l.Close()
	}
}

// Enabled 报告是否已配置日志文件。
func Enabled() bool { return current() != nil }

// Event 记录一条业务事件：kind 用点分小写（如 raid.settle），
// 之后的参数按 key, value 成对给出。
func Event(kind string, kv ...any) {
	l := current()
	if l == nil {
		return
	}
	l.line("EVT", kind+formatKV(kv))
}

// RequestStart 在分派前记录请求（方法、路径、请求体摘要）。
//
// 先记 REQ 再处理：进程若在处理中崩溃，最后一条 REQ 就是“正在处理的请求”。
// 处理结束再记一行 RES（状态码/耗时/字节数），夹在两者之间的 SAVE/EVT
// 就是这次请求造成的变化。
func RequestStart(method, path, body string) {
	l := current()
	if l == nil {
		return
	}
	msg := method + " " + path
	if body != "" {
		msg += " body=" + quoteValue(body)
	}
	l.line("REQ", msg)
}

// RequestDone 在分派后记录结果（状态码、耗时、响应字节、错误响应摘要）。
func RequestDone(method, path string, status int, dur time.Duration, respBytes int, preview string) {
	l := current()
	if l == nil {
		return
	}
	var b strings.Builder
	b.WriteString(method)
	b.WriteByte(' ')
	b.WriteString(path)
	b.WriteString(" ")
	b.WriteString(strconv.Itoa(status))
	b.WriteString(" ")
	b.WriteString(strconv.FormatInt(dur.Milliseconds(), 10))
	b.WriteString("ms ")
	b.WriteString(strconv.Itoa(respBytes))
	b.WriteString("B")
	if preview != "" {
		b.WriteString(" resp=")
		b.WriteString(quoteValue(preview))
	}
	l.line("RES", b.String())
}

// Save 记录一次成功的存档写入：文件名、新内容字节数、字段级 diff。
func Save(name string, oldRaw, newRaw []byte) {
	l := current()
	if l == nil {
		return
	}
	msg := name + " " + strconv.Itoa(len(newRaw)) + "B"
	if diff := diffSummary(oldRaw, newRaw, 12); diff != "" {
		msg += " " + diff
	}
	l.line("SAVE", msg)
}

// formatKV 把 key,value 对拼成 k=v，值里有空白就加引号。
func formatKV(kv []any) string {
	var b strings.Builder
	for i := 0; i+1 < len(kv); i += 2 {
		key := fmt.Sprint(kv[i])
		val := fmt.Sprint(kv[i+1])
		b.WriteByte(' ')
		b.WriteString(key)
		b.WriteByte('=')
		b.WriteString(quoteValue(val))
	}
	return b.String()
}

// quoteValue 只在必要时加引号，日志仍然可读。
func quoteValue(s string) string {
	s = strings.ReplaceAll(s, "\n", " ")
	s = strings.ReplaceAll(s, "\r", "")
	if s == "" {
		return `""`
	}
	if strings.ContainsAny(s, " \t\"=") {
		return strconv.Quote(s)
	}
	return s
}
