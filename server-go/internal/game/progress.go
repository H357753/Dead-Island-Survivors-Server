// 本文件是存档的强类型读视图。
//
// 业务层仍然按 map 读写（islands_progress 的字段太多、太分散，整体替换要连锁改
// horde/battle/events 三个域）；这里先用类型把"面板和工具要看的部分"固定下来，
// 以后逐域迁移时这些字段名不用再猜。
package game

import (
	"sort"
	"strings"

	"di7d/server/internal/gamedata"
)

// IslandProgressView 是一座岛的进度摘要。
//
// 只放"能一眼看懂的标量"，尸群、事件、侧任务这些嵌套结构留给各自的面板页，
// 避免这个结构变成一个巨大的半成品 map。
type IslandProgressView struct {
	ConfigID      string `json:"configId"`
	Name          string `json:"name"`
	Index         int    `json:"index"`
	Tutorial      bool   `json:"tutorial"`
	Finished      bool   `json:"finished"` // 已通关（islands_finished / 教程岛通关）
	Unlocked      bool   `json:"unlocked"` // 面板默认展示：已解锁、当前岛或有实质进度
	SchemaVersion int    `json:"schemaVersion"`
	Survivors     int    `json:"survivors"`
	SurvivorsPeak int    `json:"survivorsPeak"`
	Metal         int    `json:"metal"`
	Goal          int    `json:"goal"`
	RaidSeq       int    `json:"raidSeq"`
	HordeCount    int    `json:"hordeCount"`
	HordeInFlight int    `json:"hordeInFlight"`
	EventCount    int    `json:"eventCount"`
	SideMissions  int    `json:"sideMissions"`
	SideCleared   int    `json:"sideCleared"`
}

// IslandProgressViews 返回所有岛的进度摘要，按岛序排列。
//
// 直接读磁盘，不触发 schemaVersion 迁移：面板要显示的是存档当前的真实状态，
// 而不是"读一次就顺手升级到最新版"。
func (s *Store) IslandProgressViews() []IslandProgressView {
	all := s.save("islands_progress.json")
	now := s.now().UnixMilli()

	// 已解锁判定：已通关的岛及其之前按通关链解锁，当前岛也一定可见，
	// 另外有实质进度的岛兜底显示（历史数据可能先有进度再补通关记录）。
	// 事件日志不算进度：世界推进和调试操作都会写它，不代表玩家到过这座岛——
	// 未解锁岛只剩一条事件残留时不该出现在默认列表里。
	finished := map[string]bool{}
	for _, v := range arr(s.save("islands_finished.json")["finished"]) {
		if id := str(v); id != "" {
			finished[id] = true
		}
	}
	if s.save("island_finished.json")["finished"] == true {
		finished[TutorialIsland] = true
	}
	unlockIndex := 0
	if cur := s.CurrentIsland(); cur != "" {
		if def := s.Data.Islands[cur]; def != nil {
			unlockIndex = def.Index
		}
	}
	for id := range finished {
		if def := s.Data.Islands[id]; def != nil && def.Index > unlockIndex {
			unlockIndex = def.Index
		}
	}

	out := make([]IslandProgressView, 0, len(s.Data.Islands))
	for _, id := range s.Data.SortedIslandIDs() {
		def := s.Data.Islands[id]
		p := obj(all[id])
		v := IslandProgressView{
			ConfigID:      id,
			Name:          def.Name,
			Index:         def.Index,
			Tutorial:      id == TutorialIsland,
			Finished:      finished[id],
			SchemaVersion: num(p["schemaVersion"]),
			Survivors:     num(p["survivors"]),
			SurvivorsPeak: num(p["survivorsPeak"]),
			Metal:         num(p["metal"]),
			Goal:          def.Goal,
			RaidSeq:       num(p["raidSeq"]),
			EventCount:    len(arr(p["eventLog"])),
			SideMissions:  len(arr(p["sideMissions"])),
			SideCleared:   len(arr(p["sideCleared"])),
		}
		for _, hv := range arr(p["raidHordes"]) {
			h := obj(hv)
			v.HordeCount++
			if int64(num(h["arrivalAt"])) > now {
				v.HordeInFlight++
			}
		}
		if v.Tutorial {
			// 教程岛的进度不在 survivors 字段里，按 island_state.stage 折算。
			v.Survivors = tutorialSurvivorsFor(num(s.save("island_state.json")["stage"]))
			v.SurvivorsPeak = v.Survivors
		}
		// raidSeq 是尸群序号、eventLog 是事件残留：两者都可能因调试或世界推进写入，
		// 不代表玩家到过这座岛，不能作为解锁依据。
		substantive := v.Survivors > 0 || v.SurvivorsPeak > 0 || v.Metal > 0 ||
			v.HordeCount > 0 || v.SideMissions > 0
		v.Unlocked = v.Finished || def.Index <= unlockIndex || substantive
		out = append(out, v)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Index < out[j].Index })
	return out
}

// BankItemView 是银行里的一件物品。
type BankItemView struct {
	GUID   string `json:"guid"`
	Name   string `json:"name"`
	Amount int    `json:"amount"`
	Cards  int    `json:"cards"`
	Level  int    `json:"level"`
	Kind   string `json:"kind"` // 装备 / 消耗品 / 英雄 / 其他
}

// BankView 是银行的完整快照。
type BankView struct {
	Coins int            `json:"coins"`
	Gems  int            `json:"gems"`
	Items []BankItemView `json:"items"`
}

// Bank 读取 shop_bank.json 并按物品表补上名称与类别。
//
// 等级与卡数要合并 upgrades.json：客户端看到的背包来自 buildInventory，
// 等级取账本较大值、卡数扣掉已花的 spentCards。只读 shop_bank 会得到
// 「全是 1 级、卡数偏多」的假象，跟游戏里对不上。
func (s *Store) Bank() BankView {
	bank := s.save("shop_bank.json")
	upgrades := s.save("upgrades.json")
	out := BankView{Coins: num(bank["coins"]), Gems: num(bank["gems"])}
	for guid, iv := range obj(bank["items"]) {
		item := obj(iv)
		name, kind := s.itemMeta(guid)
		level := num(item["level"])
		cards := num(item["cards"])
		if u := obj(upgrades[guid]); u != nil {
			if lv := num(u["level"]); lv > level {
				level = lv
			}
			cards = max(0, cards-num(u["spentCards"]))
		}
		out.Items = append(out.Items, BankItemView{
			GUID:   guid,
			Name:   name,
			Kind:   kind,
			Amount: num(item["amount"]),
			Cards:  cards,
			Level:  level,
		})
	}
	sort.Slice(out.Items, func(i, j int) bool { return out.Items[i].Name < out.Items[j].Name })
	return out
}

// itemMeta 从数据表里反查物品名与类别。
//
// 名称散在升级表、消耗品表、箱子表里，没有一张统一的物品表；
// 查不到时回落成 GUID 前缀，至少让人能对上存档。
func (s *Store) itemMeta(guid string) (string, string) {
	d := s.Data
	if d.Upgrades != nil {
		if it, ok := d.Upgrades.Items[guid]; ok && it.Name != "" {
			return it.Name, itemKind(it.Name)
		}
	}
	if d.Consumables != nil {
		if c, ok := d.Consumables.Consumables[guid]; ok && c.Name != "" {
			return c.Name, "消耗品"
		}
	}
	if d.Boxes != nil {
		if b, ok := d.Boxes.Boxes[guid]; ok && b.Name != "" {
			return b.Name, "箱子"
		}
	}
	switch guid {
	case CoinGUID:
		return "Currency_Coins", "货币"
	case GemsGUID:
		return "Currency_Gems", "货币"
	case MetalGUID:
		return "Currency_Metal", "货币"
	case SurvivorsGUID:
		return "Currency_Survivors", "货币"
	case WorkerGUID:
		return "Worker（工人）", "工人"
	}
	if len(guid) > 8 {
		return guid[:8], "其他"
	}
	return guid, "其他"
}

func itemKind(name string) string {
	switch {
	case strings.HasPrefix(name, "Weapon"):
		return "武器"
	case strings.HasPrefix(name, "Hero"):
		return "英雄"
	case strings.HasPrefix(name, "Trap"):
		return "陷阱"
	case strings.HasPrefix(name, "ShipPart"):
		return "船件"
	case strings.HasPrefix(name, "Consumable"):
		return "消耗品"
	case strings.HasPrefix(name, "Currency"):
		return "货币"
	case strings.HasPrefix(name, "Boost"):
		return "增益"
	}
	return "装备"
}

// IslandDefByIndex 是 gamedata 的便捷入口，面板用它把岛序换成岛名。
func (s *Store) IslandDefByIndex(index int) *gamedata.Island {
	is, _ := s.Data.IslandByIndex(index)
	return is
}
