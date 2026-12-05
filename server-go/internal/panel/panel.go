// Package panel 是本机控制面板：把服务端启停、日志、存档与数值调整收进一个网页界面。
//
// 面板不持有任何游戏状态，只读写现有的 server/ 与 server/saves/ 布局，
// 因此关掉面板不影响正在运行的服务端；反过来，面板必须与项目根同机同目录，
// 不做远程部署，也不需要鉴权——它只绑回环地址。
package panel

import (
	"embed"
	"encoding/json"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"time"

	"di7d/server/internal/game"
)

//go:embed web
var webFS embed.FS

// Server 是面板的全部依赖。
type Server struct {
	Root   string // 项目根：其下有 server/、server-go/、logs/
	LogDir string // 服务端日志目录
	Engine *Proc  // 服务端进程控制

	// AccountID 是面板展示的账号存档目录。
	// 服务端 2026-11 改成多账号后存档落在 server/saves/accounts/{id}/，
	// 为空表示旧的单账号布局（直接放 server/saves/），用于兼容测试夹具。
	AccountID string

	// Game 只用于读存档视图（岛屿进度、银行）。
	// 加载失败时为 nil：数据表坏了面板仍要能启动，不然连日志都看不到。
	Game *game.Store

	// dbg 是只读诊断面（见 debug.go）：构建信息、路由清单、最近调用与数据文件时间戳。
	// 与业务状态无关，只用来回答「面板到底跑的是哪份代码、哪份数据」。
	dbg *debugState

	// gdata 是「改完数据怎么进游戏」的同步链路（见 gamedata_sync.go）。
	gdata *gamedataSync
}

// New 按项目根装配面板。
func New(root string) *Server {
	abs, err := filepath.Abs(root)
	if err != nil {
		abs = root
	}
	srv := &Server{
		Root:   abs,
		LogDir: filepath.Join(abs, "logs"),
		Engine: &Proc{
			Root: abs,
			Exe:  filepath.Join(abs, "server-go", "dead-island-server.exe"),
			Addr: ":8080",
			Base: "http://127.0.0.1:8080",
		},
		dbg: newDebugState(),
	}
	srv.gdata = newGamedataSync(srv)
	// 存档视图用；加载失败不阻塞面板启动。
	// 存档目录必须按账号解析，否则读到的是空的根目录，所有页面全 0。
	srv.AccountID = pickAccount(filepath.Join(abs, "server", "saves"))
	if g, err := game.New(filepath.Join(abs, "server"), srv.savesDir()); err == nil {
		srv.Game = g
	}
	return srv
}

// Handler 装配路由。
//
// 用 Go 1.22 的方法 + 通配路由，避免自己写一层分派；
// 静态资源挂在最后，前缀 "/" 只在没有更具体匹配时命中。
func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	// 诊断清单与真实路由同源：注册时顺带记录，避免文档、路由、前端三处各说各话。
	s.ensureDebug().resetRoutes()

	s.route(mux, "GET /api/status", s.handleStatus)
	s.route(mux, "POST /api/engine/start", s.handleEngineStart)
	s.route(mux, "POST /api/engine/stop", s.handleEngineStop)
	s.route(mux, "POST /api/engine/restart", s.handleEngineRestart)
	s.route(mux, "GET /api/logs/stream", s.handleLogStream)
	s.route(mux, "GET /api/config", s.handleConfigRead)
	s.route(mux, "PUT /api/config", s.handleConfigWrite)
	s.route(mux, "GET /api/islands", s.handleIslands)
	s.route(mux, "PUT /api/islands", s.handleIslandWrite)
	s.route(mux, "PUT /api/islands/current", s.handleCurrentIsland)
	s.route(mux, "GET /api/islands/{configId}/quests", s.handleIslandQuests)
	s.route(mux, "PUT /api/islands/{configId}/quests", s.handleQuestAction)
	s.route(mux, "GET /api/islands/{configId}/rewards", s.handleIslandRewards)
	s.route(mux, "PUT /api/islands/{configId}/rewards", s.handleIslandRewardsWrite)
	// 配置表 · 岛屿：一岛一页改静态参数（起始钢材/最大人数/阶段奖励）。
	s.route(mux, "GET /api/island-config", s.handleIslandConfig)
	s.route(mux, "PUT /api/island-config", s.handleIslandConfigWrite)
	// 配置表 · 收集品：分类覆盖层，页面用它筛选后批量改升级消耗。
	s.route(mux, "GET /api/collectibles/sources", s.handleCollectibleSources)
	s.route(mux, "PUT /api/collectibles/sources", s.handleCollectibleSourcesWrite)
	// 配置表 · 岛屿的宝箱参数：箱子在哪些岛参与尸群奖励抽签。
	s.route(mux, "GET /api/box-islands", s.handleBoxIslandState)
	s.route(mux, "PUT /api/box-islands", s.handleBoxIslandWrite)
	s.route(mux, "GET /api/items", s.handleItems)
	s.route(mux, "POST /api/items/grant", s.handleItemGrant)
	s.route(mux, "GET /api/bank", s.handleBank)
	s.route(mux, "PUT /api/bank", s.handleBankWrite)
	s.route(mux, "GET /api/achievements", s.handleAchievements)
	s.route(mux, "PUT /api/achievements", s.handleAchievementWrite)
	s.route(mux, "GET /api/boxes", s.handleBoxes)
	s.route(mux, "PUT /api/boxes", s.handleBoxWrite)
	s.route(mux, "POST /api/boxes/grant", s.handleBoxGrant)
	s.route(mux, "POST /api/boxes/delete", s.handleBoxDelete)
	s.route(mux, "GET /api/boxes/sources", s.handleBoxSources)
	s.route(mux, "PUT /api/boxes/sources", s.handleBoxSourcesWrite)
	s.route(mux, "GET /api/shop", s.handleShop)
	s.route(mux, "PUT /api/shop", s.handleShopWrite)
	s.route(mux, "GET /api/camps", s.handleCamps)
	s.route(mux, "PUT /api/camps/workers", s.handleWorkerWrite)
	s.route(mux, "GET /api/saves", s.handleSaveList)
	s.route(mux, "GET /api/saves/{name}", s.handleSaveRead)
	s.route(mux, "PUT /api/saves/{name}", s.handleSaveWrite)
	s.route(mux, "GET /api/values", s.handleValuesRead)
	s.route(mux, "PUT /api/values", s.handleValuesWrite)
	s.route(mux, "GET /api/balance", s.handleBalanceRead)
	s.route(mux, "PUT /api/balance", s.handleBalanceWrite)

	// 通用「数据 → 游戏」同步：配置表各页共用同一条链路
	// （构建 patch_gamedata_*.py → 重启服务端 → 推送设备 → 冷启动）。
	s.route(mux, "GET /api/gamedata/status", s.handleGamedataStatus)
	s.route(mux, "POST /api/gamedata/sync", s.handleGamedataSync)
	s.route(mux, "POST /api/gamedata/verify", s.handleGamedataVerify)
	s.route(mux, "GET /api/gamedata/auto", s.handleGamedataAutoRead)
	s.route(mux, "PUT /api/gamedata/auto", s.handleGamedataAutoWrite)

	// 只读诊断面：给面板自己和排查脚本用，不参与业务判断。
	s.route(mux, "GET /api/debug/build", s.handleDebugBuild)
	s.route(mux, "GET /api/debug/routes", s.handleDebugRoutes)
	s.route(mux, "GET /api/debug/requests", s.handleDebugRequests)
	s.route(mux, "GET /api/debug/snapshot", s.handleDebugSnapshot)

	web, _ := fs.Sub(webFS, "web")
	mux.Handle("GET /", noStore(http.FileServer(http.FS(web))))
	return s.withRequestLog(mux)
}

// noStore 关掉浏览器缓存：面板前端改动频繁，重启面板后必须立刻看到新版本。
func noStore(h http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		h.ServeHTTP(w, r)
	})
}

// serverStatus 是 /api/status 的响应。
type serverStatus struct {
	Running   bool         `json:"running"`
	Addr      string       `json:"addr"`
	PID       int          `json:"pid"`
	Process   string       `json:"process"`
	Owned     bool         `json:"owned"`             // 是否由本面板拉起
	Account   string       `json:"account,omitempty"` // 存档所属账号，空表示旧单账号布局
	StartedAt string       `json:"startedAt,omitempty"`
	Uptime    int64        `json:"uptime"` // 秒
	ExePath   string       `json:"exePath"`
	ExeOK     bool         `json:"exeOk"`
	LastErr   string       `json:"lastErr,omitempty"`
	Health    []healthItem `json:"health"`
}

func (s *Server) handleStatus(w http.ResponseWriter, r *http.Request) {
	respondData(w, http.StatusOK, s.statusSnapshot())
}

// statusSnapshot 同时服务 /api/status 与 /api/debug/snapshot：状态口径只有一处，
// 两个接口不会给出互相矛盾的答案。
func (s *Server) statusSnapshot() serverStatus {
	st := serverStatus{Addr: s.Engine.Addr, ExePath: s.Engine.Exe, Account: s.AccountID}
	if _, err := os.Stat(s.Engine.Exe); err == nil {
		st.ExeOK = true
	}
	st.Running = s.Engine.Listening()
	if st.Running {
		st.PID, st.Process = s.Engine.FindPID()
		st.Health = s.Engine.Health()
	}
	st.Owned, st.StartedAt, st.Uptime, st.LastErr = s.Engine.OwnedInfo()
	return st
}

func (s *Server) handleEngineStart(w http.ResponseWriter, r *http.Request) {
	pid, err := s.Engine.Start()
	if err != nil {
		writeErr(w, http.StatusConflict, "%v", err)
		return
	}
	respondData(w, http.StatusOK, engineResult{PID: pid})
}

func (s *Server) handleEngineStop(w http.ResponseWriter, r *http.Request) {
	if err := s.Engine.Stop(); err != nil {
		writeErr(w, http.StatusConflict, "%v", err)
		return
	}
	respondData(w, http.StatusOK, engineResult{})
}

func (s *Server) handleEngineRestart(w http.ResponseWriter, r *http.Request) {
	if err := s.Engine.Stop(); err != nil {
		writeErr(w, http.StatusConflict, "%v", err)
		return
	}
	pid, err := s.Engine.Start()
	if err != nil {
		writeErr(w, http.StatusConflict, "%v", err)
		return
	}
	respondData(w, http.StatusOK, engineResult{PID: pid})
}

// engineResult 是启停类接口的 data 形状：只有「拉起成功」才有 pid。
type engineResult struct {
	PID int `json:"pid,omitempty"`
}

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}

func writeErr(w http.ResponseWriter, code int, format string, args ...any) {
	// 早期所有错误都归到同一类；本轮起按状态码给出稳定机器码，
	// 前端可以按 code 分支而不是去匹配中文文案。
	apiCode := codeBadRequest
	switch code {
	case http.StatusNotFound:
		apiCode = codeNotFound
	case http.StatusConflict:
		apiCode = codeConflict
	case http.StatusServiceUnavailable:
		apiCode = codeUnavailable
	case http.StatusInternalServerError:
		apiCode = codeInternal
	}
	respondErrCode(w, code, apiCode, format, args...)
}

// nowText 给前端一个统一的时间格式，避免各处理各写一遍。
func nowText() string { return time.Now().Format("2006-01-02 15:04:05") }
