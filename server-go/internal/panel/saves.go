// 本文件负责存档与数值：列出 server/saves、原样读写 JSON、按游戏规则改资源。
//
// 存档是每次请求现读现写的（见 internal/game/store.go 的 save 方法），
// 所以这里改完下一次客户端轮询就生效，不需要重启服务端；
// 反过来，server/ 下的只读数据是进程内缓存的，那个必须重启。
package panel

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"

	"di7d/server/internal/jsonfile"
)

const (
	// survivorsGUID 是 Currency_Survivors；它与岛屿进度里的 survivors 是两本账，
	// 必须同改（见 internal/game/survivors.go 的文件头）。
	survivorsGUID  = "312e4b7c81f49b7458dfef84e9058b96"
	tutorialIsland = "5dd065cdce6f9fa469755238ff44af37"
	island1        = "32d076732bc8f2a4ea70fffb3bb9b936"
)

// saveNameRe 限定可操作的存档名，杜绝 "../" 之类的路径穿越。
var saveNameRe = regexp.MustCompile(`^[A-Za-z0-9_.-]+\.json$`)

// savesDir 返回唯一账号的存档目录。
//
// 服务端已固定单账号 1001（见 game/auth.go），存档目录恒为
// server/saves/accounts/1001/。AccountID 为空时退回落目录，兼容测试夹具。
func (s *Server) savesDir() string {
	root := filepath.Join(s.Root, "server", "saves")
	if s.AccountID == "" {
		return root
	}
	return filepath.Join(root, "accounts", s.AccountID)
}

func (s *Server) dataDir() string { return filepath.Join(s.Root, "server") }

// panelAccountID 是面板读写的固定账号目录名。
//
// 与 game.LocalAccountID 保持一致。写成常量而不是从服务端导入，是为了让面板
// 在服务端根本没跑（只看存档）时也能定位目录。
const panelAccountID = "1001"

// pickAccount 返回面板要展示的账号目录名。
//
// 单账号后不再需要"挑最近登录的那个"：目录恒为 1001。但仍要判断目录是否存在——
// 测试夹具与"只看数据表、没有存档"的场景用的是旧扁平布局（文件直接躺在
// server/saves/ 下），此时返回空串让 savesDir() 回落，否则面板会去一个
// 不存在的 accounts/1001/ 里读，表现为每个页面都 404。
func pickAccount(savesRoot string) string {
	if _, err := os.Stat(filepath.Join(savesRoot, "accounts", panelAccountID)); err != nil {
		return ""
	}
	return panelAccountID
}

type saveFile struct {
	Name string    `json:"name"`
	Size int64     `json:"size"`
	Mod  time.Time `json:"mod"`
	// Covered 是已经为该存档提供专用页签的名字，空表示只能在这里看原始 JSON。
	// 存档页默认只列未覆盖的文件：同一个值有两处入口，改错的那次总是难查。
	Covered string `json:"covered,omitempty"`
}

// saveCoveredBy 列出「已有专用页签」的存档。
//
// 只覆盖固定文件名；savegame_*.json 的结构由客户端定义、键名随版本变，
// 面板不提供表单，所以留在存档页。
var saveCoveredBy = map[string]string{
	"shop_bank.json":          "银行 / 资源总览",
	"upgrades.json":           "银行",
	"islands_progress.json":   "岛屿进度 / 岛屿任务",
	"boxes.json":              "箱子",
	"camp_items.json":         "营地",
	"achievements_state.json": "成就",
	"workers.json":            "资源总览",
	"current_island.json":     "概览 / 岛屿进度",
	"island_state.json":       "岛屿进度 · 教程岛阶段",
	"shop_daily.json":         "杂项 · 每日商店",
	"shop_purchases.json":     "杂项 · 礼包购买",
	"bonus_box.json":          "杂项 · 手提箱",
	"playername.json":         "杂项 · 玩家名",
	"hero_setup.json":         "杂项 · 出战配置",
	"box_state.json":          "杂项 · 教程箱引导",
	"camp_rewards.json":       "杂项 · 营地奖励",
	"friends.json":            "杂项 · 好友",
	"island_invites.json":     "杂项 · 岛屿邀请",
	"island_finished.json":    "杂项 · 教程岛通关",
	"islands_finished.json":   "杂项 · 已通关岛",
}

func (s *Server) handleSaveList(w http.ResponseWriter, r *http.Request) {
	entries, err := os.ReadDir(s.savesDir())
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "读取存档目录失败：%v", err)
		return
	}
	list := make([]saveFile, 0, len(entries))
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".json") {
			continue
		}
		info, err := e.Info()
		if err != nil {
			continue
		}
		list = append(list, saveFile{
			Name: e.Name(), Size: info.Size(), Mod: info.ModTime(),
			Covered: saveCoveredBy[e.Name()],
		})
	}
	sort.Slice(list, func(i, j int) bool { return list[i].Mod.After(list[j].Mod) })
	// 存档列表早先直接返回裸数组，是全站唯一不包一层的接口；统一成 {items}。
	respondData(w, http.StatusOK, saveListView{
		Items:    list,
		Accounts: s.AccountID,
	})
}

// saveListView 是存档页左侧列表的 data 形状。
type saveListView struct {
	Items []saveFile `json:"items"`
	// Accounts 是当前账号目录名；空表示旧的单账号布局（直接读 server/saves/）。
	Accounts string `json:"accounts"`
}

// tutorialLockedSaves 是面板禁止直接写的教程岛状态文件。
//
// 教程岛的进度是**阶段机驱动**的（见 game/tutorial_horde.go）：island_state.stage
// 一改，岛上该打哪一场尸群、该折算几个幸存者全都跟着变。用通用存档编辑器
// 手改这两个文件会造出「stage 说打 H03，但箱子和幸存者还是 stage 0 的值」
// 这类自相矛盾的存档，客户端表现为教程卡在某一环无法推进。
// 需要重置教程时走「清账号 + 清客户端凭据」，见 docs/客户端与工具/APK内嵌服务端.md §5.3。
var tutorialLockedSaves = map[string]string{
	"island_state.json":    "教程岛阶段由阶段机推进",
	"island_finished.json": "教程岛通关标记由 WinTutorial 写入",
}

func (s *Server) handleSaveRead(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("name")
	if !saveNameRe.MatchString(name) {
		writeErr(w, http.StatusBadRequest, "存档名不合法")
		return
	}
	raw, err := os.ReadFile(filepath.Join(s.savesDir(), name))
	if err != nil {
		writeErr(w, http.StatusNotFound, "读不到 %s：%v", name, err)
		return
	}
	var pretty bytes.Buffer
	if err := json.Indent(&pretty, raw, "", "  "); err != nil {
		pretty.Reset()
		pretty.Write(raw)
	}
	respondData(w, http.StatusOK, saveFileView{
		Name:    name,
		Content: pretty.String(),
		Size:    len(raw),
	})
}

// saveFileView 是单个存档的 data 形状。size 早先是字符串，
// 与其它接口的字节数口径不一致，这里改回数字。
type saveFileView struct {
	Name    string `json:"name"`
	Content string `json:"content"`
	Size    int    `json:"size"`
}

type saveWriteReq struct {
	Content string `json:"content"`
}

// handleSaveWrite 覆盖一个存档：先校验 JSON，再备份旧文件，最后原子写入。
//
// 写入沿用服务端的 jsonfile.WriteRaw（临时文件 + rename），
// 所以中途失败不会留下半个 JSON 让服务端读成空存档。
func (s *Server) handleSaveWrite(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("name")
	if !saveNameRe.MatchString(name) {
		writeErr(w, http.StatusBadRequest, "存档名不合法")
		return
	}
	if why, locked := tutorialLockedSaves[name]; locked {
		writeErr(w, http.StatusBadRequest, "%s：%s，面板不支持直接改", name, why)
		return
	}
	var req saveWriteReq
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, "请求体不是合法 JSON：%v", err)
		return
	}
	if !json.Valid([]byte(req.Content)) {
		writeErr(w, http.StatusBadRequest, "内容不是合法 JSON，未写入")
		return
	}
	var compact bytes.Buffer
	if err := json.Compact(&compact, []byte(req.Content)); err != nil {
		writeErr(w, http.StatusBadRequest, "压缩 JSON 失败：%v", err)
		return
	}

	path := filepath.Join(s.savesDir(), name)
	backup, _ := s.backupFile(path)
	if err := jsonfile.WriteRaw(path, compact.Bytes()); err != nil {
		writeErr(w, http.StatusInternalServerError, "写入失败：%v", err)
		return
	}
	respondWrite(w, writeResult{Changed: map[string]any{"name": name}, Backup: backup})
}

// backupFile 把原文件复制到 .tmp/panel-backup/ 并返回备份路径；原文件不存在时返回空。
func (s *Server) backupFile(path string) (string, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return "", nil // 新文件没有旧内容可备份
	}
	dir := filepath.Join(s.Root, ".tmp", "panel-backup")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", err
	}
	base := strings.TrimSuffix(filepath.Base(path), ".json")
	stamp := time.Now().Format("20060102-150405.000")
	dst := filepath.Join(dir, fmt.Sprintf("%s.%s.json", base, stamp))
	if err := os.WriteFile(dst, raw, 0o644); err != nil {
		return "", err
	}
	pruneBackups(dir, base, 30)
	return dst, nil
}

// pruneBackups 只留最近 keep 份：备份是给“改错了”兜底的，不是归档。
func pruneBackups(dir, prefix string, keep int) {
	matches, _ := filepath.Glob(filepath.Join(dir, prefix+".*.json"))
	if len(matches) <= keep {
		return
	}
	sort.Strings(matches) // 文件名里的时间戳可排序
	for _, m := range matches[:len(matches)-keep] {
		_ = os.Remove(m)
	}
}

// valueSnapshot 是面板“数值”页展示的资源。
type valueSnapshot struct {
	IslandID      string `json:"islandId"`
	IslandName    string `json:"islandName"`
	IslandIndex   int    `json:"islandIndex"`
	Tutorial      bool   `json:"tutorial"`
	Gems          int    `json:"gems"`
	Coins         int    `json:"coins"`
	Metal         int    `json:"metal"`
	Survivors     int    `json:"survivors"`
	SurvivorsPeak int    `json:"survivorsPeak"`
}

// currentIslandID 返回「当前岛」，必须与 game.Store.CurrentIsland() 完全同口径。
//
// 缺省值曾经写成 island1（Island_1），而服务端游戏逻辑在 current_island.json
// 缺失时回落到 TutorialIsland——两处默认值不一致，表现为：全新账号/刚重置存档时
// 面板把「死亡岛」标成「当前」，而玩家其实站在教程岛（存档里根本没有
// current_island.json，游戏端读的就是默认教程岛）。
//
// 「当前岛」是面板大量读写的锚点（配置表选中页、档案页、存档编辑、商店账本），
// 这里错一个默认值，上面每一页都会对着错误的岛显示数据。
func (s *Server) currentIslandID() string {
	m := jsonfile.ReadMap(filepath.Join(s.savesDir(), "current_island.json"))
	if id := str(m["configId"]); id != "" {
		return id
	}
	// 与服务端一致：缺省即教程岛（game.TutorialIsland 的取值）。
	return tutorialIsland
}

// islandMeta 返回岛屿的展示名与序号。展示名优先用本地化（Island_00 → 新希望），
// 数据表里只有 Island_1 这种配置名，直接显示会让人以为面板没做本地化。
func (s *Server) islandMeta(id string) (string, int) {
	defs := jsonfile.ReadMap(filepath.Join(s.dataDir(), "islands.json"))
	def := obj(defs[id])
	index := num(def["index"])
	return s.islandName(index, str(def["name"])), index
}

func (s *Server) handleValuesRead(w http.ResponseWriter, r *http.Request) {
	respondData(w, http.StatusOK, s.snapshot())
}

func (s *Server) snapshot() valueSnapshot {
	id := s.currentIslandID()
	name, index := s.islandMeta(id)
	bank := jsonfile.ReadMap(filepath.Join(s.savesDir(), "shop_bank.json"))
	progress := jsonfile.ReadMap(filepath.Join(s.savesDir(), "islands_progress.json"))
	ip := obj(progress[id])
	return valueSnapshot{
		IslandID:      id,
		IslandName:    name,
		IslandIndex:   index,
		Tutorial:      id == tutorialIsland,
		Gems:          num(bank["gems"]),
		Coins:         num(bank["coins"]),
		Metal:         num(ip["metal"]),
		Survivors:     num(ip["survivors"]),
		SurvivorsPeak: num(ip["survivorsPeak"]),
	}
}

// valuesPatch 用指针区分“没传这个字段”和“传了 0”。
type valuesPatch struct {
	Gems      *int `json:"gems"`
	Coins     *int `json:"coins"`
	Metal     *int `json:"metal"`
	Survivors *int `json:"survivors"`
}

// handleValuesWrite 只改当前岛的资源。
//
// 为什么不提供“改任意岛”：岛屿进度里 survivors 与 Currency_Survivors 库存
// 必须相等，跨岛改会立刻触发内部不一致（客户端顶部数字与营地头顶打架）。
func (s *Server) handleValuesWrite(w http.ResponseWriter, r *http.Request) {
	var patch valuesPatch
	if err := json.NewDecoder(r.Body).Decode(&patch); err != nil {
		writeErr(w, http.StatusBadRequest, "请求体不是合法 JSON：%v", err)
		return
	}
	for _, p := range []struct {
		name string
		v    *int
	}{{"gems", patch.Gems}, {"coins", patch.Coins}, {"metal", patch.Metal}, {"survivors", patch.Survivors}} {
		if p.v != nil && *p.v < 0 {
			writeErr(w, http.StatusBadRequest, "%s 不能为负数", p.name)
			return
		}
	}
	if patch.Survivors != nil && s.currentIslandID() == tutorialIsland {
		writeErr(w, http.StatusBadRequest, "教程岛的幸存者进度由 island_state.stage 折算，面板不支持直接改")
		return
	}

	id := s.currentIslandID()
	progressPath := filepath.Join(s.savesDir(), "islands_progress.json")
	bankPath := filepath.Join(s.savesDir(), "shop_bank.json")
	progress := jsonfile.ReadMap(progressPath)
	bank := jsonfile.ReadMap(bankPath)

	ip := obj(progress[id])
	if ip == nil {
		ip = map[string]any{}
		progress[id] = ip
	}
	if patch.Metal != nil {
		ip["metal"] = *patch.Metal
	}
	if patch.Survivors != nil {
		ip["survivors"] = *patch.Survivors
	}
	if patch.Gems != nil {
		bank["gems"] = *patch.Gems
	}
	if patch.Coins != nil {
		bank["coins"] = *patch.Coins
	}
	if patch.Survivors != nil {
		items := obj(bank["items"])
		if items == nil {
			items = map[string]any{}
		}
		item := obj(items[survivorsGUID])
		if item == nil {
			item = map[string]any{}
		}
		item["amount"] = *patch.Survivors
		items[survivorsGUID] = item
		bank["items"] = items
	}

	// 两份存档都要落盘，先备份再写；任何一步失败都如实返回，不假装成功。
	if _, err := s.backupFile(progressPath); err != nil {
		writeErr(w, http.StatusInternalServerError, "备份岛屿进度失败：%v", err)
		return
	}
	if _, err := s.backupFile(bankPath); err != nil {
		writeErr(w, http.StatusInternalServerError, "备份银行失败：%v", err)
		return
	}
	if err := jsonfile.Write(progressPath, progress); err != nil {
		writeErr(w, http.StatusInternalServerError, "写岛屿进度失败：%v", err)
		return
	}
	if err := jsonfile.Write(bankPath, bank); err != nil {
		writeErr(w, http.StatusInternalServerError, "岛屿进度已写入，但银行写入失败：%v", err)
		return
	}
	// 写接口回整份新快照：资源页保存后直接拿它重渲染，不必再 GET 一次。
	changed := map[string]any{}
	if patch.Gems != nil {
		changed["gems"] = *patch.Gems
	}
	if patch.Coins != nil {
		changed["coins"] = *patch.Coins
	}
	if patch.Metal != nil {
		changed["metal"] = *patch.Metal
	}
	if patch.Survivors != nil {
		changed["survivors"] = *patch.Survivors
	}
	respondWrite(w, writeResult{Changed: changed, Data: s.snapshot()})
}

// obj / num / str 是面板侧的取值小工具，容忍存档里的类型不齐。
func obj(v any) map[string]any {
	if m, ok := v.(map[string]any); ok {
		return m
	}
	return nil
}

func arr(v any) []any {
	if a, ok := v.([]any); ok {
		return a
	}
	return nil
}

func num(v any) int {
	switch t := v.(type) {
	case float64:
		return int(t)
	case int:
		return t
	case json.Number:
		n, _ := t.Int64()
		return int(n)
	}
	return 0
}

func str(v any) string {
	if s, ok := v.(string); ok {
		return s
	}
	return ""
}
