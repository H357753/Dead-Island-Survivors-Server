// 本文件是「岛屿尸群奖励表」的可视化编辑接口（面板「尸群奖励」页的奖励卡片）。
//
// 数据源是 server/islands.json 的 <configId>.rewards，与存档无关。
// 读接口直接解析文件而不是用 game.Store 的内存副本：服务端启动时把奖励表
// 读进内存，面板写完文件后内存里还是旧值，若拿内存渲染会看不到刚保存的数字。
// 写接口只改被点到的几个值（gamedata.UpdateMany 一次落盘），并按项目惯例
// 在响应里带 restart 标记——奖励表要重启服务端才真正生效，不能假装已经生效。
package panel

import (
	"encoding/json"
	"net/http"
	"path/filepath"
	"sort"
	"strconv"
	"strings"

	"di7d/server/internal/game"
	"di7d/server/internal/gamedata"
	"di7d/server/internal/jsonfile"
)

// rewardTiers 是四档难度列，顺序与客户端卡片一致：简单/普通/困难/极难。
var rewardTiers = []string{"easy", "medium", "hard", "boss"}

// rewardKindOrder 固定奖励分组的展示顺序；表里出现未知类型时排在后面。
var rewardKindOrder = []string{
	"CampMission", "LootMission", "SurvivorMission",
	"ReactivateMission", "OnslaughtMission", "BossKill",
}

// rewardPoolItem 是拖拽奖励池的一件物品。
//
// 箱子不带「宝箱分类」字段：分类是跨岛的全局展示维度，而尸群奖励是**按岛**的
// （islands.json.<configId>.rewards）。在这一页里混进全局分类，会把
// 「这座岛能掉什么」变成「面板把所有箱子怎么归类」，两者不是同一件事。
// 箱子在本岛的可调参数走「配置表 · 岛屿」的宝箱参数栏位。
type rewardPoolItem struct {
	GUID     string `json:"guid"`
	Name     string `json:"name"`     // 中文名；缺翻译时用配置名
	Config   string `json:"config"`   // item 配置名（写回 islands.json 的 item 字段）
	Category string `json:"category"` // 物品目录类别（货币/箱子/武器/…）
	Box      bool   `json:"box"`
	Primary  bool   `json:"primary"` // 默认可见：货币与正式箱子；单件物品默认隐藏

	// InThisIsland 表示这个箱子在本岛的奖励表里已经出现过。
	// 奖励池置顶「本岛已在用」的那几个，因为尸群奖励按岛结算，
	// 跨岛能开什么与这座岛的掉落无关。
	InThisIsland bool `json:"inThisIsland,omitempty"`
}

type islandRewardsView struct {
	ConfigID string             `json:"configId"`
	Name     string             `json:"name"`
	RawName  string             `json:"rawName"`
	Index    int                `json:"index"`
	Current  bool               `json:"current"`
	File     string             `json:"file"`
	Groups   []questRewardGroup `json:"groups"`
	Pool     []rewardPoolItem   `json:"pool"`
	Tutorial bool               `json:"tutorial"` // 教程岛奖励走固定奖励，页面只读
}

// rewardPool 把物品目录翻成拖拽奖励池：排除已废弃条目与教程/剧情类箱子，
// 按类别与中文名排序。Primary 标记「默认可见」的货币与正式箱子；武器/消耗品/
// 英雄/船部件等单件物品默认隐藏，页面用开关展开。
//
// 只返回目录里有的 guid：奖励表写回后服务端按 guid 发奖，目录外 guid 客户端不认。
func (s *Server) rewardPool() []rewardPoolItem {
	return s.rewardPoolFor("")
}

// rewardPoolFor 返回奖励池，并标出哪些箱子在本岛的奖励表里已经在用。
//
// 为什么需要本岛上下文：尸群奖励是 islands.json.<configId>.rewards，按岛结算；
// 同一个箱子在不同岛的卡数/资源/爆率都不同（box_data 的 levels 按岛序分档）。
// 所以在「岛 A 的尸群奖励」页里，置顶「岛 A 正在用的箱子」比按全局分类分组有用得多——
// 后者回答的是「面板怎么归类」，前者回答的是「这座岛能掉什么」。
func (s *Server) rewardPoolFor(configID string) []rewardPoolItem {
	catalog := s.itemCatalog()
	// 本岛奖励表里已经出现过的箱子 guid。
	inUse := map[string]bool{}
	if configID != "" {
		// 用 obj() 而不是直接断言 map：岛不存在、或该岛没有 rewards 键时
		// 断言的零值会直接 panic，而「奖励表还没写」是正常状态。
		for _, rows := range obj(s.rewardIslandRaw(configID)["rewards"]) {
			for _, v := range arr(rows) {
				if g := str(obj(v)["guid"]); g != "" {
					inUse[g] = true
				}
			}
		}
	}
	out := make([]rewardPoolItem, 0, len(catalog))
	for guid, it := range catalog {
		if it.Deprecated {
			continue
		}
		// 教程/剧情/特殊礼盒/占位/测试箱不是尸群奖励的候选，直接不进池子。
		if it.Box && rewardBoxExcluded(it.Name) {
			continue
		}
		name := it.Zh
		if name == "" {
			name = it.Name
		}
		out = append(out, rewardPoolItem{
			GUID: guid, Name: name, Config: it.Name, Category: it.Kind, Box: it.Box,
			Primary:      it.Kind == "货币" || it.Kind == "箱子",
			InThisIsland: it.Box && inUse[guid],
		})
	}
	sort.Slice(out, func(i, j int) bool {
		// 本岛在用的箱子最前，其次货币与箱子，再按类别与名称。
		if out[i].InThisIsland != out[j].InThisIsland {
			return out[i].InThisIsland
		}
		if out[i].Primary != out[j].Primary {
			return out[i].Primary
		}
		if out[i].Category != out[j].Category {
			return out[i].Category < out[j].Category
		}
		if out[i].Name != out[j].Name {
			return out[i].Name < out[j].Name
		}
		return out[i].GUID < out[j].GUID
	})
	return out
}

// rewardBoxExcluded 判断一个箱子是否属于「不该出现在奖励池」的来源。
//
// 排除教程/剧情箱（GachaBox_GameEntry_*）、特殊礼盒（GachaBox_Special_*），
// 以及通关奖励、新手礼包、测试箱、占位箱、商店礼包这些非尸群产出。
// 保留商店箱、循环箱、侧任务箱、僵尸箱等正式产物——它们才是尸群奖励的候选。
func rewardBoxExcluded(config string) bool {
	switch config {
	case "GachaBox_IslandFinished", "GachaBox_Bundle_Starter_Magic",
		"GachaBox_Test_InstantOpening", "GachaBox_Zara_Bundle_Appstore",
		"GachaBox_CardPurchaseDummy":
		return true
	}
	return strings.HasPrefix(config, "GachaBox_GameEntry") ||
		strings.HasPrefix(config, "GachaBox_Special")
}

// islandRewardsViewOf 组装一个岛完整的奖励视图（分组数值 + 奖励池 + 教程岛标记）。
func (s *Server) islandRewardsViewOf(id string, def *gamedata.Island) islandRewardsView {
	raw := s.rewardIslandRaw(id)
	return islandRewardsView{
		ConfigID: id,
		Name:     s.islandName(def.Index, def.Name),
		RawName:  def.Name,
		Index:    def.Index,
		Current:  s.Game.CurrentIsland() == id,
		File:     "server/islands.json",
		Groups:   s.rewardGroupsFromRaw(obj(raw["rewards"])),
		Pool:     s.rewardPoolFor(id),
		Tutorial: id == game.TutorialIsland,
	}
}

// rewardGroupsFromRaw 把 islands.json 里一座岛的 rewards 对象转成面板视图。
func (s *Server) rewardGroupsFromRaw(raw map[string]any) []questRewardGroup {
	kinds := make([]string, 0, len(raw))
	for kind := range raw {
		kinds = append(kinds, kind)
	}
	rank := func(kind string) int {
		for i, k := range rewardKindOrder {
			if k == kind {
				return i
			}
		}
		return len(rewardKindOrder)
	}
	sort.SliceStable(kinds, func(i, j int) bool {
		ri, rj := rank(kinds[i]), rank(kinds[j])
		if ri != rj {
			return ri < rj
		}
		return kinds[i] < kinds[j]
	})

	groups := make([]questRewardGroup, 0, len(kinds))
	for _, kind := range kinds {
		group := questRewardGroup{Kind: kind, Label: rewardLabels[kind]}
		if group.Label == "" {
			group.Label = kind
		}
		for _, v := range arr(raw[kind]) {
			r := obj(v)
			guid, config := str(r["guid"]), str(r["item"])
			cat, inCatalog := s.itemCatalog()[guid]
			isBox := inCatalog && cat.Box
			group.Items = append(group.Items, questRewardRow{
				GUID: guid, Config: config, Name: s.itemName(guid, config),
				IsBox:  isBox,
				Chance: num(r["chance"]),
				Level:  num(r["level"]),
				Easy:   num(r["easy"]), Medium: num(r["medium"]),
				Hard: num(r["hard"]), Boss: num(r["boss"]),
			})
		}
		// 逐档统计「这一档有几条箱子有数量」：方案要求单箱子不显示概率、多个才允许配。
		// 四档是四个独立的抽奖盒，所以按列分别数，不能用一个总开关。
		boxCount := map[string]int{}
		for _, item := range group.Items {
			if !item.IsBox {
				continue
			}
			for _, tier := range rewardTiers {
				if tierValueOf(item, tier) > 0 {
					boxCount[tier]++
				}
			}
		}
		for i := range group.Items {
			if !group.Items[i].IsBox {
				continue
			}
			// ChanceApplicable 取四档的并集：只要这一行在某一档与别的箱子并存，
			// 前端就要能编辑它的概率。逐档的「要不要显示」由前端按该档的
			// 实际箱子数决定（它手上就有四档的数值）。
			group.Items[i].ChanceApplicable = boxCount["easy"] > 1 || boxCount["medium"] > 1 ||
				boxCount["hard"] > 1 || boxCount["boss"] > 1
		}
		if len(group.Items) > 0 {
			groups = append(groups, group)
		}
	}
	return groups
}

// tierValueOf 取某条奖励在指定档位的数量。档位键就是 JSON 字段名（easy/medium/hard/boss），
// 这样调用方不必再写一次 switch——档位顺序变了只需改 rewardTiers。
func tierValueOf(row questRewardRow, tier string) int {
	switch tier {
	case "easy":
		return row.Easy
	case "medium":
		return row.Medium
	case "hard":
		return row.Hard
	case "boss":
		return row.Boss
	}
	return 0
}

// rewardIslandRaw 读出某座岛在 islands.json 里的原始对象。
func (s *Server) rewardIslandRaw(id string) map[string]any {
	root := jsonfile.ReadMap(filepath.Join(s.dataDir(), "islands.json"))
	return obj(root[id])
}

func (s *Server) handleIslandRewards(w http.ResponseWriter, r *http.Request) {
	if s.Game == nil {
		writeErr(w, http.StatusServiceUnavailable, "游戏数据未加载")
		return
	}
	id := r.PathValue("configId")
	def := s.Game.IslandDef(id)
	if def == nil {
		writeErr(w, http.StatusNotFound, "未知岛屿 %q", id)
		return
	}
	raw := s.rewardIslandRaw(id)
	if raw == nil {
		writeErr(w, http.StatusNotFound, "islands.json 里没有岛屿 %q 的奖励表", id)
		return
	}
	respondData(w, http.StatusOK, s.islandRewardsViewOf(id, def))
}

type rewardEdit struct {
	Kind  string `json:"kind"`
	GUID  string `json:"guid"`
	Tier  string `json:"tier"`
	Value int    `json:"value"`
}

// rewardChanceEdit 是「改某个箱子在某档的掉落概率」。
//
// 单独一个结构体而不是复用 rewardEdit：value 是数量、chance 是百分比，
// 两者语义与校验规则都不同，混用会让调用方容易传错字段。
type rewardChanceEdit struct {
	Kind   string `json:"kind"`
	GUID   string `json:"guid"`
	Tier   string `json:"tier"`
	Chance int    `json:"chance"`
}

type rewardsPatch struct {
	Items  []rewardEdit `json:"items"`  // 表格模式：逐格改值
	Op     string       `json:"op"`     // 拖拽模式：add / remove；批量模式：bulk
	Kind   string       `json:"kind"`   // 任务类型（CampMission 等）
	GUID   string       `json:"guid"`   // 奖励物品 guid
	Tier   string       `json:"tier"`   // add 的目标档位
	Amount int          `json:"amount"` // add 的数量，缺省 1
	// Chances 用于「改箱子掉落概率」：一次提交同一档位里多个箱子的概率，
	// 因为校验要求合计 ≤100，逐条提交会让中间态永远过不了校验。
	Chances []rewardChanceEdit `json:"chances"`
	// Bulk 是「按规则批量生成数值」：只给规则，新值由服务端算。
	// 不接受前端算好的一整批数字——那样预览与实际写入会变成两份逻辑，
	// 迟早出现「预览显示 250、写进去是 240」这种无法对账的偏差。
	Bulk *rewardBulkRule `json:"bulk"`
}

// rewardBulkRule 是批量修改的规则描述。
type rewardBulkRule struct {
	// 作用范围：空字符串表示「不限」。三者是「与」关系。
	Kind     string `json:"kind"`     // 任务类型，如 CampMission
	Tier     string `json:"tier"`     // 档位，如 easy；空表示四档都算
	Category string `json:"category"` // 物品类别，如 货币 / 箱子；空表示不限

	// 规则类型：linear（线性）/ geometric（等比）/ constant（固定值）
	Type  string  `json:"type"`
	Start float64 `json:"start"` // 起始值
	Step  float64 `json:"step"`  // 步长（linear/geometric 用；geometric 是倍率）
	Cap   int     `json:"cap"`   // 上限，0 表示用默认 1000000

	// 作用对象：value（四档数量）与 chance（掉落概率）可同时勾选。
	TargetValue  bool `json:"targetValue"`
	TargetChance bool `json:"targetChance"`

	// DryRun 为真时只算不写，供前端预览用。
	DryRun bool `json:"dryRun"`
}

// bulkChange 是一条「预览行」：告诉用户哪一条从多少变成多少。
type bulkChange struct {
	Kind     string `json:"kind"`
	GUID     string `json:"guid"`
	Name     string `json:"name"`
	Tier     string `json:"tier"`
	Field    string `json:"field"` // value / chance
	Before   int    `json:"before"`
	After    int    `json:"after"`
	Category string `json:"category,omitempty"`
}

// bulkResult 是批量的返回：改动清单 + 写入条数。
type bulkResult struct {
	Changes []bulkChange `json:"changes"`
	Saved   int          `json:"saved"`
	DryRun  bool         `json:"dryRun"`
	// Skipped 说明为什么有些行没被改到（例如概率档里只有一个箱子、没得抽）。
	Skipped string `json:"skipped,omitempty"`
}

// handleRewardBulk 按规则批量生成奖励数值。
//
// 规则算法（按档位序号递进，简单=0 普通=1 困难=2 极难=3）：
//   - linear   : start + step × 档位序号
//   - geometric: start × step^档位序号
//   - constant : start
//
// 为什么按档位序号而不是列表行号：档位是玩家能直接看到的难度阶梯，
// 「简单 100、普通 250、困难 400」才是用户说的「线性增加」；
// 按行号算的话，同一档里两条奖励会拿到不同的值，看着像随机数。
//
// 概率（chance）单独处理：它受「同一档位合计 ≤100」约束，
// 直接按规则写会大概率超出，所以算出权重后**归一到 100**（见 normalizeChances）。
func (s *Server) handleRewardBulk(w http.ResponseWriter, id string, rule rewardBulkRule) {
	raw := s.rewardIslandRaw(id)
	if raw == nil {
		writeErr(w, http.StatusNotFound, "islands.json 里没有岛屿 %q 的奖励表", id)
		return
	}
	if !rule.TargetValue && !rule.TargetChance {
		writeErr(w, http.StatusBadRequest, "至少要勾选「数量」或「掉落概率」其中一项")
		return
	}
	kindScope := strings.TrimSpace(rule.Kind)
	if kindScope != "" && !validRewardKind(kindScope) {
		writeErr(w, http.StatusBadRequest, "未知任务类型 %q", rule.Kind)
		return
	}
	tierScope := strings.ToLower(strings.TrimSpace(rule.Tier))
	if tierScope != "" && !isRewardTier(tierScope) {
		writeErr(w, http.StatusBadRequest, "未知档位 %q", rule.Tier)
		return
	}
	rt := strings.ToLower(strings.TrimSpace(rule.Type))
	if rt != "linear" && rt != "geometric" && rt != "constant" {
		writeErr(w, http.StatusBadRequest, "未知规则类型 %q（可选 linear / geometric / constant）", rule.Type)
		return
	}
	if rt == "geometric" && rule.Step == 0 {
		writeErr(w, http.StatusBadRequest, "等比规则的倍率不能是 0")
		return
	}

	catScope := strings.TrimSpace(rule.Category)
	capValue := rule.Cap
	if capValue <= 0 {
		capValue = 1000000
	}
	if capValue > 1000000 {
		writeErr(w, http.StatusBadRequest, "上限不能超过 1000000")
		return
	}

	rewards := obj(raw["rewards"])
	catalog := s.itemCatalog()
	valueByTier := func(tier string) float64 {
		// 档位序号即难度阶梯，规则按它递进。
		for i, t := range rewardTiers {
			if t == tier {
				switch rt {
				case "linear":
					return rule.Start + rule.Step*float64(i)
				case "geometric":
					v := rule.Start
					for k := 0; k < i; k++ {
						v *= rule.Step
					}
					return v
				default:
					return rule.Start
				}
			}
		}
		return rule.Start
	}

	changes := make([]bulkChange, 0, 64)
	edits := make([]*gamedata.Edit, 0, 64)
	// chanceWeights 与 chanceIndexes 同序追加：第 n 条概率编辑的原始权重是
	// chanceWeights[n]，它在 changes 里的下标是 chanceIndexes[n]。
	// 归一化要「按原始权重算比例」，不能用已经写进去的绝对值反推。
	var chanceWeights []int
	var chanceIndexes []int

	for kind, rows := range rewards {
		if kindScope != "" && kind != kindScope {
			continue
		}
		for i, v := range arr(rows) {
			row := obj(v)
			guid := str(row["guid"])
			cat, ok := catalog[guid]
			// 类别筛选要能区分「货币（金钱）」与「箱子」：用户说的
			// 「金钱线性增加、宝箱卡牌数量线性增加」就是靠这一维分开的。
			if catScope != "" {
				if !ok || cat.Kind != catScope {
					continue
				}
			}
			name := s.itemName(guid, str(row["item"]))

			if rule.TargetValue {
				for _, tier := range rewardTiers {
					if tierScope != "" && tier != tierScope {
						continue
					}
					before := num(row[tier])
					after := clampReward(int(valueByTier(tier)+0.5), capValue)
					if after == before {
						continue
					}
					changes = append(changes, bulkChange{
						Kind: kind, GUID: guid, Name: name, Tier: tier,
						Field: "value", Before: before, After: after, Category: cat.Kind,
					})
					edits = append(edits, &gamedata.Edit{
						Path:  []string{id, "rewards", kind, strconv.Itoa(i), tier},
						Value: after,
					})
				}
			}

			if rule.TargetChance && ok && cat.Box {
				// 只给箱子算概率：货币与卡牌永远必得，给它们一个概率没有意义。
				for _, tier := range rewardTiers {
					if tierScope != "" && tier != tierScope {
						continue
					}
					before := num(row["chance"])
					weight := int(valueByTier(tier) + 0.5)
					if weight < 0 {
						weight = 0
					}
					chanceWeights = append(chanceWeights, weight)
					chanceIndexes = append(chanceIndexes, len(changes))
					changes = append(changes, bulkChange{
						Kind: kind, GUID: guid, Name: name, Tier: tier,
						Field: "chance", Before: before, After: weight, Category: cat.Kind,
					})
					edits = append(edits, &gamedata.Edit{
						Path:   []string{id, "rewards", kind, strconv.Itoa(i), "chance"},
						Value:  weight,
						Create: true, // chance 在旧条目上可能不存在
					})
				}
			}
		}
	}

	// 概率归一放在最后统一做：逐条边算边缩会把已经缩过的值再算一次，
	// 结果取决于遍历顺序。
	skipped := normalizeChanceValue(edits, chanceWeights, chanceIndexes, changes)

	// 去掉「值没变」的格子：写进去等于没改，只会让「已保存 N 格」虚高。
	//
	// 但 chance 项不能按「这一条没变」就单独剔除：同一档位的概率是一个整体，
	// 合计必须等于 100。两个箱子原本各 50、归一后仍是各 50，此时如果逐条剔掉
	// 「没变」的那条，剩下那条就会被当成「单箱子档位」被改成 100——把一组本该
	// 不动的数据改坏。所以整组都没变才一起剔除，否则整组保留。
	chanceDrop := map[int]bool{}
	for _, idxs := range chanceGroupIndexes(changes) {
		changed := false
		for _, n := range idxs {
			if changes[n].Before != changes[n].After {
				changed = true
				break
			}
		}
		if !changed {
			for _, n := range idxs {
				chanceDrop[n] = true
			}
		}
	}

	finalEdits := make([]gamedata.Edit, 0, len(edits))
	finalChanges := make([]bulkChange, 0, len(changes))
	for i, e := range edits {
		c := changes[i]
		if c.Field == "chance" {
			if chanceDrop[i] {
				continue
			}
		} else if c.Before == c.After {
			continue
		}
		finalEdits = append(finalEdits, *e)
		finalChanges = append(finalChanges, c)
	}
	changes = finalChanges

	if rule.DryRun {
		respondData(w, http.StatusOK, bulkResult{Changes: changes, DryRun: true, Skipped: skipped})
		return
	}
	if len(finalEdits) == 0 {
		respondData(w, http.StatusOK, bulkResult{Changes: changes, Skipped: "没有命中的格子，规则未产生变化"})
		return
	}
	if len(finalEdits) > 2000 {
		writeErr(w, http.StatusBadRequest, "一次最多改 2000 格（本次 %d 格），请缩小范围", len(finalEdits))
		return
	}

	backup, err := s.backupFile(filepath.Join(s.dataDir(), "islands.json"))
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "备份失败：%v", err)
		return
	}
	if err := gamedata.UpdateMany(s.dataDir(), "islands.json", finalEdits); err != nil {
		writeErr(w, http.StatusInternalServerError, "写入失败：%v", err)
		return
	}
	respondWrite(w, writeResult{
		Changed: map[string]any{"saved": len(finalEdits)},
		Backup:  backup,
		Restart: true,
		Data:    bulkResult{Changes: changes, Saved: len(finalEdits)},
	})
}

// clampReward 把批量算出的值夹进合法区间：负数没有意义，上限防止手滑写进天文数字。
func clampReward(v, cap int) int {
	if v < 0 {
		return 0
	}
	if v > cap {
		return cap
	}
	return v
}

// chanceGroupIndexes 把 chance 类型的改动按 (kind,tier) 分好组，返回各组的下标。
//
// 概率是同档整体生效的：合计必须 100，剔除或写入都要以组为单位。
func chanceGroupIndexes(changes []bulkChange) [][]int {
	groups := map[string][]int{}
	order := make([]string, 0, 8)
	for i, c := range changes {
		if c.Field != "chance" {
			continue
		}
		key := c.Kind + "\x00" + c.Tier
		if _, ok := groups[key]; !ok {
			order = append(order, key)
		}
		groups[key] = append(groups[key], i)
	}
	out := make([][]int, 0, len(order))
	for _, k := range order {
		out = append(out, groups[k])
	}
	return out
}

// normalizeChanceValue 把同一 (kind,tier) 的概率权重归一到合计 100。
//
// 为什么必须归一：
//   - 服务端校验要求同一档位概率合计 ≤100，线性递增后的绝对值必然超；
//   - 线性递增给出的其实是一组相对权重（100/250/400），有意义的是比例；
//   - 补满到 100 表示「这一档必定掉其中一个箱子」，与「多个箱子才配概率」
//     的既有语义一致；不足 100 只会在界面留下「可能什么都不掉」的疑问。
//
// 舍入误差由最后一个吸收：逐个四舍五入会累积成 99 或 101，那样又过不了校验。
//
// 实现上不按值反查（权重可能重复），而是把 chance 编辑按下标与权重一一对应：
// chanceWeights[i] 就是 edits 里第 i 条 chance 的原始权重，两者同序追加。
func normalizeChanceValue(edits []*gamedata.Edit, chanceWeights []int, chanceIndexes []int, changes []bulkChange) string {
	if len(chanceIndexes) == 0 {
		return ""
	}
	// 按 (kind,tier) 分组：groups[key] = 该组在 chanceWeights 里的下标列表。
	groups := map[string][]int{}
	for n, ci := range chanceIndexes {
		ch := &changes[ci]
		key := ch.Kind + "\x00" + ch.Tier
		groups[key] = append(groups[key], n)
	}

	for _, idxs := range groups {
		sum := 0
		for _, n := range idxs {
			if chanceWeights[n] < 0 {
				chanceWeights[n] = 0
			}
			sum += chanceWeights[n]
		}
		if len(idxs) == 1 {
			// 单箱子档位没有「抽签」可言，直接给 100（必定掉）。
			ei := chanceIndexes[idxs[0]]
			edits[ei].Value = 100
			changes[ei].After = 100
			continue
		}
		acc := 0
		for pos, n := range idxs {
			var v int
			if sum <= 0 {
				v = 100 / len(idxs) // 全零权重退化成平均分配
			} else {
				v = int(float64(chanceWeights[n])*100/float64(sum) + 0.5)
			}
			if pos == len(idxs)-1 {
				// 最后一个吸收全部舍入误差：目标是「前 n-1 个之和 + 它 = 100」。
				// 必须用 100-acc，其中 acc 只累计前面已定的值；
				// 先 acc += v 再补偿会把当前值算两遍，得到 25:150 这种合计超 100 的结果。
				v = 100 - acc
				if v < 0 {
					v = 0
				}
			}
			acc += v
			ei := chanceIndexes[n]
			edits[ei].Value = v
			changes[ei].After = v
		}
	}
	return "掉落概率已按比例归一到合计 100"
}

// handleIslandRewardsWrite 保存奖励表改动。
//
// 前端只提交改过的格子（kind+guid+tier），服务端按 guid 在文件里定位下标，
// 避免前端传下标时因为文件被重新生成而改错行。
func (s *Server) handleIslandRewardsWrite(w http.ResponseWriter, r *http.Request) {
	if s.Game == nil {
		writeErr(w, http.StatusServiceUnavailable, "游戏数据未加载")
		return
	}
	id := r.PathValue("configId")
	def := s.Game.IslandDef(id)
	if def == nil {
		writeErr(w, http.StatusNotFound, "未知岛屿 %q", id)
		return
	}
	if id == game.TutorialIsland {
		// 教程岛奖励来自 IslandMissionConfig.FixedReward，这张表服务端不读；
		// 允许写只会让用户以为改了有效。
		writeErr(w, http.StatusBadRequest, "教程岛奖励走固定奖励表，不能在这里修改")
		return
	}
	var p rewardsPatch
	if err := json.NewDecoder(r.Body).Decode(&p); err != nil {
		writeErr(w, http.StatusBadRequest, "请求体不是合法 JSON：%v", err)
		return
	}
	// 批量按规则生成数值：只给规则，新值由服务端算，保证预览与实际一致。
	if p.Bulk != nil {
		s.handleRewardBulk(w, id, *p.Bulk)
		return
	}
	if p.Op != "" {
		s.handleRewardItemOp(w, id, p)
		return
	}
	// 概率走独立入口：它的校验是「同一档位合计 ≤100」，需要看到整批数据，
	// 与逐格改数量的校验完全是两套规则。
	if len(p.Chances) > 0 {
		s.handleRewardChanceWrite(w, id, p.Chances)
		return
	}
	if len(p.Items) == 0 {
		writeErr(w, http.StatusBadRequest, "没有要保存的改动")
		return
	}
	if len(p.Items) > 200 {
		writeErr(w, http.StatusBadRequest, "一次最多保存 200 个数值")
		return
	}

	raw := s.rewardIslandRaw(id)
	if raw == nil {
		writeErr(w, http.StatusNotFound, "islands.json 里没有岛屿 %q 的奖励表", id)
		return
	}
	groups := obj(raw["rewards"])

	edits := make([]gamedata.Edit, 0, len(p.Items))
	for _, it := range p.Items {
		tier := strings.ToLower(strings.TrimSpace(it.Tier))
		if !isRewardTier(tier) {
			writeErr(w, http.StatusBadRequest, "未知档位 %q", it.Tier)
			return
		}
		if it.Value < 0 || it.Value > 1000000 {
			writeErr(w, http.StatusBadRequest, "%s 的数值 %d 超出允许范围（0~1000000）", tier, it.Value)
			return
		}
		idx := -1
		for i, v := range arr(groups[it.Kind]) {
			if strings.EqualFold(str(obj(v)["guid"]), it.GUID) {
				idx = i
				break
			}
		}
		if idx < 0 {
			writeErr(w, http.StatusBadRequest, "奖励表 %s 里没有物品 %s", it.Kind, it.GUID)
			return
		}
		edits = append(edits, gamedata.Edit{
			Path:  []string{id, "rewards", it.Kind, strconv.Itoa(idx), tier},
			Value: it.Value,
		})
	}

	backup, err := s.backupFile(filepath.Join(s.dataDir(), "islands.json"))
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "备份失败：%v", err)
		return
	}
	if err := gamedata.UpdateMany(s.dataDir(), "islands.json", edits); err != nil {
		writeErr(w, http.StatusInternalServerError, "写入失败：%v", err)
		return
	}

	// 用重新读出的文件内容回填视图：内存里的岛屿定义要重启才更新，
	// 拿它渲染会让用户以为没保存成功。
	// saved 放进 changed：前端要显示「已保存 N 格」。
	respondWrite(w, writeResult{
		Changed: map[string]any{"saved": len(p.Items)},
		Backup:  backup,
		Restart: true,
		Data:    s.islandRewardsViewOf(id, def),
	})
}

// handleRewardChanceWrite 保存一批「箱子掉落概率」。
//
// 校验规则（都来自方案「多个箱子才允许配概率」这条）：
//  1. 只允许对箱子写 chance —— 货币/卡牌永远是必得，给它们一个概率没有意义；
//  2. 目标档位里必须有 ≥2 个箱子才算「需要抽签」，单箱子档位不写 chance；
//  3. 同一档位里提交的这批 chance 合计不能超过 100 —— 超过就是物理上不可能的配置；
//  4. 合计小于 100 是合法的，表示有概率什么箱子都不掉（界面会明说）。
//
// 写成「批量」而不是逐条：校验 3 必须看到整批才能判断，逐条提交的中间态
// 会永远卡在「合计超 100」上。
func (s *Server) handleRewardChanceWrite(w http.ResponseWriter, id string, edits []rewardChanceEdit) {
	raw := s.rewardIslandRaw(id)
	if raw == nil {
		writeErr(w, http.StatusNotFound, "islands.json 里没有岛屿 %q 的奖励表", id)
		return
	}
	rewards := obj(raw["rewards"])
	catalog := s.itemCatalog()

	// 先按 (kind, tier) 分组校验合计，再统一落盘：任何一组不合法就整体拒绝，
	// 写一半的概率表比没写更难核对。
	type target struct {
		kind  string
		tier  string
		guid  string
		index int
	}
	targets := make([]target, 0, len(edits))
	sumByKindTier := map[string]int{}
	keyOf := func(kind, tier string) string { return kind + "\x00" + tier }

	for i, e := range edits {
		kind := strings.TrimSpace(e.Kind)
		if !validRewardKind(kind) {
			writeErr(w, http.StatusBadRequest, "第 %d 条：未知任务类型 %q", i+1, e.Kind)
			return
		}
		tier := strings.ToLower(strings.TrimSpace(e.Tier))
		if !isRewardTier(tier) {
			writeErr(w, http.StatusBadRequest, "第 %d 条：未知档位 %q", i+1, e.Tier)
			return
		}
		guid := strings.TrimSpace(e.GUID)
		if e.Chance < 0 || e.Chance > 100 {
			writeErr(w, http.StatusBadRequest, "第 %d 条：概率要填 0~100 的百分比，收到 %d", i+1, e.Chance)
			return
		}
		row, inCatalog := catalog[guid]
		if !inCatalog || !row.Box {
			writeErr(w, http.StatusBadRequest, "第 %d 条：只有箱子能配掉落概率，%q 不是箱子", i+1, guid)
			return
		}
		list := arr(rewards[kind])
		idx := -1
		boxCount := 0
		for j, v := range list {
			r := obj(v)
			if g := str(r["guid"]); strings.EqualFold(g, guid) {
				idx = j
			}
			// 数这一档里有几条箱子是「有数量」的：数量为 0 的箱子不参与抽签，
			// 不该把它算进「多个箱子」里。
			if c, ok := catalog[str(r["guid"])]; ok && c.Box && num(r[tier]) > 0 {
				boxCount++
			}
		}
		if idx < 0 {
			writeErr(w, http.StatusNotFound, "奖励表 %s 里没有物品 %s", kind, guid)
			return
		}
		if num(obj(list[idx])[tier]) <= 0 {
			writeErr(w, http.StatusBadRequest,
				"第 %d 条：该箱子在「%s」档数量为 0，不参与抽签，不需要配概率", i+1, tier)
			return
		}
		if boxCount < 2 {
			writeErr(w, http.StatusBadRequest,
				"第 %d 条：「%s」档只有这一个箱子，必定掉落，不需要配概率", i+1, tier)
			return
		}
		targets = append(targets, target{kind: kind, tier: tier, guid: guid, index: idx})
		sumByKindTier[keyOf(kind, tier)] += e.Chance
	}

	for key, sum := range sumByKindTier {
		if sum > 100 {
			parts := strings.SplitN(key, "\x00", 2)
			writeErr(w, http.StatusBadRequest,
				"%s 的「%s」档箱子掉落概率合计 %d%%，超过 100%%", parts[0], parts[1], sum)
			return
		}
	}

	// 换算成定点写回：路径 <configId>.rewards.<kind>.<idx>.chance。
	// 注意此处故意先写文件再回视图，避免中途失败时视图已经是新值。
	editsOut := make([]gamedata.Edit, 0, len(edits))
	for i, t := range targets {
		editsOut = append(editsOut, gamedata.Edit{
			Path:  []string{id, "rewards", t.kind, strconv.Itoa(t.index), "chance"},
			Value: edits[i].Chance,
			// chance 是可选字段：老数据里没有它，第一次写必须允许新建。
			// 中间层级仍不允许新建，路径写错照样报错。
			Create: true,
		})
	}
	backup, err := s.backupFile(filepath.Join(s.dataDir(), "islands.json"))
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "备份失败：%v", err)
		return
	}
	if err := gamedata.UpdateMany(s.dataDir(), "islands.json", editsOut); err != nil {
		writeErr(w, http.StatusBadRequest, "写入失败：%v", err)
		return
	}
	def := s.Game.IslandDef(id)
	respondWrite(w, writeResult{
		Changed: map[string]any{"chances": len(edits)},
		Backup:  backup,
		Restart: true,
		Data:    s.islandRewardsViewOf(id, def),
	})
}

// handleRewardItemOp 处理拖拽视图的「追加奖励 / 删除奖励」。
//
// add：guid 已在奖励表里就把目标档数量加上去（其余档不动）；不在就追加一条
// 四档为 0 的条目再把目标档设成数量。remove 删除整条。写回只替换该任务类型的
// 数组，不动其他类型与岛屿其他字段；保存前照例备份整份 islands.json。
func (s *Server) handleRewardItemOp(w http.ResponseWriter, id string, p rewardsPatch) {
	kind := strings.TrimSpace(p.Kind)
	if !validRewardKind(kind) {
		writeErr(w, http.StatusBadRequest, "未知任务类型 %q", p.Kind)
		return
	}
	guid := strings.TrimSpace(p.GUID)
	raw := s.rewardIslandRaw(id)
	if raw == nil {
		writeErr(w, http.StatusNotFound, "islands.json 里没有岛屿 %q 的奖励表", id)
		return
	}
	list := arr(obj(raw["rewards"])[kind])
	updated := make([]any, 0, len(list)+1)
	updated = append(updated, list...)

	switch strings.ToLower(strings.TrimSpace(p.Op)) {
	case "add":
		tier := strings.ToLower(strings.TrimSpace(p.Tier))
		if !isRewardTier(tier) {
			writeErr(w, http.StatusBadRequest, "未知档位 %q", p.Tier)
			return
		}
		if guid == "" {
			writeErr(w, http.StatusBadRequest, "缺少奖励物品 guid")
			return
		}
		it, ok := s.itemCatalog()[guid]
		if !ok {
			writeErr(w, http.StatusNotFound, "物品 %q 不在 item_catalog.json 里，写回后客户端不认", guid)
			return
		}
		amount := p.Amount
		if amount <= 0 {
			amount = 1
		}
		if amount > 1000000 {
			writeErr(w, http.StatusBadRequest, "数量 %d 超出允许范围（1~1000000）", amount)
			return
		}
		idx := -1
		for i, v := range updated {
			if strings.EqualFold(str(obj(v)["guid"]), guid) {
				idx = i
				break
			}
		}
		if idx >= 0 {
			row := obj(updated[idx])
			next := num(row[tier]) + amount
			if next > 1000000 {
				next = 1000000
			}
			row[tier] = next
		} else {
			row := map[string]any{
				"item": it.Name, "guid": guid,
				"easy": 0, "medium": 0, "hard": 0, "boss": 0,
				"level": 0,
			}
			row[tier] = amount
			updated = append(updated, row)
		}
	case "remove":
		// 只清掉「指定档位」的数量，其余三档原样保留。
		//
		// 早先这里删的是整条奖励（四个难度档一起没了）——那等于「删 Easy 的
		// 一个金额，Hard 与 Boss 的同名条目也跟着消失」，与用户在某一格里
		// 点「×」的意图不符。四档是四个独立抽奖盒，删一格只该影响那一格。
		// 四档都变成 0 之后这条奖励没有任何发行意义，此时才整条删除，
		// 避免留下一堆全零的空壳行。
		tier := strings.ToLower(strings.TrimSpace(p.Tier))
		if !isRewardTier(tier) {
			writeErr(w, http.StatusBadRequest, "移除必须指明档位（easy/medium/hard/boss），收到 %q", p.Tier)
			return
		}
		idx := -1
		for i, v := range updated {
			if strings.EqualFold(str(obj(v)["guid"]), guid) {
				idx = i
				break
			}
		}
		if idx < 0 {
			writeErr(w, http.StatusNotFound, "奖励表 %s 里没有物品 %s", kind, guid)
			return
		}
		row := obj(updated[idx])
		row[tier] = 0
		// 四档全为 0 才是「这条奖励没用了」。
		empty := true
		for _, t := range rewardTiers {
			if num(row[t]) > 0 {
				empty = false
				break
			}
		}
		if empty {
			updated = append(updated[:idx], updated[idx+1:]...)
		}
	default:
		writeErr(w, http.StatusBadRequest, "未知操作 %q", p.Op)
		return
	}

	backup, err := s.backupFile(filepath.Join(s.dataDir(), "islands.json"))
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "备份失败：%v", err)
		return
	}
	if err := gamedata.UpdateMany(s.dataDir(), "islands.json", []gamedata.Edit{
		{Path: []string{id, "rewards", kind}, Value: updated},
	}); err != nil {
		writeErr(w, http.StatusInternalServerError, "写入失败：%v", err)
		return
	}
	def := s.Game.IslandDef(id)
	respondWrite(w, writeResult{
		Changed: map[string]any{"kind": kind, "guid": guid, "op": strings.ToLower(strings.TrimSpace(p.Op))},
		Backup:  backup,
		Restart: true,
		Data:    s.islandRewardsViewOf(id, def),
	})
}

// validRewardKind 限定奖励表里允许写的任务类型，避免拖拽接口被拿来写任意键。
func validRewardKind(kind string) bool {
	for _, k := range rewardKindOrder {
		if k == kind {
			return true
		}
	}
	return false
}

func isRewardTier(tier string) bool {
	for _, t := range rewardTiers {
		if t == tier {
			return true
		}
	}
	return false
}
