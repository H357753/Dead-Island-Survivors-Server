// 本文件把服务端日志推给面板：首屏回填一段，之后按增量推送。
//
// 服务端日志由 applog 按天切分、行首是 ISO 时间，四类标记 REQ/RES/SAVE/EVT
// 共用一条时间线。这里不做二次解析之外的加工，前端按标记过滤即可。
package panel

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

// logTimeLayout 与 internal/applog 的 timeLayout 保持一致。
const logTimeLayout = "2006-01-02T15:04:05.000-07:00"

// backfillLines 是首屏回填的行数；再多前端也没人看。
const backfillLines = 200

// LogEntry 是推给前端的一行日志。
type LogEntry struct {
	Time  string `json:"t"`  // HH:MM:SS.mmm，非标准行留空
	Level string `json:"lv"` // REQ / RES / SAVE / EVT / ERR / SYS
	Text  string `json:"msg"`
}

// tailer 跟踪一个日志文件的读取位置。
//
// 单独记 name 是为了跨天：服务端换文件后这里跟着换，不会停在前一天的尾巴上。
type tailer struct {
	dir string

	mu      sync.Mutex
	name    string
	off     int64
	pending []byte // 上次读到的不完整行
}

func newTailer(dir string) *tailer { return &tailer{dir: dir} }

// latestName 优先取今天，没有则取最近修改的那个。
func (t *tailer) latestName() string {
	today := "server-" + time.Now().Format("2006-01-02") + ".log"
	if _, err := os.Stat(filepath.Join(t.dir, today)); err == nil {
		return today
	}
	matches, _ := filepath.Glob(filepath.Join(t.dir, "server-*.log"))
	best, bestMod := "", time.Time{}
	for _, m := range matches {
		st, err := os.Stat(m)
		if err != nil {
			continue
		}
		if st.ModTime().After(bestMod) {
			best, bestMod = filepath.Base(m), st.ModTime()
		}
	}
	return best
}

// backfill 读文件末尾最多 256KB，取最后 n 行，并把读取位置定在文件末尾。
// 这样后续 poll 只推新内容，不会和首屏重复。
func (t *tailer) backfill(n int) []LogEntry {
	t.mu.Lock()
	defer t.mu.Unlock()

	name := t.latestName()
	if name == "" {
		return nil
	}
	f, err := os.Open(filepath.Join(t.dir, name))
	if err != nil {
		return nil
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return nil
	}

	const window = 256 << 10
	size := st.Size()
	start := size - window
	if start < 0 {
		start = 0
	}
	buf := make([]byte, size-start)
	if _, err := f.ReadAt(buf, start); err != nil && err != io.EOF {
		return nil
	}
	lines := splitLines(buf)
	if start > 0 && len(lines) > 0 {
		lines = lines[1:] // 首行多半被窗口截断
	}
	if len(lines) > n {
		lines = lines[len(lines)-n:]
	}

	t.name = name
	t.off = size
	t.pending = nil
	return parseLines(lines)
}

// poll 读取上次位置之后的新内容，返回完整的行。
func (t *tailer) poll() []LogEntry {
	t.mu.Lock()
	defer t.mu.Unlock()

	name := t.latestName()
	if name == "" {
		return nil
	}
	if name != t.name {
		t.name = name
		t.off = 0
		t.pending = nil
	}
	f, err := os.Open(filepath.Join(t.dir, name))
	if err != nil {
		return nil
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return nil
	}
	if st.Size() < t.off {
		// 文件被截断或替换，重新从头读
		t.off = 0
		t.pending = nil
	}
	if st.Size() == t.off {
		return nil
	}

	buf := make([]byte, st.Size()-t.off)
	n, err := f.ReadAt(buf, t.off)
	if n <= 0 {
		if err != nil && err != io.EOF {
			return nil
		}
		return nil
	}
	t.off += int64(n)

	data := append(t.pending, buf[:n]...)
	idx := bytes.LastIndexByte(data, '\n')
	if idx < 0 {
		t.pending = data // 还没写完整，等下一轮
		return nil
	}
	t.pending = append([]byte(nil), data[idx+1:]...)
	return parseLines(splitLines(data[:idx]))
}

func splitLines(b []byte) []string {
	s := strings.TrimRight(string(b), "\r\n")
	if s == "" {
		return nil
	}
	return strings.Split(s, "\n")
}

func parseLines(lines []string) []LogEntry {
	out := make([]LogEntry, 0, len(lines))
	for _, line := range lines {
		if strings.TrimSpace(line) == "" {
			continue
		}
		out = append(out, parseLine(line))
	}
	return out
}

func parseLine(line string) LogEntry {
	e := LogEntry{Level: "SYS"}
	line = strings.TrimRight(line, "\r")
	if len(line) > len(logTimeLayout) && line[len(logTimeLayout)] == ' ' {
		if ts, err := time.Parse(logTimeLayout, line[:len(logTimeLayout)]); err == nil {
			e.Time = ts.Format("15:04:05.000")
			line = line[len(logTimeLayout)+1:]
		}
	}
	// 标记从正文里剥掉：前端已经有独立的一列显示级别，正文再带一遍只是重复。
	switch {
	case strings.HasPrefix(line, "REQ "):
		e.Level = "REQ"
		line = strings.TrimLeft(line[4:], " ")
	case strings.HasPrefix(line, "RES "):
		e.Level = "RES"
		line = strings.TrimLeft(line[4:], " ")
	case strings.HasPrefix(line, "SAVE "):
		e.Level = "SAVE"
		line = strings.TrimLeft(line[5:], " ")
	case strings.HasPrefix(line, "EVT "):
		e.Level = "EVT"
		line = strings.TrimLeft(line[4:], " ")
	case strings.Contains(line, "UNHANDLED"), strings.Contains(line, "失败"), strings.Contains(line, "ERROR"):
		e.Level = "ERR"
	}
	e.Text = line
	return e
}

// handleLogStream 用 SSE 推送：先回填最近 200 行，再每 300ms 拉增量。
//
// 选 SSE 而不是 WebSocket：单向、文本、浏览器自带重连，服务端不用引依赖。
func (s *Server) handleLogStream(w http.ResponseWriter, r *http.Request) {
	flusher, ok := w.(http.Flusher)
	if !ok {
		writeErr(w, http.StatusInternalServerError, "当前连接不支持流式响应")
		return
	}
	h := w.Header()
	h.Set("Content-Type", "text/event-stream; charset=utf-8")
	h.Set("Cache-Control", "no-store")
	h.Set("Connection", "keep-alive")
	w.WriteHeader(http.StatusOK)

	t := newTailer(s.LogDir)
	writeEvent(w, "init", t.backfill(backfillLines))
	flusher.Flush()

	tick := time.NewTicker(300 * time.Millisecond)
	defer tick.Stop()
	beat := time.NewTicker(15 * time.Second)
	defer beat.Stop()

	for {
		select {
		case <-r.Context().Done():
			return
		case <-beat.C:
			fmt.Fprint(w, ": ping\n\n")
			flusher.Flush()
		case <-tick.C:
			if entries := t.poll(); len(entries) > 0 {
				writeEvent(w, "lines", entries)
				flusher.Flush()
			}
		}
	}
}

func writeEvent(w io.Writer, name string, v any) {
	b, err := json.Marshal(v)
	if err != nil {
		return
	}
	fmt.Fprintf(w, "event: %s\ndata: %s\n\n", name, b)
}
