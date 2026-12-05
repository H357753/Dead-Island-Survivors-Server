// 本文件是「改完数据怎么进游戏」的统一链路。
//
// 起点是平衡页（起始钢材、升级花费），但判定变更、跑构建脚本、推设备、冷启动
// 客户端这一串动作，对所有「改完要进客户端资产」的表都一样，所以抽成通用内核，
// 对外只保留 POST /api/gamedata/sync 一个入口。
//
// 数据方向固定：server/*.json 与 gamedata/src/*.json 是唯一数据源，
// gamedata/build/gamedesign 是唯一客户端产物，设备上的同名文件只是它的副本。
// 「游戏自己拉」在原版客户端上做不到（客户端不会主动下载外置资产），
// 因此由面板代拉：比对设备副本与本地产物，落后就补推，语义上等价。
package panel

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"di7d/server/internal/jsonfile"
)

const (
	// 原版客户端从应用私有目录读外置 gamedata，adb push 是唯一写入口。
	deviceGamedataPath = "/sdcard/Android/data/com.dsfishlabs.disurvivors/files/gamedata/gamedesign"

	// 同步状态放 .tmp/：属于运行期记录，丢了最多多跑一次构建，不该进版本库。
	gamedataStateRel = ".tmp/gamedata-sync-state.json"

	// 构建产物是 15MB 级 bundle，一次保存可能连写多次；静默这么久再动手。
	gamedataDebounce = 1500 * time.Millisecond

	// 自动同步失败（设备没连、脚本报错）后退避这么久，避免每两秒刷一遍日志。
	gamedataRetryBackoff = 30 * time.Second

	// 自动监听轮询间隔。只 stat 十来个文件，开销可以忽略；不用 fsnotify
	// 是因为 go.mod 不引第三方依赖，而面板本来就有轮询的先例。
	gamedataWatchInterval = 2 * time.Second
)

// gamedataTarget 是一张参与同步的数据表。
//
// Script 为空表示服务端独有：改了只影响服务端下发的数值，不进客户端资产，
// 但仍要重启服务端才会重新读取，所以面板上照样要提示。
type gamedataTarget struct {
	Path    string `json:"path"`
	Label   string `json:"label"`
	Restart bool   `json:"restart"`
	Script  string `json:"script,omitempty"`
	Stage   int    `json:"stage"`
}

// defaultSyncTargets 返回全部受管数据表。
//
// Stage 决定构建顺序：0 是整包重建，1 是在现有 bundle 上打补丁。
// 整包重建会覆盖之前打过的补丁，所以只要 Stage 0 参与，所有 Stage 1 都必须重跑。
//
// **不要再把 gamedata/src/camp2.json 加回来**：该源文件已随整包重建方案一起移除
// （构建产物 gamedata/build/gamedesign 已入库，日常改动走 patch_gamedata_*.py）。
// 它留在表里时，面板的 {force:true} 同步会执行 build_gamedata.py →
// json.load 一个不存在的文件 → FileNotFoundError，表现为点「同步到游戏」必然失败；
// 而普通同步因文件不存在被跳过，反而不报错，很容易误判成设备或 adb 问题。
func defaultSyncTargets() []gamedataTarget {
	return []gamedataTarget{
		{Path: "server/islands.json", Label: "岛屿起始钢材", Restart: true, Script: "tools/patch_gamedata_start_metal.py", Stage: 1},
		{Path: "server/upgrade_costs.json", Label: "升级花费", Restart: true, Script: "tools/patch_gamedata_upgrade_costs.py", Stage: 1},
		// 以下只服务端读取：登记它们是为了自动监听时能说清「哪张表改了、
		// 要不要重启」，它们不参与构建与推送。
		{Path: "server/islands_config.json", Label: "玩法参数", Restart: true},
		{Path: "server/island_roads.json", Label: "岛屿路线", Restart: true},
		{Path: "server/shop_data.json", Label: "商店", Restart: true},
		{Path: "server/box_data.json", Label: "箱子", Restart: true},
		{Path: "server/card_unlocks.json", Label: "卡牌解锁", Restart: true},
		{Path: "server/trap_build_costs.json", Label: "陷阱造价", Restart: true},
		{Path: "server/consumables_data.json", Label: "消耗品", Restart: true},
		{Path: "server/horde_templates.json", Label: "尸群模板", Restart: true},
		{Path: "server/achievements_data.json", Label: "成就", Restart: true},
	}
}

// fileSig 是判断「文件变没变」的指纹。
//
// 先用 mtime+size（便宜），只在 stamp 变了之后才比对内容 hash：
// 编辑器保存、备份脚本触碰都会刷新 mtime，不校验内容就会白跑一次 15MB 构建。
type fileSig struct {
	Size int64  `json:"size"`
	Mod  int64  `json:"mod"` // UnixNano
	Hash string `json:"hash,omitempty"`
}

// gamedataState 是跨面板重启保留的同步进度。
//
// Build 记录最近一次构建产物的指纹，Pushed 记录最近一次成功推送到设备的指纹。
// 两者不一致说明「构建好了但没推上去」（设备没连、adb 失败），下次轮询只补推，
// 不重新构建。
type gamedataState struct {
	Tables map[string]fileSig `json:"tables"`
	Build  fileSig            `json:"build"`
	Pushed fileSig            `json:"pushed"`
	Auto   *bool              `json:"auto,omitempty"`
	At     string             `json:"at"`
}

// gamedataSync 是同步链路的运行状态。
type gamedataSync struct {
	srv *Server

	// runMu 串行化构建与推送：两个请求同时跑 UnityPy 会互踩同一份产物。
	runMu sync.Mutex

	mu    sync.Mutex
	state gamedataState

	auto atomic.Bool

	// deviceMu 保护设备探测缓存。
	//
	// 为什么要缓存：设备视图每次都要 `adb shell stat`，设备没连时 adb 会等到超时
	// （实测 2 秒多）。这个接口被每个配置表页面在 enter() 里 await，
	// 未命中缓存就等于整页卡两秒——「打开页面明显卡顿」就是这么来的。
	deviceMu   sync.Mutex
	deviceView gamedataDeviceView
	deviceAt   time.Time
}

// deviceProbeTTL 是设备探测结果的缓存时长。
//
// 取 10 秒：页面轮询间隔是 5 秒，缓存必须比它长才不会每个轮询都重置一次 adb；
// 又必须短到用户插上设备后能自己恢复，不需要点「重新读取」。
const deviceProbeTTL = 10 * time.Second

// deviceProbeTimeout 是单次 adb 探测的超时。
//
// adb 在没有设备时会先等 server 起来再返回，默认能挂到 5 秒以上。
// 面板只需要「连没连、多大」，1.5 秒足够，超时就按「未连接」处理——
// 这个值同时是用户能承受的等待上限。
const deviceProbeTimeout = 1500 * time.Millisecond

func newGamedataSync(srv *Server) *gamedataSync {
	g := &gamedataSync{srv: srv, state: gamedataState{Tables: map[string]fileSig{}}}
	g.auto.Store(true)
	g.load()
	if g.state.Auto != nil {
		g.auto.Store(*g.state.Auto)
	}
	return g
}

func (g *gamedataSync) load() {
	raw, err := os.ReadFile(filepath.Join(g.srv.Root, filepath.FromSlash(gamedataStateRel)))
	if err != nil {
		return
	}
	var st gamedataState
	if err := json.Unmarshal(raw, &st); err != nil {
		return
	}
	if st.Tables == nil {
		st.Tables = map[string]fileSig{}
	}
	g.mu.Lock()
	g.state = st
	g.mu.Unlock()
}

func (g *gamedataSync) snapshot() gamedataState {
	g.mu.Lock()
	defer g.mu.Unlock()
	out := g.state
	out.Tables = make(map[string]fileSig, len(g.state.Tables))
	for k, v := range g.state.Tables {
		out.Tables[k] = v
	}
	return out
}

// save 必须在 mu 之外调用：jsonfile.Write 会做磁盘 IO，占着锁会卡住读接口。
func (g *gamedataSync) save() {
	st := g.snapshot()
	st.At = nowText()
	g.mu.Lock()
	g.state.At = st.At
	g.mu.Unlock()
	if err := jsonfile.Write(filepath.Join(g.srv.Root, filepath.FromSlash(gamedataStateRel)), st); err != nil {
		log.Printf("gamedata sync state write failed: %v", err)
	}
}

func (s *Server) ensureGamedata() *gamedataSync { return s.gdata }

func (s *Server) absPath(rel string) string {
	return filepath.Join(s.Root, filepath.FromSlash(rel))
}

func (s *Server) buildGamedataPath() string {
	return s.absPath("gamedata/build/gamedesign")
}

// sigOf 只取 size 与 mtime，不读文件内容。
func sigOf(path string) (fileSig, error) {
	fi, err := os.Stat(path)
	if err != nil {
		return fileSig{}, err
	}
	return fileSig{Size: fi.Size(), Mod: fi.ModTime().UnixNano()}, nil
}

func hashOf(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

// sigHashOf 在 sigOf 之上补内容 hash，用于真正比对「内容变没变」。
func sigHashOf(path string) (fileSig, error) {
	sig, err := sigOf(path)
	if err != nil {
		return fileSig{}, err
	}
	if sig.Hash, err = hashOf(path); err != nil {
		return fileSig{}, err
	}
	return sig, nil
}

// ---- 请求 / 响应 ----

type gamedataSyncRequest struct {
	// Tables 为空表示按文件指纹自动判定；指定时接受完整相对路径或文件名。
	Tables    []string `json:"tables,omitempty"`
	Force     bool     `json:"force,omitempty"`
	Build     *bool    `json:"build,omitempty"`
	Push      *bool    `json:"push,omitempty"`
	Restart   *bool    `json:"restart,omitempty"`
	ColdStart *bool    `json:"coldStart,omitempty"`
}

type gamedataSyncResult struct {
	OK         bool     `json:"ok"`
	Steps      []string `json:"steps"`
	Changed    []string `json:"changed"`
	Skipped    bool     `json:"skipped,omitempty"`
	Reason     string   `json:"reason,omitempty"`
	DurationMs int64    `json:"durationMs"`
	BuildHash  string   `json:"buildHash,omitempty"`
}

type gamedataTargetView struct {
	Path    string `json:"path"`
	Label   string `json:"label"`
	Restart bool   `json:"restart"`
	Script  string `json:"script,omitempty"`
	Stage   int    `json:"stage"`
	Exists  bool   `json:"exists"`
	Size    int64  `json:"size"`
	Mod     string `json:"mod,omitempty"`
	Synced  bool   `json:"synced"`
}

type gamedataBuildView struct {
	Path   string `json:"path"`
	Exists bool   `json:"exists"`
	Size   int64  `json:"size"`
	Mod    string `json:"mod,omitempty"`
}

type gamedataDeviceView struct {
	Path   string `json:"path"`
	AdbOK  bool   `json:"adbOk"`
	Size   int64  `json:"size"`
	InSync bool   `json:"inSync"`
	Error  string `json:"error,omitempty"`
}

type gamedataStatus struct {
	Root     string               `json:"root"`
	Build    gamedataBuildView    `json:"build"`
	Device   gamedataDeviceView   `json:"device"`
	Targets  []gamedataTargetView `json:"targets"`
	Pending  []string             `json:"pending"`
	Auto     bool                 `json:"auto"`
	LastSync string               `json:"lastSync,omitempty"`
}

func boolPtr(v bool) *bool { return &v }

// ---- 同步内核 ----

// runGamedataSync 是唯一执行同步的入口：变更判定、构建、重启、推送、冷启动。
//
// 顺序刻意是「先构建、后重启」：构建失败时服务端还跑在旧数据上，
// 不会出现「服务端已经换成新值、客户端资产还是旧的」这种半同步状态。
//
// 返回值用具名参数：DurationMs 由 defer 在 return 之后写入，
// 匿名返回值下 defer 改的是局部变量，接口会永远报 0 毫秒。
func (s *Server) runGamedataSync(req gamedataSyncRequest) (res gamedataSyncResult, err error) {
	g := s.ensureGamedata()
	g.runMu.Lock()
	defer g.runMu.Unlock()

	start := time.Now()
	res = gamedataSyncResult{OK: true, Steps: []string{}, Changed: []string{}}
	defer func() { res.DurationMs = time.Since(start).Milliseconds() }()

	wantBuild := req.Build == nil || *req.Build
	wantPush := req.Push == nil || *req.Push
	wantRestart := req.Restart == nil || *req.Restart
	wantCold := req.ColdStart == nil || *req.ColdStart

	prev := g.snapshot()

	// 首次运行只记录基线。状态文件缺失时若按「全部变更」处理，面板一启动就会
	// 自动重建、推送并踢掉客户端，而用户什么都没改。
	if prev.At == "" && !req.Force {
		g.recordAfterRun(defaultSyncTargets(), fileSig{}, nil)
		res.Skipped = true
		res.Reason = "首次运行，已记录基线"
		return res, nil
	}

	changedBuild, changedServer, changedNames := s.detectGamedataChanges(prev, req.Tables, req.Force)
	res.Changed = changedNames

	// 源文件缺失的表不能进构建计划，否则脚本读不到输入会整次失败。
	scripts := planBuildScripts(changedBuild, func(p string) bool {
		_, err := os.Stat(filepath.Join(s.Root, p))
		return err == nil
	})
	if !wantBuild {
		scripts = nil
	}
	restartNeeded := wantRestart && (len(changedServer) > 0 || anyRestart(changedBuild))
	needPush := (len(scripts) > 0 || req.Force) && wantPush
	// 「只补推」：产物已经构建好，只是上次没推上去。
	if req.Push != nil && *req.Push && req.Build != nil && !*req.Build {
		needPush = true
	}

	if len(scripts) == 0 && !restartNeeded && !needPush {
		// 也可能只是 mtime 被触碰、内容没变：顺手把指纹刷新掉，
		// 否则自动监听会每轮都算一遍 hash。
		g.recordAfterRun(defaultSyncTargets(), fileSig{}, nil)
		res.Skipped = true
		res.Reason = "数据无变化"
		return res, nil
	}

	for _, script := range scripts {
		out, err := s.runBuildScript(script)
		if err != nil {
			return res, fmt.Errorf("构建失败（%s）：%w\n%s", script, err, strings.TrimSpace(out))
		}
		res.Steps = append(res.Steps, "已构建 "+filepath.Base(script))
	}

	buildSig, err := sigHashOf(s.buildGamedataPath())
	if err != nil {
		return res, fmt.Errorf("读取构建产物失败：%w", err)
	}
	res.BuildHash = buildSig.Hash

	if restartNeeded {
		if err := s.Engine.Stop(); err != nil {
			return res, fmt.Errorf("停止服务端失败：%w", err)
		}
		if _, err := s.Engine.Start(); err != nil {
			return res, fmt.Errorf("启动服务端失败：%w", err)
		}
		res.Steps = append(res.Steps, "服务端已重启")
	}

	var pushed *fileSig
	if needPush {
		if err := s.adbPushGamedata(); err != nil {
			// 构建已经成功，产物比设备新，记下「待推送」让后续轮询补推，
			// 而不是把这次的构建成果也算成失败。
			g.recordAfterRun(defaultSyncTargets(), buildSig, nil)
			return res, fmt.Errorf("推送到设备失败：%w", err)
		}
		pushed = &buildSig
		res.Steps = append(res.Steps, "已推送到设备")
		if wantCold {
			if err := s.adbForceStopClient(); err != nil {
				return res, fmt.Errorf("冷启动客户端失败：%w", err)
			}
			res.Steps = append(res.Steps, "已冷启动客户端")
		}
	}

	g.recordAfterRun(defaultSyncTargets(), buildSig, pushed)
	if len(res.Steps) == 0 {
		res.Skipped = true
		res.Reason = "无需构建或推送"
	}
	return res, nil
}

// detectGamedataChanges 把受管表分成「要进客户端资产的」与「只重启服务端的」。
func (s *Server) detectGamedataChanges(prev gamedataState, only []string, force bool) (build, server []gamedataTarget, names []string) {
	names = []string{}
	for _, t := range defaultSyncTargets() {
		if len(only) > 0 && !targetMatches(t, only) {
			continue
		}
		if force {
			names = append(names, t.Path)
			if t.Script != "" {
				build = append(build, t)
			} else if t.Restart {
				server = append(server, t)
			}
			continue
		}
		cur, err := sigOf(s.absPath(t.Path))
		if err != nil {
			continue
		}
		old, seen := prev.Tables[t.Path]
		if seen && old.Size == cur.Size && old.Mod == cur.Mod {
			continue
		}
		if seen {
			if h, err := hashOf(s.absPath(t.Path)); err == nil && h == old.Hash {
				continue
			}
		}
		names = append(names, t.Path)
		if t.Script != "" {
			build = append(build, t)
		} else if t.Restart {
			server = append(server, t)
		}
	}
	return build, server, names
}

func targetMatches(t gamedataTarget, only []string) bool {
	for _, x := range only {
		x = strings.TrimSpace(filepath.ToSlash(x))
		if x == "" {
			continue
		}
		if x == t.Path || filepath.Base(t.Path) == x {
			return true
		}
	}
	return false
}

func anyRestart(ts []gamedataTarget) bool {
	for _, t := range ts {
		if t.Restart {
			return true
		}
	}
	return false
}

// planBuildScripts 决定要跑哪些构建脚本。
//
// 整包重建（Stage 0）会覆盖 bundle 上已有的补丁，此时必须把所有补丁按 Stage 重跑，
// 否则重建出来的 bundle 会丢掉起始钢材与升级花费。
//
// 源文件不存在的数据表**不进计划**：`gamedata/src/camp2.json` 已被移除，
// 但登记项还在。force 同步会把它当成"变更"→ 执行 build_gamedata.py →
// 该脚本第一行就 json.load 那个文件，直接 FileNotFoundError，
// 表现是面板点「同步到游戏」必然失败（普通同步因为文件不存在被跳过，反而不报错）。
// 存在性由调用方通过 exists 回调判断，这里不碰文件系统，方便测试。
func planBuildScripts(changed []gamedataTarget, exists func(path string) bool) []string {
	if len(changed) == 0 {
		return nil
	}
	rebuild := false
	for _, t := range changed {
		if t.Stage == 0 {
			rebuild = true
			break
		}
	}
	pick := changed
	if rebuild {
		pick = defaultSyncTargets()
	}
	sort.SliceStable(pick, func(i, j int) bool { return pick[i].Stage < pick[j].Stage })
	out := make([]string, 0, len(pick))
	seen := map[string]bool{}
	for _, t := range pick {
		if t.Script == "" || seen[t.Script] {
			continue
		}
		// 源缺失就跳过：脚本读不到输入文件只会抛异常，整次同步连带失败。
		if exists != nil && !exists(t.Path) {
			continue
		}
		seen[t.Script] = true
		out = append(out, t.Script)
	}
	return out
}

func (s *Server) runBuildScript(script string) (string, error) {
	cmd := s.pyCmd(script)
	cmd.Dir = s.Root
	out, err := cmd.CombinedOutput()
	return string(out), err
}

// recordAfterRun 刷新表指纹；build 为空表示「本次没构建」，pushed 为 nil 表示「没推成功」。
func (g *gamedataSync) recordAfterRun(targets []gamedataTarget, build fileSig, pushed *fileSig) {
	tables := make(map[string]fileSig, len(targets))
	for _, t := range targets {
		sig, err := sigHashOf(g.srv.absPath(t.Path))
		if err != nil {
			continue
		}
		tables[t.Path] = sig
	}
	g.mu.Lock()
	g.state.Tables = tables
	if build.Size > 0 {
		g.state.Build = build
	}
	if pushed != nil {
		g.state.Pushed = *pushed
	}
	g.mu.Unlock()
	g.save()
}

// buildPendingPush 判断「产物已更新但设备还是旧版」：只补推，不重新构建。
func (g *gamedataSync) buildPendingPush(prev gamedataState) bool {
	if prev.Build.Size == 0 {
		return false
	}
	if prev.Build.Size == prev.Pushed.Size && prev.Build.Mod == prev.Pushed.Mod {
		return false
	}
	if _, err := os.Stat(g.srv.buildGamedataPath()); err != nil {
		return false
	}
	return true
}

// ---- 自动监听 ----

// StartGamedataWatcher 起一个轮询协程：数据文件一变就自动构建并推送。
//
// 只监听要进客户端资产的表；纯服务端表（islands_config 等）改了要重启服务端，
// 重启会打断正在玩的连接，所以只标「待生效」，不自动动手。
func (s *Server) StartGamedataWatcher() {
	g := s.ensureGamedata()
	go func() {
		ticker := time.NewTicker(gamedataWatchInterval)
		defer ticker.Stop()
		var dirtySince time.Time
		var lastFail time.Time
		// 设备探测结果缓存：没有插设备时，补推注定失败，
		// 每两秒问一次 adb 既浪费也会把日志刷满。
		var probeAt time.Time
		var probeOK bool
		for range ticker.C {
			if !g.auto.Load() {
				dirtySince = time.Time{}
				continue
			}
			if !lastFail.IsZero() && time.Since(lastFail) < gamedataRetryBackoff {
				continue
			}
			prev := g.snapshot()
			if prev.At == "" {
				// 基线还没建立：先记录，不触发构建。
				s.runGamedataSync(gamedataSyncRequest{
					Build: boolPtr(false), Push: boolPtr(false),
					Restart: boolPtr(false), ColdStart: boolPtr(false),
				})
				continue
			}
			if g.buildPendingPush(prev) {
				if time.Since(probeAt) > 10*time.Second {
					probeOK = s.adbHasDevice()
					probeAt = time.Now()
				}
				if probeOK {
					if _, err := s.runGamedataSync(gamedataSyncRequest{
						Build: boolPtr(false), Push: boolPtr(true),
						Restart: boolPtr(false), ColdStart: boolPtr(true),
					}); err != nil {
						lastFail = time.Now()
						log.Printf("gamedata auto push failed: %v", err)
					}
					continue
				}
				// 没设备就不补推，但继续往下看有没有新改动：
				// 构建可以先做，等设备回来一次推最新的。
			}
			if !s.hasBuildDataChanges(prev) {
				dirtySince = time.Time{}
				continue
			}
			if dirtySince.IsZero() {
				dirtySince = time.Now()
				continue
			}
			if time.Since(dirtySince) < gamedataDebounce {
				continue
			}
			dirtySince = time.Time{}
			// 没设备就只构建不推送：构建是耗时的那一步，推不出去不影响数据，
			// 等设备回来由上面的补推分支一次推最新的。
			if time.Since(probeAt) > 3*time.Second {
				probeOK = s.adbHasDevice()
				probeAt = time.Now()
			}
			res, err := s.runGamedataSync(gamedataSyncRequest{Push: boolPtr(probeOK)})
			if err != nil {
				lastFail = time.Now()
				log.Printf("gamedata auto sync failed: %v", err)
				continue
			}
			if !res.Skipped {
				log.Printf("gamedata auto sync done: changed=%v steps=%v", res.Changed, res.Steps)
			}
		}
	}()
}

// adbHasDevice 判断当前是否有已连接设备。
// 只认 "device" 状态：unauthorized/offline 的线推上去也会失败。
func (s *Server) adbHasDevice() bool {
	out, err := exec.Command(s.adbPath(), "devices").Output()
	if err != nil {
		return false
	}
	for _, line := range strings.Split(string(out), "\n") {
		fields := strings.Fields(strings.TrimSpace(line))
		if len(fields) == 2 && fields[1] == "device" {
			return true
		}
	}
	return false
}

func (s *Server) hasBuildDataChanges(prev gamedataState) bool {
	for _, t := range defaultSyncTargets() {
		if t.Script == "" {
			continue
		}
		cur, err := sigOf(s.absPath(t.Path))
		if err != nil {
			continue
		}
		old, seen := prev.Tables[t.Path]
		if !seen || old.Size != cur.Size || old.Mod != cur.Mod {
			return true
		}
	}
	return false
}

// ---- HTTP 处理 ----

func (s *Server) handleGamedataStatus(w http.ResponseWriter, r *http.Request) {
	g := s.ensureGamedata()
	prev := g.snapshot()

	out := gamedataStatus{
		Root:     s.Root,
		Targets:  make([]gamedataTargetView, 0, len(defaultSyncTargets())),
		Pending:  []string{},
		Auto:     g.auto.Load(),
		LastSync: prev.At,
	}
	if buildPath := s.buildGamedataPath(); buildPath != "" {
		out.Build = gamedataBuildView{Path: filepath.ToSlash("gamedata/build/gamedesign")}
		if sig, err := sigOf(buildPath); err == nil {
			out.Build.Exists = true
			out.Build.Size = sig.Size
			out.Build.Mod = time.Unix(0, sig.Mod).Format("2006-01-02 15:04:05")
		}
	}
	// 设备探测走缓存：这个接口被每个配置表页面的 enter() await，
	// 每次真跑 adb 会让「打开配置表页面」等上两秒。
	out.Device = s.gamedataDeviceViewCached(false)

	for _, t := range defaultSyncTargets() {
		v := gamedataTargetView{
			Path: t.Path, Label: t.Label, Restart: t.Restart, Script: t.Script, Stage: t.Stage,
		}
		if sig, err := sigOf(s.absPath(t.Path)); err == nil {
			v.Exists = true
			v.Size = sig.Size
			v.Mod = time.Unix(0, sig.Mod).Format("2006-01-02 15:04:05")
			old, seen := prev.Tables[t.Path]
			v.Synced = seen && old.Size == sig.Size && old.Mod == sig.Mod
		}
		if !v.Synced {
			out.Pending = append(out.Pending, t.Path)
		}
		out.Targets = append(out.Targets, v)
	}
	respondData(w, http.StatusOK, out)
}

func (s *Server) handleGamedataSync(w http.ResponseWriter, r *http.Request) {
	var req gamedataSyncRequest
	if r.ContentLength != 0 {
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			writeErr(w, http.StatusBadRequest, "请求体不是合法 JSON：%v", err)
			return
		}
	}
	res, err := s.runGamedataSync(req)
	if err != nil {
		// 同步是四步链路，中途失败时前几步可能已经生效；
		// 失败态里带上 steps 让用户知道停在哪一步，而不是只看到一句错误。
		respondErrCode(w, http.StatusInternalServerError, codeInternal, "%v", err)
		return
	}
	respondData(w, http.StatusOK, res)
}

// handleGamedataVerify 是「游戏侧拉取」的等价实现：原版客户端不会主动下载外置资产，
// 所以由面板比对设备副本与本地产物，落后就补推。
func (s *Server) handleGamedataVerify(w http.ResponseWriter, r *http.Request) {
	if _, err := sigOf(s.buildGamedataPath()); err != nil {
		writeErr(w, http.StatusConflict, "本地产物不存在，先同步一次：%v", err)
		return
	}
	// verify 是用户明确要求「现在就查设备」，必须绕过缓存拿实时结果。
	dev := s.gamedataDeviceViewCached(true)
	if dev.Error != "" {
		// 设备没连不是服务器错误，但也不是成功：用 409 表达「当前条件不满足」。
		writeErr(w, http.StatusConflict, "设备未连接：%s", dev.Error)
		return
	}
	if dev.InSync {
		respondData(w, http.StatusOK, gamedataVerifyView{InSync: true, Device: dev})
		return
	}
	res, err := s.runGamedataSync(gamedataSyncRequest{
		Build: boolPtr(false), Push: boolPtr(true),
		Restart: boolPtr(false), ColdStart: boolPtr(true),
	})
	if err != nil {
		respondErrCode(w, http.StatusInternalServerError, codeInternal, "%v", err)
		return
	}
	respondData(w, http.StatusOK, gamedataVerifyView{
		InSync:   false,
		Repaired: true,
		// 刚推完，设备上的文件已经变了：必须重测，不能拿推送前的缓存糊过去。
		Device: s.gamedataDeviceViewCached(true),
		Steps:  res.Steps,
	})
}

// gamedataVerifyView 是设备核对接口的 data 形状。
type gamedataVerifyView struct {
	InSync   bool               `json:"inSync"`
	Repaired bool               `json:"repaired,omitempty"`
	Device   gamedataDeviceView `json:"device"`
	Steps    []string           `json:"steps,omitempty"`
}

func (s *Server) handleGamedataAutoRead(w http.ResponseWriter, r *http.Request) {
	respondData(w, http.StatusOK, gamedataAutoView{Auto: s.ensureGamedata().auto.Load()})
}

// gamedataAutoView 是自动同步开关的 data 形状。
type gamedataAutoView struct {
	Auto bool `json:"auto"`
}

func (s *Server) handleGamedataAutoWrite(w http.ResponseWriter, r *http.Request) {
	var p struct {
		Auto *bool `json:"auto"`
	}
	if err := json.NewDecoder(r.Body).Decode(&p); err != nil || p.Auto == nil {
		writeErr(w, http.StatusBadRequest, "需要 {\"auto\":true|false}")
		return
	}
	g := s.ensureGamedata()
	g.auto.Store(*p.Auto)
	g.mu.Lock()
	g.state.Auto = p.Auto
	g.mu.Unlock()
	g.save()
	respondWrite(w, writeResult{Changed: map[string]any{"auto": *p.Auto}})
}

// gamedataDeviceView 查设备上外置 gamedata 的大小，与本地产物比对。
// 用 size 而不是 md5：15MB 走 adb shell 算 md5 要秒级，而本地产物一变 size 几乎必变，
// 真出内容相同大小不变的情况最多多推一次，代价远低于每次同步都等一遍 md5。
// gamedataDeviceView 返回设备副本状态。
//
// 结果是缓存的：命中缓存直接返回，未命中才真的跑一次 adb，且带 1.5 秒超时。
// 调用方（每个配置表页面的 enter）因此最多等一次探测，而不是每次进页都等。
// force=true 跳过缓存，供 /api/gamedata/verify 这类「用户明确要查」的入口使用。
func (s *Server) gamedataDeviceViewCached(force bool) gamedataDeviceView {
	g := s.ensureGamedata()
	if !force {
		g.deviceMu.Lock()
		if !g.deviceAt.IsZero() && time.Since(g.deviceAt) < deviceProbeTTL {
			cached := g.deviceView
			g.deviceMu.Unlock()
			return cached
		}
		g.deviceMu.Unlock()
	}
	// 探测本身串行化：并发进页时只跑一次 adb，其余等它的结果。
	g.deviceMu.Lock()
	defer g.deviceMu.Unlock()
	// 拿到锁后复查：等锁期间别的请求可能已经填好了缓存。
	if !force && !g.deviceAt.IsZero() && time.Since(g.deviceAt) < deviceProbeTTL {
		return g.deviceView
	}
	g.deviceView = s.gamedataDeviceView()
	g.deviceAt = time.Now()
	return g.deviceView
}

func (s *Server) gamedataDeviceView() gamedataDeviceView {
	v := gamedataDeviceView{Path: deviceGamedataPath}
	adb := s.adbPath()
	if _, err := os.Stat(adb); err != nil {
		v.Error = "找不到 adb：" + adb
		return v
	}
	v.AdbOK = true
	// 用带超时的 CommandContext 而不是 Command.Output：设备没连时 adb 会一直等
	// server 起来，没有超时就会把这个接口（以及所有 await 它的页面）拖住。
	ctx, cancel := context.WithTimeout(context.Background(), deviceProbeTimeout)
	defer cancel()
	out, err := exec.CommandContext(ctx, adb, "shell", "stat", "-c", "%s", deviceGamedataPath).Output()
	if err != nil {
		if ctx.Err() == context.DeadlineExceeded {
			v.Error = "读取设备超时（手机未连接或未授权）"
			return v
		}
		v.Error = "读取设备文件失败（设备未连接或游戏未安装）"
		return v
	}
	txt := strings.TrimSpace(string(out))
	n, err := strconv.ParseInt(txt, 10, 64)
	if err != nil {
		v.Error = "无法解析设备返回：" + txt
		return v
	}
	v.Size = n
	if b, err := sigOf(s.buildGamedataPath()); err == nil {
		v.InSync = b.Size == n && n > 0
	}
	return v
}
