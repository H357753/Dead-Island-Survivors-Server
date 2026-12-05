// 本文件是面板的箱子、营地、成就接口。
//
// 三个都是"读整份存档 + 定点改一个数组元素"，所以写入仍然走
// gamedata.Update，避免把 instances 之外的字段冲掉。
package panel

import (
	"encoding/json"
	"net/http"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"di7d/server/internal/game"
	"di7d/server/internal/gamedata"
	"di7d/server/internal/jsonfile"
)

func (s *Server) handleAchievements(w http.ResponseWriter, r *http.Request) {
	if s.Game == nil {
		writeErr(w, http.StatusServiceUnavailable, "游戏数据未加载")
		return
	}
	respondData(w, http.StatusOK, achievementView{Items: s.Game.Achievements()})
}

// achievementView 是成就页的 data 形状。
type achievementView struct {
	Items []game.AchievementView `json:"items"`
}

type achievementPatch struct {
	ConfigID string `json:"configId"`
	Tracker  int    `json:"tracker"`
}

func (s *Server) handleAchievementWrite(w http.ResponseWriter, r *http.Request) {
	if s.Game == nil {
		writeErr(w, http.StatusServiceUnavailable, "游戏数据未加载")
		return
	}
	var p achievementPatch
	if err := json.NewDecoder(r.Body).Decode(&p); err != nil {
		writeErr(w, http.StatusBadRequest, "请求体不是合法 JSON：%v", err)
		return
	}
	if p.Tracker < 0 {
		writeErr(w, http.StatusBadRequest, "进度不能为负数")
		return
	}
	known := false
	for _, a := range s.Game.Achievements() {
		if a.ConfigID == p.ConfigID {
			known = true
			break
		}
	}
	if !known {
		writeErr(w, http.StatusBadRequest, "未知成就 %q", p.ConfigID)
		return
	}

	path := filepath.Join(s.savesDir(), "achievements_state.json")
	state := jsonfile.ReadMap(path)
	entry := obj(state[p.ConfigID])
	if entry == nil {
		entry = map[string]any{}
	}
	entry["tracker"] = p.Tracker
	// fulfilled 由服务端按 tracker 重算；面板不预设，让它下次请求时自然推进，
	// 否则会出现"显示可领但点不动"的状态。
	state[p.ConfigID] = entry
	backup, err := s.backupFile(path)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "备份失败：%v", err)
		return
	}
	if err := jsonfile.Write(path, state); err != nil {
		writeErr(w, http.StatusInternalServerError, "写入失败：%v", err)
		return
	}
	respondWrite(w, writeResult{
		Changed: map[string]any{"configId": p.ConfigID, "tracker": p.Tracker},
		Backup:  backup,
		Data:    achievementView{Items: s.Game.Achievements()},
	})
}

// boxSnapshot 是箱子页一次读取的全部数据。
//
// slots 必须由服务端给：客户端按 boxSlots 把箱子排进手提箱栏位，
// 前端自己排序会与服务端错位，「槽位 2」显示的就不是同一个箱子。
type boxSnapshot struct {
	Items []game.BoxInstanceView `json:"items"`
	// Slots 是 4 个格子的实例 id，长度恒为 Capacity；空字符串表示这一格空着。
	// 用固定长度而不是紧凑列表：箱子删掉后要能留出空位，紧凑列表会让后面的
	// 箱子自动前移，面板上「删了第 2 格」看起来却像「第 2 格换了个箱子」。
	Slots []string `json:"slots"`
	// Capacity 是手提箱栏位数（原版 4 格）；Workers 是同时开箱上限（工人数）；
	// Opening 是正在开箱的数量。栏位与工人是两个维度，不能合并。
	Capacity int `json:"capacity"`
	Workers  int `json:"workers"`
	Opening  int `json:"opening"`
	// Catalog 只含正常游戏里会进栏位的箱子，见 boxSlotCatalog。
	Catalog []boxCatalogItem `json:"catalog"`
	// SlotUsed 是已占用的格子数。前端不能拿 Slots 的长度去数——它是固定 4 格，
	// 数长度会永远得到 4，导致「栏位已满」的提示永远成立。
	SlotUsed int `json:"slotUsed"`
	// Categories 是箱子来源分类表（内置 + 自定义），宝箱页下拉按它分组。
	Categories []boxSourceCategory `json:"categories"`
}

// boxCatalogItem 是「添加手提箱」下拉里的一项。
//
// PriceGems 与 Level 按当前岛定档后的口径给，与商店页显示的箱子价同源；
// 面板改档位时以它当默认值，不在这里另算一遍夹取规则。
// Source 标出本服务端的发放入口：没有入口的箱子正常游戏里拿不到，
// 只能从面板发，不标出来会让人以为游戏里漏刷了。
type boxCatalogItem struct {
	ConfigID    string  `json:"configId"`
	Name        string  `json:"name"`
	Zh          string  `json:"zh"`
	SourceKey   string  `json:"sourceKey"` // 当前分类 key（覆盖后）
	Source      string  `json:"source"`    // 当前分类显示名
	Slot        bool    `json:"slot"`      // 是否进手提箱栏位（Instant 型发放后客户端自动打开）
	HoursToOpen float64 `json:"hoursToOpen"`
	Slots       int     `json:"slots"`
	PriceGems   int     `json:"priceGems"`
	Level       int     `json:"level"`
}

// shopBoxNames 返回商店发货清单里出现过的箱子配置名。
//
// 商店 offer/product 的 grant.Box 就是箱子配置名（GachaBox_*），它决定
// 「商店购买」这一自动分类；不能按名字前缀猜（礼包附带的箱子也叫 Shop_*）。
func (s *Server) shopBoxNames() map[string]bool {
	out := map[string]bool{}
	if s.Game == nil || s.Game.Data.Shop == nil {
		return out
	}
	for _, it := range s.Game.Data.Shop.Offers {
		for _, g := range it.Grants {
			if g.Box != "" {
				out[g.Box] = true // box 字段是箱子配置 id
			}
			if g.From != "" {
				out[g.From] = true // _from 是箱子配置名，双保险
			}
		}
	}
	for _, it := range s.Game.Data.Shop.Products {
		for _, g := range it.Grants {
			if g.Box != "" {
				out[g.Box] = true
			}
			if g.From != "" {
				out[g.From] = true
			}
		}
	}
	return out
}

// boxSlotCatalog 返回「会进手提箱栏位」的箱子配置 id 集合。
//
// 判据来自客户端：BoxItemConfig.OpeningType 分两种，
// PlayerProfile.GachaBoxItems 只取 openType == Slot(0) 的箱子进那 4 个格子，
// openType == Instant(1) 的进 InstantOpeningGachaBoxItems，进游戏就被自动打开
// （重启客户端即结算）。把 Instant 的箱子列进「加入栏位」，只会生成一个
// 永远挂不上格子的实例——用户看到的「加了却没进栏位、重启后自动开」就是它。
//
// 不用「箱子名」或「来源表」猜：同一批 Shop_* 箱子 openType 全是 Instant，
// 而 BoxCycle_* / 教程箱是 Slot，只能按这个字段分。
func (s *Server) boxSlotCatalog() map[string]bool {
	allowed := map[string]bool{}
	if s.Game == nil || s.Game.Data.Boxes == nil {
		return allowed
	}
	for configID, def := range s.Game.Data.Boxes.Boxes {
		if def != nil && def.OpenType == openingTypeSlot {
			allowed[configID] = true
		}
	}
	return allowed
}

// openingTypeSlot 是 BoxItemConfig.OpeningType.Slot 的数值（枚举从 0 起）。
const openingTypeSlot = 0

// boxCatalog 列出全部箱子族（按「箱子来源归类」的分类标注），给宝箱页「加入手提箱」用。
//
// 这里不再只保留 openType=Slot 的箱子：僵尸手提箱、商店箱等 Instant 型也要能在
// 下拉里按归类找到（它们的实例发放后由客户端进游戏时自动打开，不进那 4 个格子，
// 前端用 slot 标出来并在提示里说明）。是否进栏位只影响提示，不影响发放。
//
// 顺序由 boxOrderRanker 统一给出，与「宝箱分类」看板、④宝箱参数一致。
func (s *Server) boxCatalog() []boxCatalogItem {
	allowed := s.boxSlotCatalog()
	state := s.boxSources()
	cats := map[string]boxSourceCategory{}
	for _, c := range state.Categories {
		cats[c.Key] = c
	}
	out := []boxCatalogItem{}
	for configID, def := range s.Game.Data.Boxes.Boxes {
		if def == nil {
			continue
		}
		// 分类覆盖只影响网页展示：autoKey 是自动判定，group 是覆盖后的当前分类。
		autoKey := s.autoBoxCategory(configID, def.Name, def.OpenType)
		group := autoKey
		if ov := state.Assignments[configID]; ov != "" {
			group = ov
		}
		// 分类可能已被删除（用户删了某列）：此时退回显示原始 key，不让整条箱子消失。
		label := group
		if cat, ok := cats[group]; ok {
			label = cat.Label
		}
		item := boxCatalogItem{
			ConfigID:    configID,
			Name:        def.Name,
			Zh:          s.itemName(configID, def.Name),
			SourceKey:   group,
			Source:      label,
			Slot:        allowed[configID],
			HoursToOpen: def.HoursToOpen,
			Slots:       def.Slots,
		}
		if meta, ok := s.Game.BoxMetaOf(configID); ok {
			item.Level = meta.Level
			item.PriceGems = meta.PriceGems
		}
		out = append(out, item)
	}
	// 顺序与「宝箱分类」看板、④宝箱参数同一套（boxOrderRanker）：
	// 分类顺序 → 分类内 boxOrder → 中文名兜底。
	// 这里曾经只按中文名排，于是拖过顺序后「加入手提箱」下拉与看板给出两种顺序。
	ranker := newBoxOrderRanker(state)
	sort.Slice(out, func(i, j int) bool {
		return ranker.less(out[i].SourceKey, out[i].ConfigID, out[i].Zh,
			out[j].SourceKey, out[j].ConfigID, out[j].Zh)
	})
	return out
}

func (s *Server) boxSnapshot() boxSnapshot {
	capacity := s.Game.BoxSlotCapacity()
	view := s.Game.BoxSlotView()
	// 固定长度输出：空位写成空字符串，前端据此画「空闲槽位」并可点击添加。
	slots := make([]string, capacity)
	used := 0
	for i := 0; i < capacity && i < len(view); i++ {
		if view[i] != nil {
			slots[i] = view[i].ItemID
			used += 1
		}
	}
	return boxSnapshot{
		Items:      s.boxViews(),
		Slots:      slots,
		Capacity:   capacity,
		Workers:    s.Game.BoxWorkerCount(),
		Opening:    len(s.Game.BoxOpeningItemIDs()),
		Catalog:    s.boxCatalog(),
		Categories: s.boxSources().Categories,
		SlotUsed:   used,
	}
}

// boxSlotFree 返回栏位还空几个：栏位只被「未领走的箱子」占用。
func (s *Server) boxSlotFree() (free, capacity int) {
	capacity = s.Game.BoxSlotCapacity()
	free = capacity - len(s.Game.BoxSlotItemIDs())
	if free < 0 {
		free = 0
	}
	return free, capacity
}

// boxWorkerFree 返回空闲工人数：只有「已开始且未开完」的箱子占工人。
func (s *Server) boxWorkerFree() (free, workers int) {
	workers = s.Game.BoxWorkerCount()
	free = workers - len(s.Game.BoxOpeningItemIDs())
	if free < 0 {
		free = 0
	}
	return free, workers
}

func (s *Server) handleBoxes(w http.ResponseWriter, r *http.Request) {
	if s.Game == nil {
		writeErr(w, http.StatusServiceUnavailable, "游戏数据未加载")
		return
	}
	respondData(w, http.StatusOK, s.boxSnapshot())
}

// boxGrantReq 是「添加手提箱」的请求体。level 省略时按当前岛定档。
//
// start 与 open 互斥：前者进栏位开始计时（要等），后者当场结算，
// 同时为真说明调用方没想清楚，直接拒绝而不是二选一猜意图。
type boxGrantReq struct {
	ConfigID string `json:"configId"`
	Level    *int   `json:"level"`
	// Slot 是指定放进第几格（0 起）。nil 表示"放进第一个空格"。
	// 面板点击空槽位添加时必须给具体格号，否则箱子会挤到最前面的空位，
	// 与用户点的位置不一致。
	Slot  *int `json:"slot"`
	Start bool `json:"start"`
	Open  bool `json:"open"`
}

// handleBoxGrant 发放一个箱子实例，可选进栏位开始计时或当场结算。
//
// 复用 Store 的 addBox/StartBox/FinishBox，而不是面板自己拼 boxes.json：
// 开箱结算要过 rollBoxRewards（按岛卡池过滤）与 grantRewards（货币落点各不相同），
// 面板重写一遍必然与客户端开出不同的结果。
func (s *Server) handleBoxGrant(w http.ResponseWriter, r *http.Request) {
	if s.Game == nil {
		writeErr(w, http.StatusServiceUnavailable, "游戏数据未加载")
		return
	}
	var p boxGrantReq
	if err := json.NewDecoder(r.Body).Decode(&p); err != nil {
		writeErr(w, http.StatusBadRequest, "请求体不是合法 JSON：%v", err)
		return
	}
	if p.ConfigID == "" {
		writeErr(w, http.StatusBadRequest, "缺少箱子配置 id")
		return
	}
	if p.Start && p.Open {
		writeErr(w, http.StatusBadRequest, "start 与 open 互斥：进栏位计时就别当场结算")
		return
	}
	level := 0
	if p.Level != nil {
		if *p.Level < 0 || *p.Level > 12 {
			writeErr(w, http.StatusBadRequest, "档位需要在 0~12 之间")
			return
		}
		level = *p.Level
	}
	// 栏位与工人各拦一道：栏位满 = 4 个格子都有箱子没领走；
	// 工人满 = 在开的箱子已经占满工人，只有 start 才需要工人。
	if free, capacity := s.boxSlotFree(); free == 0 {
		writeErr(w, http.StatusConflict, "手提箱栏位已满（%d 个格子都有箱子）", capacity)
		return
	}
	// 指定格号时先验格子确实是空的：抢一个已有箱子的格子会让原来那个箱子
	// 在存档里"消失"（它还在，但没有格子可显示）。
	if p.Slot != nil {
		capacity := s.Game.BoxSlotCapacity()
		if *p.Slot < 0 || *p.Slot >= capacity {
			writeErr(w, http.StatusBadRequest, "格号需要在 0~%d 之间", capacity-1)
			return
		}
		view := s.Game.BoxSlotView()
		if *p.Slot < len(view) && view[*p.Slot] != nil {
			writeErr(w, http.StatusConflict, "第 %d 格已经有箱子了", *p.Slot+1)
			return
		}
	}
	if p.Start {
		if free, workers := s.boxWorkerFree(); free == 0 {
			writeErr(w, http.StatusConflict, "没有空闲工人：%d 个工人都在开箱", workers)
			return
		}
	}
	itemID, ok := s.Game.GrantBox(p.ConfigID, level)
	if !ok {
		writeErr(w, http.StatusNotFound, "未知箱子配置 %q", p.ConfigID)
		return
	}
	// 指定了格号就把实例钉在该格：GrantBox 只负责追加实例，
	// 槽位归属由这里补写，否则面板点的空位和实际落点会对不上。
	if p.Slot != nil {
		if err := s.Game.SetBoxSlot(itemID, *p.Slot); err != nil {
			writeErr(w, http.StatusInternalServerError, "箱子已发放，但写入格号失败：%v", err)
			return
		}
	}
	resp := boxWriteResult{boxSnapshot: s.boxSnapshot(), ItemID: itemID}
	if p.Start {
		s.Game.StartBox(itemID)
		resp.boxSnapshot = s.boxSnapshot()
	}
	if p.Open {
		// 与客户端开箱同序：先 StartBox 写 startedAt，再 FinishBox 结算。
		// FinishBox 不校验时长，两步之间不需要等待倒计时。
		s.Game.StartBox(itemID)
		if result := s.Game.FinishBox(itemID, true); result != nil {
			resp.Reward = result["itemRewardResponse"]
		}
		resp.boxSnapshot = s.boxSnapshot()
	}
	respondData(w, http.StatusOK, resp)
}

// boxDeleteReq 是删除箱子的请求体。
type boxDeleteReq struct {
	ItemID string `json:"itemId"`
}

// handleBoxDelete 删除一个还没领走的箱子实例。
//
// 只删实例本身，不碰其它存档：箱子奖励由客户端结算，删掉未开的箱子等于放弃它，
// 不会产生任何补偿（与游戏里把箱子丢掉同义）。开箱计时中的箱子由 game 层拒绝。
func (s *Server) handleBoxDelete(w http.ResponseWriter, r *http.Request) {
	if s.Game == nil {
		writeErr(w, http.StatusServiceUnavailable, "游戏数据未加载")
		return
	}
	var p boxDeleteReq
	if err := json.NewDecoder(r.Body).Decode(&p); err != nil {
		writeErr(w, http.StatusBadRequest, "请求体不是合法 JSON：%v", err)
		return
	}
	itemID := strings.TrimSpace(p.ItemID)
	if itemID == "" {
		writeErr(w, http.StatusBadRequest, "缺少箱子实例 id")
		return
	}
	if err := s.Game.DeleteBox(itemID); err != nil {
		writeErr(w, http.StatusConflict, "%v", err)
		return
	}
	respondData(w, http.StatusOK, boxWriteResult{boxSnapshot: s.boxSnapshot()})
}

// boxWriteResult 是箱子写接口的响应：整份快照 + 本次动到的实例（可选）。
// 快照字段与 GET /api/boxes 同名，前端写完整页重渲染，不必自己拼半份状态。
type boxWriteResult struct {
	boxSnapshot
	ItemID string `json:"itemId,omitempty"`
	Reward any    `json:"reward,omitempty"`
}

type boxPatch struct {
	ItemID      string `json:"itemId"`
	Level       *int   `json:"level"`
	IslandIndex *int   `json:"islandIndex"`
	Start       bool   `json:"start"`
	FinishNow   bool   `json:"finishNow"`
}

func (s *Server) handleBoxWrite(w http.ResponseWriter, r *http.Request) {
	if s.Game == nil {
		writeErr(w, http.StatusServiceUnavailable, "游戏数据未加载")
		return
	}
	var p boxPatch
	if err := json.NewDecoder(r.Body).Decode(&p); err != nil {
		writeErr(w, http.StatusBadRequest, "请求体不是合法 JSON：%v", err)
		return
	}
	storePath := filepath.Join(s.savesDir(), "boxes.json")
	store := jsonfile.ReadMap(storePath)
	list := arr(store["instances"])
	idx := -1
	for i, v := range list {
		if str(obj(v)["itemId"]) == p.ItemID {
			idx = i
			break
		}
	}
	if idx < 0 {
		writeErr(w, http.StatusNotFound, "找不到箱子实例 %q", p.ItemID)
		return
	}

	entry := obj(list[idx])
	// 进栏位先校验再写：StartBox 会重写整份 boxes.json，
	// 放在 level/islandIndex 之后一旦被拒，前面两个字段已经落盘了。
	if p.Start {
		if entry["done"] == true {
			writeErr(w, http.StatusConflict, "这箱已经开完，不能再放进栏位")
			return
		}
		if int64(num(entry["startedAt"])) > 0 {
			writeErr(w, http.StatusConflict, "这箱已经在开箱中")
			return
		}
		if free, workers := s.boxWorkerFree(); free == 0 {
			writeErr(w, http.StatusConflict, "没有空闲工人：%d 个工人都在开箱", workers)
			return
		}
		s.Game.StartBox(p.ItemID)
	}

	set := func(field string, value any) error {
		path := []string{"instances", strconv.Itoa(idx), field}
		return gamedata.Update(s.savesDir(), "boxes.json", path, value)
	}
	changed := map[string]any{"itemId": p.ItemID}
	if p.Level != nil {
		if *p.Level < 0 || *p.Level > 12 {
			writeErr(w, http.StatusBadRequest, "档位需要在 0~12 之间")
			return
		}
		if err := set("level", *p.Level); err != nil {
			writeErr(w, http.StatusInternalServerError, "写档位失败：%v", err)
			return
		}
		changed["level"] = *p.Level
	}
	if p.IslandIndex != nil {
		if *p.IslandIndex < 0 || *p.IslandIndex > 12 {
			writeErr(w, http.StatusBadRequest, "岛序需要在 0~12 之间")
			return
		}
		if err := set("islandIndex", *p.IslandIndex); err != nil {
			writeErr(w, http.StatusInternalServerError, "写岛序失败：%v", err)
			return
		}
		changed["islandIndex"] = *p.IslandIndex
	}
	if p.FinishNow {
		// 服务端 FinishBox 不校验时长，客户端按 startedAt + hoursToOpen 倒计时；
		// 把开始时间拨到"耗时已过"，客户端下一次刷新就会显示可开。
		boxes := s.Game.BoxInstances()
		var hours float64
		for _, b := range boxes {
			if b.ItemID == p.ItemID {
				hours = b.HoursToOpen
				break
			}
		}
		if hours <= 0 {
			hours = 1
		}
		past := time.Now().Add(-time.Duration(hours*float64(time.Hour)) - time.Minute).UnixMilli()
		if err := set("startedAt", past); err != nil {
			writeErr(w, http.StatusInternalServerError, "写开始时间失败：%v", err)
			return
		}
		changed["finishNow"] = true
	}
	if p.Start {
		changed["started"] = true
	}
	// 写接口统一回整份新快照：前端拿它直接重渲染，不必再 GET 一次。
	respondWrite(w, writeResult{Changed: changed, Data: boxWriteResult{boxSnapshot: s.boxSnapshot()}})
}

func (s *Server) handleCamps(w http.ResponseWriter, r *http.Request) {
	if s.Game == nil {
		writeErr(w, http.StatusServiceUnavailable, "游戏数据未加载")
		return
	}
	respondData(w, http.StatusOK, campView{
		Camps:   s.campViews(),
		Workers: s.Game.WorkerCount(),
	})
}

// campView 是营地页的 data 形状。工人数同时出现在资源页，
// 两处读同一个来源，避免「营地页显示 3 个、资源页显示 4 个」。
type campView struct {
	Camps   any `json:"camps"`
	Workers int `json:"workers"`
}

type workerPatch struct {
	Count int `json:"count"`
}

func (s *Server) handleWorkerWrite(w http.ResponseWriter, r *http.Request) {
	if s.Game == nil {
		writeErr(w, http.StatusServiceUnavailable, "游戏数据未加载")
		return
	}
	var p workerPatch
	if err := json.NewDecoder(r.Body).Decode(&p); err != nil {
		writeErr(w, http.StatusBadRequest, "请求体不是合法 JSON：%v", err)
		return
	}
	if p.Count < 0 || p.Count > 99 {
		writeErr(w, http.StatusBadRequest, "工人数量需要在 0~99 之间")
		return
	}
	path := filepath.Join(s.savesDir(), "workers.json")
	backup, err := s.backupFile(path)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "备份失败：%v", err)
		return
	}
	if err := jsonfile.Write(path, map[string]any{"count": p.Count}); err != nil {
		writeErr(w, http.StatusInternalServerError, "写入失败：%v", err)
		return
	}
	respondWrite(w, writeResult{
		Changed: map[string]any{"workers": p.Count},
		Backup:  backup,
	})
}
