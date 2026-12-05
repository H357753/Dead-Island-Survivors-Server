// 本文件负责宝箱：抽奖、开箱计时与完成结算。
//
// 教程箱与普通箱走**同一条**路径：实例都在 boxes.json，定义都在 box_data.json
// （GachaBox_GameEntry_H02..H07 在里面，含 hoursToOpen 与卡池）。
// 曾经的 tutorialBoxes() 硬编码表已删除——它是第二本账，与真实例并存时
// 客户端会同时显示真实箱与幽灵箱（"并不存在的箱子"）。
package game

import (
	"di7d/server/internal/gamedata"
	"fmt"
	"log"
	"sort"
	"strconv"
)

// boxReward 是奖励项的一个引用形状（仅保留给历史签名使用，勿新增用途）。
type boxReward struct {
	GUID   string
	Amount int
	Cards  int
}

// boxDef 是教程流程箱的旧硬编码定义。**已废弃，仅保留类型以免测试引用断裂**，
// 新代码一律读 gamedata.Box（box_data.json）。
type boxDef struct {
	ConfigID string
	ItemID   string
	Coin     int
	OpenMs   int64
	Extra    []boxReward
}

// tutorialBoxes 返回教程岛流程箱的硬编码定义。
//
// 已废弃：箱子定义的真值是 gamedata.Box（box_data.json 里的
// GachaBox_GameEntry_H02..H07，含 hoursToOpen 与卡池）。这张表曾经同时承担
// 「定义」与「发放账本」两种职责，与 boxes.json 的真实例构成两本账，
// 是"并不存在的箱子"的根因。现在只保留它给「配置 id 清单」这类只读查询用。
func tutorialBoxes() map[string]boxDef {
	mk := func(c, i string, coin int, open int64, extra ...[3]any) boxDef {
		d := boxDef{ConfigID: c, ItemID: i, Coin: coin, OpenMs: open}
		for _, e := range extra {
			d.Extra = append(d.Extra, boxReward{GUID: e[0].(string), Amount: e[1].(int), Cards: e[2].(int)})
		}
		return d
	}
	return map[string]boxDef{
		"h02": mk("ada0c85e89e59c34e807174089095248", "b0a2c85e89e59c34e8071740890952a1", 75, 5004, [3]any{GemsGUID, 5, 0}, [3]any{FlamerGUID, 0, 1}, [3]any{ShipDefGUID, 0, 1}),
		"h03": mk("8a1b87971e23ac3448dea6adb5a09d8d", "b0a2c85e89e59c34e8071740890952a2", 70, 5004, [3]any{GemsGUID, 5, 0}, [3]any{TurretGUID, 0, 1}, [3]any{CannonGUID, 0, 1}),
		"h04": mk("45a233981a4534b41a4c8294572e1d8d", "b0a2c85e89e59c34e8071740890952a3", 75, 5004, [3]any{HeroGUID, 0, 1}, [3]any{GemsGUID, 5, 0}, [3]any{HealthpackGUID, 0, 1}),
		"h05": mk("d3432681bf50d0c4da5961d42c03ab63", "b0a2c85e89e59c34e8071740890952a4", 75, 5004, [3]any{WeaponGUID, 0, 1}, [3]any{GrenadeGUID, 0, 1}, [3]any{CannonGUID, 0, 1}),
		"h06": mk("0f5b7f5a6368cc5409afc2726acb4a91", "b0a2c85e89e59c34e8071740890952a5", 75, 5004, [3]any{HeroGUID, 0, 1}, [3]any{FlamerGUID, 0, 1}, [3]any{SlicerGUID, 0, 1}),
		"h07": mk("882444689e8ad074cb15bcbf1e26e7f0", "b0a2c85e89e59c34e8071740890952a6", 150, 3*3600*1000, [3]any{TurretGUID, 0, 3}, [3]any{GrenadeGUID, 0, 3}),
	}
}

// boxIslandIndex 返回当前岛的索引（箱子等级与卡池都按它取）。
//
// islands.json 里两个 Island_11 变体记作 11/12，但客户端群岛只有 0..10，
// Gacha_Global_Config.ItemPools 也只到 10。不夹的话箱子会按 11/12 级定价，
// 卡牌过滤也会退化成“全放行”，所以这里统一夹进 [0, maxUnlock]。
func (s *Store) boxIslandIndex() int {
	return s.clampIslandIndex(num(obj(s.islandDefs()[s.CurrentIsland()])["index"]))
}

// BoxIslandIndex 返回当前岛用于箱子档位的索引（已按卡池上限夹取）。
// 面板商店页要按同一档位展示箱子实际售价，不能再抄一份夹取规则。
func (s *Store) BoxIslandIndex() int { return s.boxIslandIndex() }

// clampIslandIndex 把岛屿索引夹进 [0, maxUnlock]。maxUnlock < 0（解锁表为空）时
// 只保证非负；越界的岛按最后一个有卡池的岛处理。
func (s *Store) clampIslandIndex(idx int) int {
	if idx < 0 {
		idx = 0
	}
	if max := s.maxCardUnlock(); max >= 0 && idx > max {
		idx = max
	}
	return idx
}

// cardUnlocks 返回卡牌解锁表，并在首次读取时校验一次。
//
// 表缺失或池内卡没登记，都会让开箱静默不发卡（isAllowedCard 一律 false），
// 因此必须在日志里留下痕迹，而不是等玩家发现箱子是空的。
func (s *Store) cardUnlocks() *gamedata.CardUnlocks {
	cards := &gamedata.CardUnlocks{Cards: map[string]int{}}
	if s.Data.Cards != nil && s.Data.Cards.Cards != nil {
		cards = s.Data.Cards
	}
	s.cardOnce.Do(func() {
		s.cardMax = cards.MaxIndex()
		if len(cards.Cards) == 0 {
			log.Printf("CARD_UNLOCKS_EMPTY: card_unlocks.json 缺失或 cards 为空，开箱不会发任何卡")
		}
		gap := 0
		if s.Data.Boxes != nil {
			for _, list := range s.Data.Boxes.Pools {
				for _, pair := range list {
					if _, ok := cards.Cards[pair[1]]; !ok {
						gap++
					}
				}
			}
		}
		if gap > 0 {
			log.Printf("CARD_UNLOCKS_GAP: %d 张卡池卡没有解锁记录，会被永久过滤", gap)
		}
	})
	return cards
}

// maxCardUnlock 返回解锁表里的最高岛屿索引（-1=表为空）。
func (s *Store) maxCardUnlock() int {
	s.cardUnlocks()
	return s.cardMax
}

// rollBoxRewards 按箱子配置抽取资源与卡牌，卡牌受解锁白名单限制。
func (s *Store) rollBoxRewards(configID string, level, islandIndex int) []Reward {
	// 老存档里可能存着 11/12（两个 Island_11 变体）；先夹到客户端真实区间，
	// 否则过滤条件变成“全部放行”，开箱结果与界面口径不一致。
	islandIndex = s.clampIslandIndex(islandIndex)
	// 数据结构虽然强类型了，循环顺序与 randN/randF 的调用次数必须和旧实现
	// 完全一致——抽卡结果由调用序列决定，顺序一变基线就对不上。
	boxes := s.Data.Boxes
	if boxes == nil {
		return nil
	}
	box := boxes.Boxes[configID]
	if box == nil {
		return nil
	}
	lv := box.LevelFor(level)
	if lv == nil {
		return nil
	}
	rewards := []Reward{}
	// 固定奖励先行（原版 ItemPoolOverwrites，与档位无关、不参与随机）。
	//
	// 教程箱全靠这个字段：H02 = 宝石×5 + 喷火器卡×1 + 电围栏卡×1。
	// 它们的 Rarities 是空的、TotalCards 却是 3，只有这条支路能给出那 3 张卡。
	// 顺序放在 resources 之前，保证 RNG 调用序列不受影响（固定奖励不消耗随机数）。
	for _, f := range box.FixedRewards {
		if f.GUID == "" || (f.Amount == 0 && f.Cards == 0) {
			continue
		}
		rewards = append(rewards, Reward{GUID: f.GUID, Amount: f.Amount, Cards: f.Cards})
	}
	for _, r := range lv.Resources {
		minA, maxA := r.Min, r.Max
		if maxA < minA {
			maxA = minA
		}
		amount := minA
		if maxA > minA {
			amount += s.randN(maxA - minA + 1)
		}
		if amount > 0 {
			rewards = append(rewards, Reward{GUID: r.GUID, Amount: amount})
		}
	}
	// 卡牌白名单来自原版“首次解锁岛屿”表：
	//   Gacha_Global_Config.ItemPools[i] = 岛屿 i 解锁的卡牌。
	// 索引是 0-based 且与客户端一致：0 = Island_GameEntry（教程岛），1 = Island_1 …
	// 箱子只开 unlock <= 本箱所在岛的卡；同岛内的老卡仍可重复开出（升级要用）。
	// 注意 box_data.islandCards 是商店卡牌排期，不是开箱白名单。
	unlocks := s.cardUnlocks()
	isAllowedCard := func(guid string) bool {
		return guid != "" && unlocks.Unlocked(guid, islandIndex)
	}
	pool := func(rarity int) []string {
		out := []string{}
		for _, typ := range []int{2, 3, 6, 7} {
			key := strconv.Itoa(typ) + ":" + strconv.Itoa(rarity)
			for _, pair := range boxes.Pools[key] {
				guid := pair[1]
				if isAllowedCard(guid) {
					out = append(out, guid)
				}
			}
		}
		return out
	}
	total := lv.TotalCards
	// 有固定奖励的箱子（教程箱、Starter_Magic、SkipTutorial 等 14 个）**不再抽卡**。
	//
	// 依据：这批箱子的 Rarities 是空的，产出全部由 ItemPoolOverwrites 点名给出。
	// TotalCards 是"这一箱总共给几样东西"的描述值，不是"还要再抽几张"：
	//   H02  fixedRewards = 宝石(amount=5) + 喷火器卡×1 + 电围栏卡×1  → totalCards=3
	//   H05  fixedRewards = 大妈妈武器卡×1 + 手雷卡×1 + 加农炮卡×1     → totalCards=3
	// 所以固定奖励条目数（而不是卡数之和）才对应 TotalCards。
	//
	// 若还按"剩下全算普通卡"的兜底去抽，玩家会额外白拿一批随机卡：
	// Starter_Magic 会多出 30 张、SkipTutorial 多出 13 张，直接撞破
	// slots 上限与岛屿解锁白名单（测试 TestBoxCardTypesCapped 等就是这么发现的）。
	if len(box.FixedRewards) > 0 {
		return rewards
	}
	if total <= 0 {
		return rewards
	}
	// 1) 每档稀有度的“张数”口径不变：pct*total 取整 + 小数概率进位；
	//    该岛没有对应池子时逐级降档（教程岛没有传说卡），剩下的全算普通卡。
	counts := map[int]int{}
	used := 0
	for _, r := range lv.Rarities {
		pct := r.Pct
		expected := pct * float64(total)
		count := int(expected)
		if frac := expected - float64(count); frac > 0 && s.randF() < frac {
			count++
		}
		if count > total-used {
			count = total - used
		}
		if count <= 0 {
			continue
		}
		rarity := r.Rarity
		for len(pool(rarity)) == 0 && rarity > 0 {
			rarity--
		}
		if len(pool(rarity)) == 0 {
			continue
		}
		counts[rarity] += count
		used += count
	}
	if rest := total - used; rest > 0 {
		counts[0] += rest
	}

	// 2) 分“卡堆”：同一堆 = 同一种卡的多张，堆数就是这一箱能开出多少种卡。
	//    堆数上限取资产 NumSlots（箱子的卡槽数），每个非空稀有度至少 1 堆
	//    （稀有度不能合并），上限受该稀有度 MinStacks/MaxStacks 约束。
	groups := []*cardStack{}
	for rarity := 1; rarity <= 3; rarity++ {
		if counts[rarity] > 0 {
			maxStacks := rarityStackCap(lv, rarity)
			groups = append(groups, &cardStack{Rarity: rarity, Count: counts[rarity], Stacks: 1, MaxStacks: maxStacks})
		}
	}
	if counts[0] > 0 {
		groups = append(groups, &cardStack{Rarity: 0, Count: counts[0], Stacks: 1})
	}
	if len(groups) == 0 {
		return rewards
	}
	budget := box.Slots
	if budget <= 0 {
		budget = defaultBoxSlots
	}
	if budget > total {
		budget = total
	}
	if len(groups) > budget {
		budget = len(groups)
	}
	for sumStacks(groups) < budget {
		best := -1
		bestScore := 0.0
		for i, g := range groups {
			if g.Stacks >= g.Count {
				continue
			}
			if g.MaxStacks > 0 && g.Stacks >= g.MaxStacks {
				continue
			}
			// 张数/堆数越大越“挤”，优先再拆一堆，避免一堆几十张另一种只有 1 张。
			score := float64(g.Count) / float64(g.Stacks)
			if best < 0 || score > bestScore {
				best, bestScore = i, score
			}
		}
		if best < 0 {
			break
		}
		groups[best].Stacks++
	}

	// 3) 每组挑不重复的卡，张数在组内均分（差 ≤1）。
	for _, g := range groups {
		cands := pool(g.Rarity)
		if len(cands) < g.Stacks {
			g.Stacks = len(cands)
		}
		if g.Stacks <= 0 {
			continue
		}
		shuffled := append([]string(nil), cands...)
		for i := len(shuffled) - 1; i > 0; i-- {
			j := s.randN(i + 1)
			shuffled[i], shuffled[j] = shuffled[j], shuffled[i]
		}
		for i, n := range splitEvenly(g.Count, g.Stacks) {
			rewards = append(rewards, Reward{GUID: shuffled[i], Cards: n})
		}
	}
	return rewards
}

// defaultBoxSlots 是没有配 NumSlots 的箱子兜底卡槽数。
const defaultBoxSlots = 3

// cardStack 是一组同种卡：Count 张、分成 Stacks 堆（不同卡种）。
type cardStack struct {
	Rarity    int
	Count     int
	Stacks    int
	MaxStacks int // 0 = 不限（普通卡）
}

// rarityStackCap 返回某稀有度允许的最大卡堆数（资产 MaxStacks）。
func rarityStackCap(lv *gamedata.BoxLevel, rarity int) int {
	for _, r := range lv.Rarities {
		if r.Rarity == rarity {
			return r.Max
		}
	}
	return 0
}

// sumStacks 返回当前所有组的堆数合计。
func sumStacks(groups []*cardStack) int {
	total := 0
	for _, g := range groups {
		total += g.Stacks
	}
	return total
}

// splitEvenly 把 count 张卡尽量平均分到 stacks 堆，前 count%stacks 堆多 1 张。
func splitEvenly(count, stacks int) []int {
	if stacks <= 0 || count <= 0 {
		return nil
	}
	if stacks > count {
		stacks = count
	}
	out := make([]int, stacks)
	base, rem := count/stacks, count%stacks
	for i := range out {
		out[i] = base
		if i < rem {
			out[i]++
		}
	}
	return out
}

// addBox 在 boxes.json 里新建一个未开启的箱子实例并返回其 itemId。
func (s *Store) addBox(configID string) string {
	return s.addBoxAtLevel(configID, 0)
}

// BoxMeta 是面板展示与发放箱子所需的只读信息。
type BoxMeta struct {
	Name        string  `json:"name"`
	Level       int     `json:"level"` // 0 档按当前岛取档，与 addBoxAtLevel 同口径
	HoursToOpen float64 `json:"hoursToOpen"`
	PriceGems   int     `json:"priceGems"`
}

// BoxMetaOf 返回箱子按当前岛定档后的耗时与宝石价。
// 价格必须走 LevelFor 夹取：levels 只有 0..N 档，越界会取不到价。
func (s *Store) BoxMetaOf(configID string) (BoxMeta, bool) {
	b := s.boxDef(configID)
	if b == nil {
		return BoxMeta{}, false
	}
	level := s.boxIslandIndex()
	meta := BoxMeta{Name: b.Name, Level: level, HoursToOpen: b.HoursToOpen}
	if lv := b.LevelFor(level); lv != nil {
		meta.PriceGems = lv.PriceGems
	}
	return meta, true
}

// GrantBox 在宝箱栏新建一个未开启的实例，返回 itemId。
//
// 面板「点箱子卡发放」必须走这条路径：只有 addBoxAtLevel 会生成
// boxes.json 实例并按岛定档，客户端才认；把 guid 写进 shop_bank.items
// 会被 buildInventory 当非背包物品跳过，表现为「发放成功但游戏里没有」。
func (s *Store) GrantBox(configID string, level int) (string, bool) {
	if s.boxDef(configID) == nil {
		return "", false
	}
	return s.addBoxAtLevel(configID, level), true
}

// addBoxAtLevel 创建一个箱子实例。
//
// level 来自原版奖励项的 MissionRewardItem.Level（传奇箱按岛给 1~12）；
// 0 表示不指定，按当前岛索引定档。两个字段分工不同：
//   - level 决定开箱档位（BoxLevel：资源量与卡牌稀有度权重）
//   - islandIndex 决定卡池，必须是夹取后的岛索引（客户端只有 0–10）
func (s *Store) addBoxAtLevel(configID string, level int) string {
	store := s.save("boxes.json")
	seq := num(store["seq"]) + 1
	store["seq"] = seq
	inst := arr(store["instances"])
	item := "box-" + configID
	if len(configID) >= 6 {
		item = "box-" + configID[:6]
	}
	item += "-" + strconv.Itoa(seq)
	island := s.boxIslandIndex()
	boxLevel := island
	if level > 0 {
		// 超出箱子档位表的等级由 LevelFor 夹到最后一档，不会越界。
		boxLevel = level
	}
	inst = append(inst, map[string]any{"itemId": item, "configId": configID, "level": boxLevel, "islandIndex": island, "done": false})
	store["instances"] = inst
	_ = s.writeSave("boxes.json", store)
	return item
}

// SetBoxSlot 把某个箱子实例钉在指定格子上（0 起）。
//
// 为什么要存：客户端按 boxes.json 的数组顺序紧排 4 格，删掉中间一个箱子，
// 后面的会自动前移补位——面板上删的是「第 2 格」，游戏里看起来却是「第 2 格
// 换了个箱子」。实例上存 slot 之后，面板能按用户点的那一格摆放且删除不挪位。
//
// 注意：客户端不读 slot 字段，它仍按数组顺序紧排。所以这个字段只解决
// 面板侧的留空与稳定位置，游戏内观感不受影响（见控制面板文档）。
func (s *Store) SetBoxSlot(itemID string, slot int) error {
	store := s.save("boxes.json")
	for _, raw := range arr(store["instances"]) {
		e := obj(raw)
		if str(e["itemId"]) != itemID {
			continue
		}
		e["slot"] = slot
		return s.writeSave("boxes.json", store)
	}
	return fmt.Errorf("找不到箱子实例 %q", itemID)
}

// DeleteBox 删除一个箱子实例（只允许删「还没领走」的）。
//
// 不提供"删掉已开完的历史记录"：那是玩家的开箱流水，删了就无法对账。
// 已开始计时的箱子也不允许直接删——它占着工人，静默删掉会让工人数对不上，
// 面板应先让用户停掉/开完。这里只做硬性拦截，具体提示交给调用方。
func (s *Store) DeleteBox(itemID string) error {
	store := s.save("boxes.json")
	inst := arr(store["instances"])
	kept := make([]any, 0, len(inst))
	found := false
	started := false
	for _, raw := range inst {
		e := obj(raw)
		if str(e["itemId"]) != itemID {
			kept = append(kept, raw)
			continue
		}
		found = true
		if int64(num(e["startedAt"])) > 0 {
			started = true
		}
	}
	if !found {
		return fmt.Errorf("找不到箱子实例 %q", itemID)
	}
	if started {
		return fmt.Errorf("这个箱子正在开箱，先等它开完或跳过等待后再删")
	}
	store["instances"] = kept
	return s.writeSave("boxes.json", store)
}

// TutorialBoxConfigIDs 返回教程岛流程箱的配置 id（h02…h07）。//
// 这批箱子由 WinTutorial 硬编码 addBox 进栏位，奖励表与商店表里都查不到；
// 面板要标「这个箱子在本服务端有没有发放入口」时必须单独并进来。
func TutorialBoxConfigIDs() []string {
	out := make([]string, 0, 6)
	for _, def := range tutorialBoxes() {
		out = append(out, def.ConfigID)
	}
	sort.Strings(out)
	return out
}

// StartBox 开始开启箱子：写 startedAt，返回开箱中的档案。
//
// 只有 boxes.json 一条路：教程箱与普通箱都是真实例，走同一套开启/结算。
// box_state.json 那套"按硬编码 ItemID 认箱"的逻辑已删除——它和真实例是两本账，
// 会出现「客户端有箱子、点开始却改不到任何实例」的错位。
func (s *Store) StartBox(item string) map[string]any {
	store := s.save("boxes.json")
	for _, v := range arr(store["instances"]) {
		e := obj(v)
		if str(e["itemId"]) == item && e["done"] != true && int64(num(e["startedAt"])) <= 0 {
			e["startedAt"] = s.now().UnixMilli()
		}
	}
	_ = s.writeSave("boxes.json", store)
	return s.Profile()
}

// FinishBox 结算开箱：发放奖励、标记完成（instant 表示用宝石立即完成）。
//
// instant=true 时**必须扣宝石**。原版客户端只负责显示价格
// （MonetizationConfig.GetCostForMinutesForBoxItems），扣费是服务端的责任；
// 早先这里完全忽略 instant，结果「花宝石立即开箱」白送宝石
// （实测宝石 5 → 10）。教程 TutorialOpenBox 的 10 秒兜底走的正是这条路径。
//
// 顺序很重要：**先把 done 落盘，再发奖励**。
// grantRewards 内部会读 shop_bank/boxes 等存档（箱子里开出箱子时还会再
// addBoxAtLevel 写 boxes.json），如果这时我们手里还攥着一份旧的 store 快照、
// 又在它之后写回，就会把 grantRewards 刚写的实例覆盖掉。
// 反过来的代价只是"奖励发放失败时箱子已标记完成"，而发奖本身是幂等的账本操作，
// 比丢箱子轻得多。
func (s *Store) FinishBox(item string, instant bool) map[string]any {
	store := s.save("boxes.json")
	configID, level, islandIndex := "", 0, 0
	startedAt := int64(0)
	found := false
	for _, v := range arr(store["instances"]) {
		e := obj(v)
		if str(e["itemId"]) == item && e["done"] != true {
			configID = str(e["configId"])
			level = num(e["level"])
			islandIndex = num(e["islandIndex"])
			startedAt = int64(num(e["startedAt"]))
			e["done"] = true
			found = true
			break
		}
	}
	if !found {
		return map[string]any{"playerProfileResponse": s.Profile(), "itemRewardResponse": s.itemReward([]any{}, []any{}, []any{})}
	}

	// 立即完成要扣宝石：按「剩余开启分钟数」定价，与客户端同一张曲线。
	// 扣费失败就整个请求失败（箱子保持未完成），否则玩家白拿。
	if instant {
		if code := s.chargeInstantBoxOpen(configID, startedAt); code != "" {
			return map[string]any{
				"playerProfileResponse": s.Profile(),
				"itemRewardResponse":    s.itemReward([]any{}, []any{}, []any{}),
				"error":                 code,
			}
		}
	}

	_ = s.writeSave("boxes.json", store)

	// 落盘之后再结算奖励：rollBoxRewards 与 grantRewards 都可能再写 boxes.json。
	rewards := []any{}
	raw := s.rollBoxRewards(configID, level, islandIndex)
	rewards = append(rewards, s.grantRewards(raw)...)
	return map[string]any{"playerProfileResponse": s.Profile(), "itemRewardResponse": s.itemReward(rewards, []any{}, []any{})}
}

// chargeInstantBoxOpen 扣除「立即完成开箱」的宝石，返回非空错误码表示失败。
//
// 定价口径与客户端一致：
//   - 未开始（startedAt<=0）时，剩余时长就是整个 hoursToOpen；
//   - 已开始则按剩余毫秒数折算分钟，向上取整（客户端 Mathf.CeilToInt(seconds/60)）；
//   - 每档至少 1 颗（calculateGemCosts 的 max(1, ...)）。
//
// 返回非空时调用方必须放弃本次开箱。
func (s *Store) chargeInstantBoxOpen(configID string, startedAt int64) string {
	costs := s.Data.GemCosts
	if costs == nil {
		// 没有成本表就不能白送：宁可让"立即完成"失败，也不要漏扣。
		return ErrInstantCostTableMissing
	}
	remainMs := int64(0)
	if boxes := s.Data.Boxes; boxes != nil {
		if b := boxes.Boxes[configID]; b != nil {
			remainMs = int64(b.HoursToOpen * 3600000)
		}
	}
	if startedAt > 0 {
		if left := startedAt + remainMs - s.now().UnixMilli(); left > 0 {
			remainMs = left
		} else {
			remainMs = 0
		}
	}
	// 与客户端 Mathf.CeilToInt((float)seconds / 60f) 对齐。
	minutes := int((remainMs + 59999) / 60000)
	if minutes < 1 {
		minutes = 1
	}
	cost := costs.CostForBoxMinutes(minutes)

	bank := s.save("shop_bank.json")
	if num(bank["gems"]) < cost {
		return ErrInstantNotAffordable
	}
	bank["gems"] = num(bank["gems"]) - cost
	_ = s.writeSave("shop_bank.json", bank)
	return ""
}
