// 面板诊断面：只读接口，回答「面板跑的是哪个版本、前端资源是哪份、最近调了哪些接口、数据文件新不新」。
// 排查时不依赖浏览器 DevTools，curl 一圈就能区分问题出在接口、数据还是前端缓存。
package panel

import (
	"crypto/sha256"
	"encoding/hex"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"runtime/debug"
	"sort"
	"strings"
	"sync"
	"time"
)

// panelVersion 由构建脚本用 -ldflags 覆盖；直接 go run 时保持 dev。
var panelVersion = "dev"

const (
	// 请求环形缓冲保留条数：够看出一次操作的调用链，又不至于无限吃内存。
	// /api/status 这类 2 秒轮询会快速占位，所以留 500 条而不是 50 条。
	requestRingSize = 500
	// 前端资源只展示短哈希：能区分版本，又不把响应撑大。
	webHashLimit = 12
)

type routeInfo struct {
	Method string `json:"method"`
	Path   string `json:"path"`
}

type requestEntry struct {
	Time   string `json:"time"`
	Method string `json:"method"`
	Path   string `json:"path"`
	Status int    `json:"status"`
	Ms     int64  `json:"ms"`
}

type webAsset struct {
	File string `json:"file"`
	Size int    `json:"size"`
	SHA  string `json:"sha"`
}

type fileStamp struct {
	Path   string `json:"path"`
	Exists bool   `json:"exists"`
	Size   int64  `json:"size"`
	MTime  string `json:"mtime"`
}

// debugState 是面板的诊断快照，全部在内存里，不落盘，也不参与任何业务判断。
type debugState struct {
	startedAt time.Time

	mu       sync.Mutex
	routes   []routeInfo
	requests []requestEntry
	total    int64

	webOnce sync.Once
	web     []webAsset
}

func newDebugState() *debugState { return &debugState{startedAt: time.Now()} }

// ensureDebug 兼容测试里直接构造 Server 字面量的旧用法：诊断面按需初始化。
// 正常路径在 New 里已建好，这里只兜底，避免 Handler 因为缺字段 panic。
func (s *Server) ensureDebug() *debugState {
	if s.dbg == nil {
		s.dbg = newDebugState()
	}
	return s.dbg
}

// resetRoutes 让 Handler() 可以重复装配（测试会多次调用），清单不会越叠越长。
func (d *debugState) resetRoutes() {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.routes = d.routes[:0]
}

func (d *debugState) addRoute(method, path string) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.routes = append(d.routes, routeInfo{Method: method, Path: path})
}

// addRequest 把一次已完成调用写进环形缓冲，最新的排最前，方便直接看最近一次操作。
func (d *debugState) addRequest(e requestEntry) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.requests = append(d.requests, e)
	if over := len(d.requests) - requestRingSize; over > 0 {
		d.requests = append(d.requests[:0], d.requests[over:]...)
	}
	d.total++
}

func (d *debugState) requestSnapshot() (int64, []requestEntry) {
	d.mu.Lock()
	defer d.mu.Unlock()
	out := make([]requestEntry, len(d.requests))
	for i, e := range d.requests {
		out[len(d.requests)-1-i] = e
	}
	return d.total, out
}

func (d *debugState) routeSnapshot() []routeInfo {
	d.mu.Lock()
	defer d.mu.Unlock()
	out := make([]routeInfo, len(d.routes))
	copy(out, d.routes)
	return out
}

// route 在注册路由时顺带记进诊断清单：路由表与实际 mux 同源，不会和文档各说各的。
func (s *Server) route(mux *http.ServeMux, pattern string, h http.HandlerFunc) {
	method, path, _ := strings.Cut(pattern, " ")
	s.dbg.addRoute(method, path)
	mux.HandleFunc(pattern, h)
}

// withRequestLog 记录 /api/ 调用的状态与耗时。日志流是长连接、调试接口会自我观测，
// 两者都跳过，避免噪音盖掉真正的写操作。
func (s *Server) withRequestLog(next http.Handler) http.Handler {
	dbg := s.ensureDebug()
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasPrefix(r.URL.Path, "/api/") ||
			r.URL.Path == "/api/logs/stream" ||
			strings.HasPrefix(r.URL.Path, "/api/debug/") {
			next.ServeHTTP(w, r)
			return
		}
		start := time.Now()
		rec := &statusRecorder{ResponseWriter: w, status: http.StatusOK}
		next.ServeHTTP(rec, r)
		dbg.addRequest(requestEntry{
			Time:   start.Format("15:04:05.000"),
			Method: r.Method,
			Path:   r.URL.Path,
			Status: rec.status,
			Ms:     time.Since(start).Milliseconds(),
		})
	})
}

// statusRecorder 只关心状态码；SSE 已被上面的过滤排除，不需要 Flusher 透传。
type statusRecorder struct {
	http.ResponseWriter
	status int
}

func (r *statusRecorder) WriteHeader(code int) {
	r.status = code
	r.ResponseWriter.WriteHeader(code)
}

// webAssets 对编译进 exe 的前端资源做一次哈希：页面行为异常时先确认浏览器拿到的
// 是不是当前这份代码，比清缓存重试快。
func (s *Server) webAssets() []webAsset {
	d := s.dbg
	d.webOnce.Do(func() {
		_ = fs.WalkDir(webFS, "web", func(path string, e fs.DirEntry, err error) error {
			if err != nil || e.IsDir() {
				return nil
			}
			data, err := webFS.ReadFile(path)
			if err != nil {
				return nil
			}
			sum := sha256.Sum256(data)
			d.web = append(d.web, webAsset{
				File: strings.TrimPrefix(path, "web/"),
				Size: len(data),
				SHA:  hex.EncodeToString(sum[:])[:webHashLimit],
			})
			return nil
		})
		sort.Slice(d.web, func(i, j int) bool { return d.web[i].File < d.web[j].File })
	})
	return d.web
}

type panelBuild struct {
	Version    string  `json:"version"`
	Go         string  `json:"go"`
	OS         string  `json:"os"`
	Arch       string  `json:"arch"`
	StartedAt  string  `json:"startedAt"`
	Uptime     int64   `json:"uptime"`
	Goroutines int     `json:"goroutines"`
	HeapMB     float64 `json:"heapMB"`
	Root       string  `json:"root"`
	LogDir     string  `json:"logDir"`
	Account    string  `json:"account"`
}

func (s *Server) buildSnapshot() panelBuild {
	var mem runtime.MemStats
	runtime.ReadMemStats(&mem)
	version := panelVersion
	if bi, ok := debug.ReadBuildInfo(); ok && bi.Main.Version != "" && bi.Main.Version != "(devel)" {
		version = bi.Main.Version
	}
	return panelBuild{
		Version:    version,
		Go:         runtime.Version(),
		OS:         runtime.GOOS,
		Arch:       runtime.GOARCH,
		StartedAt:  s.dbg.startedAt.Format("2006-01-02 15:04:05"),
		Uptime:     int64(time.Since(s.dbg.startedAt).Seconds()),
		Goroutines: runtime.NumGoroutine(),
		HeapMB:     float64(mem.HeapAlloc) / 1024 / 1024,
		Root:       s.Root,
		LogDir:     s.LogDir,
		Account:    s.AccountID,
	}
}

type debugSnapshot struct {
	Panel    panelBuild     `json:"panel"`
	Web      []webAsset     `json:"web"`
	Routes   []routeInfo    `json:"routes"`
	Total    int64          `json:"requestTotal"`
	Requests []requestEntry `json:"requests"`
	Files    []fileStamp    `json:"files"`
	Engine   serverStatus   `json:"engine"`
}

// handleDebugBuild 返回面板自身的构建信息与前端资源哈希。
func (s *Server) handleDebugBuild(w http.ResponseWriter, r *http.Request) {
	respondData(w, http.StatusOK, debugBuildView{Panel: s.buildSnapshot(), Web: s.webAssets()})
}

// debugBuildView 是构建信息接口的 data 形状。
type debugBuildView struct {
	Panel panelBuild `json:"panel"`
	Web   []webAsset `json:"web"`
}

// handleDebugRoutes 返回全部已注册路由，前端调试页按此渲染接口清单。
func (s *Server) handleDebugRoutes(w http.ResponseWriter, r *http.Request) {
	routes := s.dbg.routeSnapshot()
	respondData(w, http.StatusOK, debugRoutesView{Routes: routes, Count: len(routes)})
}

// debugRoutesView 是路由清单接口的 data 形状。
type debugRoutesView struct {
	Routes []routeInfo `json:"routes"`
	Count  int         `json:"count"`
}

// handleDebugRequests 返回最近的 API 调用记录，最新的在前。
func (s *Server) handleDebugRequests(w http.ResponseWriter, r *http.Request) {
	total, entries := s.dbg.requestSnapshot()
	respondData(w, http.StatusOK, debugRequestsView{Total: total, Entries: entries})
}

// debugRequestsView 是请求记录接口的 data 形状。Total 是未截断的总数，
// Entries 只含最近的一批；两者分开前端才能显示「显示 80 / 共 500」。
type debugRequestsView struct {
	Total   int64          `json:"total"`
	Entries []requestEntry `json:"entries"`
}

// handleDebugSnapshot 把排查一屏需要的证据合成一个响应：构建信息、路由、
// 最近请求、数据文件时间戳、服务端状态。数据文件时间戳能直接回答
// 「面板看到的是不是我刚改的那份」。
func (s *Server) handleDebugSnapshot(w http.ResponseWriter, r *http.Request) {
	total, entries := s.dbg.requestSnapshot()
	respondData(w, http.StatusOK, debugSnapshot{
		Panel:    s.buildSnapshot(),
		Web:      s.webAssets(),
		Routes:   s.dbg.routeSnapshot(),
		Total:    total,
		Requests: entries,
		Files:    s.dataFileStamps(),
		Engine:   s.statusSnapshot(),
	})
}

// dataFileStamps 列只读数据表与当前账号存档的 mtime：写回是否落盘、面板读的是哪份，
// 都靠这个对照，不用再手工翻目录。
func (s *Server) dataFileStamps() []fileStamp {
	tables := []string{
		"server/islands.json",
		"server/islands_config.json",
		"server/shop_data.json",
		"server/upgrade_costs.json",
		"server/item_catalog.json",
		"server/localization.json",
		"server/card_unlocks.json",
		"server/box_data.json",
	}
	out := make([]fileStamp, 0, len(tables)+16)
	for _, rel := range tables {
		out = append(out, s.stamp(rel))
	}

	// 存档文件随账号与游玩进度变化，目录里有什么就列什么，避免硬编码清单过时。
	dir := s.savesDir()
	if entries, err := os.ReadDir(dir); err == nil {
		for _, e := range entries {
			if e.IsDir() || !strings.HasSuffix(e.Name(), ".json") {
				continue
			}
			rel, err := filepath.Rel(s.Root, filepath.Join(dir, e.Name()))
			if err != nil {
				rel = filepath.Join("server/saves", e.Name())
			}
			out = append(out, s.stamp(filepath.ToSlash(rel)))
		}
	}
	return out
}

func (s *Server) stamp(rel string) fileStamp {
	st := fileStamp{Path: rel}
	info, err := os.Stat(filepath.Join(s.Root, filepath.FromSlash(rel)))
	if err != nil {
		return st
	}
	st.Exists = true
	st.Size = info.Size()
	st.MTime = info.ModTime().Format("2006-01-02 15:04:05")
	return st
}
