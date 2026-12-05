// 本文件是成就、箱子、营地三个玩法环节的读视图。
//
// 与 progress.go 一样只读：面板展示的是存档此刻的样子，写入由 panel 层
// 走定点更新，避免整档重编码。
package game

import (
	"sort"

	"di7d/server/internal/gamedata"
)

// AchievementView 是一条成就的进度。
type AchievementView struct {
	ConfigID      string `json:"configId"`
	Name          string `json:"name"`
	Title         string `json:"title"`
	Tracker       int    `json:"tracker"`
	Fulfilled     int    `json:"fulfilled"`
	Collected     int    `json:"collected"`
	Thresholds    []int  `json:"thresholds"`
	NextThreshold int    `json:"nextThreshold"`
	MaxThreshold  int    `json:"maxThreshold"`
	Done          bool   `json:"done"`
}

// achievementTitles 是成就的中文说明。
//
// 数据表里只有英文标识，客户端文案走本地化资源；面板要给人看，
// 所以在这里维护一份对照。新增成就时这里会缺一条，Title 回落成标识。
var achievementTitles = map[string]string{
	"Achievement_FinishIslands":           "通关岛屿数",
	"Achievement_KillConsumableArms":      "消耗型武器击杀",
	"Achievement_KillConsumableGrenadier": "手雷击杀",
	"Achievement_KillHeavyWeapon":         "重型武器击杀",
	"Achievement_KillHoles":               "把丧尸踹进洞里",
	"Achievement_KillStomp":               "踩踏击杀",
	"Achievement_KillTraps":               "陷阱击杀",
	"Achievement_KillsBladeWeapon":        "刀刃武器击杀",
	"Achievement_KillsBluntWeapon":        "钝器击杀",
	"Achievement_PerfectCampDefense":      "完美营地防守",
	"Achievement_PerfectCollectSupply":    "完美收集补给",
	"Achievement_RescueSurvivors":         "营救幸存者",
	"Achievement_Scaregull":               "驱赶海鸥",
	"Achievement_UseConsumableStrategic":  "使用战略消耗品",
}

// Achievements 返回全部成就的进度。
//
// 进度只认 achievements_state.json：achievements.json 是旧引擎的发放记录，
// 服务端已经不写了（见 profile_inventory.go 的说明）。
func (s *Store) Achievements() []AchievementView {
	state := s.save("achievements_state.json")
	out := make([]AchievementView, 0, len(s.Data.Achievements))
	for _, def := range s.Data.Achievements {
		st := obj(state[def.ConfigID])
		tracker := num(st["tracker"])
		v := AchievementView{
			ConfigID:   def.ConfigID,
			Name:       def.Name,
			Title:      achievementTitles[def.Name],
			Tracker:    tracker,
			Fulfilled:  num(st["fulfilled"]),
			Collected:  num(st["collected"]),
			Thresholds: make([]int, 0, len(def.Tiers)),
		}
		if v.Title == "" {
			v.Title = def.Name
		}
		for _, t := range def.Tiers {
			v.Thresholds = append(v.Thresholds, t.Threshold)
			if t.Threshold > v.MaxThreshold {
				v.MaxThreshold = t.Threshold
			}
		}
		for _, th := range v.Thresholds {
			if tracker < th {
				v.NextThreshold = th
				break
			}
		}
		v.Done = v.MaxThreshold > 0 && tracker >= v.MaxThreshold
		out = append(out, v)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Title < out[j].Title })
	return out
}

// BoxInstanceView 是一个箱子实例（已购买、可能在开或已完成）。
type BoxInstanceView struct {
	ItemID      string  `json:"itemId"`
	ConfigID    string  `json:"configId"`
	Name        string  `json:"name"`
	Level       int     `json:"level"`
	IslandIndex int     `json:"islandIndex"`
	IslandName  string  `json:"islandName"`
	Done        bool    `json:"done"`
	StartedAt   int64   `json:"startedAt"`
	ReadyAt     int64   `json:"readyAt"`
	HoursToOpen float64 `json:"hoursToOpen"`
}

// BoxInstances 返回 boxes.json 里的箱子实例。
//
// 完成时间由"开始时间 + 箱子耗时"算出来：服务端 FinishBox 不校验时长，
// 客户端自己按这个倒计时；面板把 startedAt 往前拨就能让它立刻可开。
func (s *Store) BoxInstances() []BoxInstanceView {
	store := s.save("boxes.json")
	out := []BoxInstanceView{}
	for _, raw := range arr(store["instances"]) {
		e := obj(raw)
		cfg := str(e["configId"])
		item := BoxInstanceView{
			ItemID:      str(e["itemId"]),
			ConfigID:    cfg,
			Level:       num(e["level"]),
			IslandIndex: num(e["islandIndex"]),
			Done:        e["done"] == true,
			StartedAt:   int64(num(e["startedAt"])),
		}
		if b := s.boxDef(cfg); b != nil {
			item.Name = b.Name
			item.HoursToOpen = b.HoursToOpen
		}
		if item.Name == "" {
			item.Name = shortID(cfg)
		}
		if def := s.IslandDefByIndex(item.IslandIndex); def != nil {
			item.IslandName = def.Name
		}
		if item.StartedAt > 0 && item.HoursToOpen > 0 {
			item.ReadyAt = item.StartedAt + int64(item.HoursToOpen*3600*1000)
		}
		out = append(out, item)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Done != out[j].Done {
			return !out[i].Done
		}
		return out[i].StartedAt > out[j].StartedAt
	})
	return out
}

// BoxSlotCapacity 是手提箱栏位数：客户端「你的手提箱」界面固定 4 个格子。
//
// 栏位只负责存放箱子（未开始 / 开箱中 / 可开），和「能同时开几个」的工人数是
// 两个维度：栏位满 = 4 个箱子都还没领走，工人满 = 在开的箱子已经占满了工人。
// 混成一个数会导出发了却挂不上、或明明有空位却不让放。
func (s *Store) BoxSlotCapacity() int { return boxSlotCapacity }

// boxSlotCapacity 是原版手提箱界面的格子数，见 docs/运维/控制面板.md 箱子页。
const boxSlotCapacity = 4

// BoxWorkerCount 返回可用工人数（= 同时开箱上限），至少 1。
func (s *Store) BoxWorkerCount() int {
	if n := num(s.save("workers.json")["count"]); n > 1 {
		return n
	}
	return 1
}

// BoxSlotItemIDs 返回栏位里的箱子 itemId（未开完的都算，含还没开始计时）。
//
// 只收 openType=Slot 的箱子：客户端 PlayerProfile.GachaBoxItems 就是这么过滤的，
// Instant 型的实例留在 boxes.json 里但从不显示在 4 个格子中（进游戏即自动打开），
// 算进来会让面板多出客户端根本不存在的格子。
//
// 槽位本身用 BoxSlotView 给出（要留空位），这里只返回"按槽位排好的 itemId 列表"，
// 给需要紧凑列表的老调用方用。
func (s *Store) BoxSlotItemIDs() []string {
	slots := s.BoxSlotView()
	out := make([]string, 0, len(slots))
	for _, it := range slots {
		if it != nil {
			out = append(out, it.ItemID)
		}
	}
	return out
}

// BoxSlot 是手提箱栏位的第 N 格：ItemID 为空表示这一格是空的。
type BoxSlot struct {
	ItemID string
}

// BoxSlotView 返回 4 个格子，按实例上的 slot 字段定位，空位用 nil 占位。
//
// 为什么需要显式 slot：客户端按 boxes.json 的数组顺序紧排格子，删掉中间一个箱子，
// 后面的会自动前移补位——面板上删的是"第 2 格"，游戏里看到的却是"第 2 格换了个箱子"。
// 存 slot 之后删除不会挪动其它箱子的位置。
//
// 没有 slot 字段的旧实例按出现顺序临时占位，并且**把占到的格号写回存档**
// （见 adoptLegacySlots）。只在内存里补位是不够的：删掉中间那格之后，
// 下次读取时剩下的实例又会按新的数组顺序重新补位，位置依旧会漂移。
func (s *Store) BoxSlotView() []*BoxSlot {
	slots := s.assignBoxSlots()
	return slots
}

// assignBoxSlots 计算 4 格归属；有旧实例缺 slot 时先把格号落到存档上再返回。
func (s *Store) assignBoxSlots() []*BoxSlot {
	type occupant struct {
		itemID string
		slot   int // -1 表示没有 slot 字段
		raw    map[string]any
	}
	slots := make([]*BoxSlot, boxSlotCapacity)
	var list []occupant
	missing := false
	// store 只读一次：下面要把补出来的 slot 写回同一份数据。
	// 如果这里和写回处各调一次 s.save()，两次拿到的是两个不同的 map，
	// 改动会落在没人写盘的那份上（表现为「读一次有 slot、再读一次又没了」）。
	store := s.save("boxes.json")
	for _, raw := range arr(store["instances"]) {
		e := obj(raw)
		if e["done"] == true {
			continue
		}
		if b := s.boxDef(str(e["configId"])); b != nil && b.OpenType != 0 {
			continue
		}
		id := str(e["itemId"])
		if id == "" {
			continue
		}
		slot := -1
		// slot 缺失或不是合法格号时按 -1 处理，交给下面的补位逻辑。
		if v, ok := e["slot"]; ok {
			n := num(v)
			if n >= 0 && n < boxSlotCapacity {
				slot = n
			}
		}
		if slot < 0 {
			missing = true
		}
		list = append(list, occupant{itemID: id, slot: slot, raw: e})
	}
	// 先坐实有 slot 的，再给没有 slot 的补最小空位：顺序反过来会让旧实例
	// 抢走用户刚指定的格子。
	for _, o := range list {
		if o.slot >= 0 && slots[o.slot] == nil {
			slots[o.slot] = &BoxSlot{ItemID: o.itemID}
		}
	}
	for _, o := range list {
		if o.slot >= 0 {
			continue
		}
		for i := 0; i < boxSlotCapacity; i++ {
			if slots[i] == nil {
				slots[i] = &BoxSlot{ItemID: o.itemID}
				o.raw["slot"] = i
				break
			}
		}
	}
	// 把补出来的格号写回存档：只补内存的话，删掉中间一格后剩下的实例
	// 会按新的数组顺序重新补位，位置照样漂移（这正是"删了第 2 格、第 3 格跑上来"的成因）。
	if missing {
		_ = s.writeSave("boxes.json", store)
	}
	return slots
}

// BoxOpeningItemIDs 返回正在开箱的 itemId，顺序即客户端工人槽位的挂载顺序。
//
// 只有「已开始且未开完」的箱子占工人；栏位里的未开始箱子不占，
// workerList 与面板的「同时开箱」提示都只能读这一份。
func (s *Store) BoxOpeningItemIDs() []string {
	out := []string{}
	for _, raw := range arr(s.save("boxes.json")["instances"]) {
		e := obj(raw)
		if e["done"] == true || int64(num(e["startedAt"])) <= 0 {
			continue
		}
		if id := str(e["itemId"]); id != "" {
			out = append(out, id)
		}
	}
	return out
}

func (s *Store) boxDef(guid string) *gamedata.Box {
	if s.Data.Boxes == nil {
		return nil
	}
	return s.Data.Boxes.Boxes[guid]
}

// CampItemView 是营地里的一个设施。
type CampItemView struct {
	ItemID   string `json:"itemId"`
	ConfigID string `json:"configId"`
	Name     string `json:"name"`
	// Zh 是物品目录里的中文名；目录查不到时为空，前端回落到 Name。
	Zh         string `json:"zh"`
	Level      int    `json:"level"`
	BoostLevel int    `json:"boostLevel"`
	MetalPaid  int    `json:"metalPaid"`
	IslandID   string `json:"islandId"`
	IslandName string `json:"islandName"`
}

// CampView 是一个营地布局（campLayoutId）的设施列表。
type CampView struct {
	LayoutID   string         `json:"layoutId"`
	LayoutName string         `json:"layoutName"`
	IslandID   string         `json:"islandId"`
	IslandName string         `json:"islandName"`
	Items      []CampItemView `json:"items"`
}

// Camps 返回所有营地的设施。
func (s *Store) Camps() []CampView {
	all := s.save("camp_items.json")
	out := make([]CampView, 0, len(all))
	for layoutID, list := range all {
		v := CampView{LayoutID: layoutID, LayoutName: s.campLayoutName(layoutID)}
		for _, iv := range arr(list) {
			it := obj(iv)
			guid := str(it["configId"])
			item := CampItemView{
				ItemID:     str(it["itemId"]),
				ConfigID:   guid,
				Name:       s.trapName(guid),
				Level:      num(it["level"]),
				BoostLevel: num(it["boostLevel"]),
				MetalPaid:  num(it["metalPaid"]),
				IslandID:   str(it["island"]),
				IslandName: s.islandName(str(it["island"])),
			}
			v.IslandID = item.IslandID
			v.IslandName = item.IslandName
			v.Items = append(v.Items, item)
		}
		out = append(out, v)
	}
	sort.Slice(out, func(i, j int) bool { return len(out[i].Items) > len(out[j].Items) })
	return out
}

// campLayoutName 找营地布局的显示名。
//
// campLayoutId 不是路网里的地点 id，而是岛屿任务链里 camps[].scene；
// 所以只能遍历岛屿定义反查，查不到就回落成 ID 前缀。
func (s *Store) campLayoutName(layoutID string) string {
	for _, isl := range s.Data.Islands {
		for _, st := range isl.Stages {
			for _, c := range st.Camps {
				if c.Scene == layoutID && c.Name != "" {
					return c.Name
				}
			}
			// 教程岛没有 camps，营地布局挂在侧任务的 scene 上。
			for _, side := range st.Sides {
				if side.Scene == layoutID && side.Name != "" {
					return side.Name
				}
			}
		}
	}
	return shortID(layoutID)
}

func (s *Store) trapName(guid string) string {
	if s.Data.Traps != nil {
		if t, ok := s.Data.Traps.Traps[guid]; ok && t.Name != "" {
			return t.Name
		}
	}
	if s.Data.Upgrades != nil {
		if u, ok := s.Data.Upgrades.Items[guid]; ok && u.Name != "" {
			return u.Name
		}
	}
	return shortID(guid)
}

func (s *Store) islandName(id string) string {
	if def := s.IslandDef(id); def != nil {
		return def.Name
	}
	return shortID(id)
}

func shortID(id string) string {
	if len(id) > 8 {
		return id[:8]
	}
	return id
}

// WorkerCount 返回工人数量（workers.json）。
func (s *Store) WorkerCount() int {
	return num(s.save("workers.json")["count"])
}
