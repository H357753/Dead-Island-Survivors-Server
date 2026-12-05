// 本文件负责战斗与奖励：胜利/失败结算、奖励发放、教程尸群阶段机。
package game

import (
	"strconv"
	"time"
)

// Reward 是一条奖励。Level 是原版 IslandMissionRewards.MissionRewardItem.Level：
// 物品等级，0 表示不指定（箱子按当前岛索引定档）。
type Reward struct {
	GUID   string
	Amount int
	Cards  int
	Level  int
}

// rewardListJSON 把奖励序列化成存档形状（guid/amount/cards/level）。
// 任务的奖励在生成时就锁定进存档，之后改配置不会让同一个任务发两次不同的奖。
func rewardListJSON(rewards []Reward) []any {
	out := make([]any, 0, len(rewards))
	for _, r := range rewards {
		out = append(out, map[string]any{"guid": r.GUID, "amount": r.Amount, "cards": r.Cards, "level": r.Level})
	}
	return out
}

// rewardsFromJSON 读回 rewardListJSON 写出的奖励；空/缺失返回 nil。
func rewardsFromJSON(list []any) []Reward {
	out := make([]Reward, 0, len(list))
	for _, v := range list {
		e := obj(v)
		guid := str(e["guid"])
		if guid == "" {
			continue
		}
		out = append(out, Reward{GUID: guid, Amount: num(e["amount"]), Cards: num(e["cards"]), Level: num(e["level"])})
	}
	return out
}

// rewardViews 把奖励转成客户端 GameItemReward 形状。
func rewardViews(rewards []Reward) []any {
	out := make([]any, 0, len(rewards))
	for _, r := range rewards {
		out = append(out, map[string]any{"itemConfigId": r.GUID, "amount": r.Amount, "numCards": r.Cards, "level": r.Level})
	}
	return out
}

// metalInRewards 返回奖励里的钢材总量：grantRewards 已经把钢材写进岛屿进度，
// 但调用方手里的进度对象是发奖前读的旧快照，落盘前必须按同一个数补上。
func metalInRewards(rewards []Reward) int {
	total := 0
	for _, r := range rewards {
		if r.GUID == MetalGUID {
			total += r.Amount
		}
	}
	return total
}

// addIslandMetal 给当前岛加/减金属（带符号，0 直接返回）。
func (s *Store) addIslandMetal(amount int) {
	if amount == 0 {
		return
	}
	s.updateIslandProgress(s.CurrentIsland(), func(p map[string]any) bool {
		p["metal"] = num(p["metal"]) + amount
		return true
	})
}

// sideClearedLimit 是 sideCleared 的保留条数。
//
// 这个列表只服务面板统计与“哪条侧任务打过了”的排查，不像事件账本那样有展示
// 需求；但必须封顶——每打赢一条就追加一个 objectId，跑久了会把存档撑大。
const sideClearedLimit = 200

// appendSideCleared 追加一条已清侧任务记录，超出上限丢最旧的。
func appendSideCleared(p map[string]any, id string) []any {
	log := arr(p["sideCleared"])
	if id == "" {
		return log
	}
	log = append(log, id)
	if len(log) > sideClearedLimit {
		log = log[len(log)-sideClearedLimit:]
	}
	return log
}

// grantRewards 发放奖励：宝石/金币进银行、金属进岛屿、箱子生成实例、
// 其余进背包，并返回客户端需要的奖励列表。
func (s *Store) grantRewards(rewards []Reward) []any {
	bank := s.save("shop_bank.json")
	items := obj(bank["items"])
	if items == nil {
		items = map[string]any{}
	}
	out := []any{}
	boxDefs := s.Data.Boxes
	for _, r := range rewards {
		if r.GUID == "" {
			continue
		}
		// 抽卡箱必须变成箱子实例，不能写进背包。
		// 把箱子 GUID 当背包物品会让客户端 PlayerState.LinkToConfig 在
		// BaseGameItem.IsGachaCard 处崩溃，卡死战斗结算界面。
		if boxDefs != nil && boxDefs.Boxes[r.GUID] != nil {
			// 一个箱子实例 = 一次开箱；奖励里写 2 个就必须给两个实例，
			// 否则界面显示 2、背包只有 1。表里目前全是 1，这里只是防守。
			n := r.Amount
			if n < 1 {
				n = 1
			}
			for i := 0; i < n; i++ {
				s.addBoxAtLevel(r.GUID, r.Level)
			}
			out = append(out, map[string]any{"itemConfigId": r.GUID, "amount": n, "numCards": 0, "level": r.Level})
			continue
		}
		switch r.GUID {
		case GemsGUID:
			bank["gems"] = num(bank["gems"]) + r.Amount
		case CoinGUID:
			bank["coins"] = num(bank["coins"]) + r.Amount
		case MetalGUID:
			s.addIslandMetal(r.Amount)
		default:
			cur := obj(items[r.GUID])
			if cur == nil {
				cur = map[string]any{}
			}
			cur["amount"] = num(cur["amount"]) + r.Amount
			cur["cards"] = num(cur["cards"]) + r.Cards
			// 原版奖励项自带 level 时以它为准（例如按岛给的武器/卡）；
			// 没写等级时才按“有卡就算 1 级”兜底。
			if r.Level > 0 {
				cur["level"] = r.Level
			} else if num(cur["level"]) == 0 && r.Cards > 0 {
				cur["level"] = 1
			}
			items[r.GUID] = cur
		}
		out = append(out, map[string]any{"itemConfigId": r.GUID, "amount": r.Amount, "numCards": r.Cards, "level": r.Level})
	}
	bank["items"] = items
	_ = s.writeSave("shop_bank.json", bank)
	return out
}

// battlePayload 组装战斗结算响应外壳。
func (s *Store) battlePayload(rewards []any) map[string]any {
	return map[string]any{"islandResponse": s.Island(), "itemRewardResponse": s.itemReward(rewards, []any{}, []any{}), "playerProfileResponse": s.Profile()}
}

// addZombieKills 累加“僵尸手提箱”的击杀进度（CounterHolder.ZOMBIES_KILLED）。
//
// 客户端在 /attackHorde/{id}/win/v3 与 /lose/v4 的请求体里带 killedZombies
// （FinishHordeAttackRequest），原版服务端据此累加；UI 读
// PlayerProfile.Client.ClientState.Counters.Get(ZOMBIES_KILLED)，
// 而这个值只从 itemTransactionResponse.countersAsList 刷新。
// 这里单场做一次上限保护，避免脏数据把进度灌爆。
func (s *Store) addZombieKills(n int) {
	if n <= 0 {
		return
	}
	if n > maxKillsPerBattle {
		n = maxKillsPerBattle
	}
	bonus := s.save("bonus_box.json")
	bonus["kills"] = num(bonus["kills"]) + n
	_ = s.writeSave("bonus_box.json", bonus)
}

// maxKillsPerBattle 是单场战斗允许计入的击杀上限（一股尸群最多几十只，
// 留足余量即可，防止异常请求写脏存档）。
const maxKillsPerBattle = 500

// WinHorde 处理尸群胜利：发放奖励、幸存者尸群按奖励数解救幸存者、清理任务并补位。
func (s *Store) WinHorde(horde string, killedZombies int) map[string]any {
	cfg := s.CurrentIsland()
	// 击杀进度先落盘，win/lose 两条路径都要算（打输也有击杀）。
	s.addZombieKills(killedZombies)
	if cfg == TutorialIsland {
		if rewards, ok := s.WinTutorial(horde); ok {
			// 必须把实发奖励回填：客户端结算面板读 itemRewardResponse.rewardItems，
			// 传空数组会让它整块不显示，表现为"宝箱直接刷新出来"。
			return s.battlePayload(rewards)
		}
	}
	p := s.loadIslandProgress(cfg)
	def := obj(s.islandDefs()[cfg])
	rewardsOut := []any{}
	metalGain := 0
	clearedRaid := false
	battleLoc := ""
	rescuedTotal := 0
	clearedSide := false
	sideLoc := ""
	sideRescued := 0
	// 当前的袭击尸群
	raid := raidHordes(p)
	kept := make([]Horde, 0, len(raid))
	for _, hd := range raid {
		if hd.ID == horde {
			clearedRaid = true
			battleLoc = hd.Target
			for _, r := range hd.Rewards {
				if r.GUID == MetalGUID {
					metalGain += r.Amount
				}
				rewardsOut = append(rewardsOut, s.grantRewards([]Reward{r})...)
			}
			// 救出的人数 = 奖励表里的 Currency_Survivors 个数（grantRewards 已入库）。
			// 进度必须按同一个数增加：客户端顶部“已救援 X/7”读进度，
			// 营地头顶“幸存者 M”读库存，两边差一个就会显示成 4/7 与 5。
			rescued := survivorsInRewards(hd.Rewards)
			if hd.Kind == "survivor" && rescued <= 0 {
				// 数据缺口（幸存者尸群却没写幸存者奖励）：兜底救 1 人，
				// 库存与进度同时 +1，绝不只动一边。
				rescued = 1
				s.addSurvivorStock(1)
			}
			if rescued > 0 {
				p["survivors"] = num(p["survivors"]) + rescued
				rescuedTotal += rescued
				// 记录高水位：进度宝箱按“第一次达到门槛”发放，
				// 之后被袭击打死也不会回锁。
				bumpSurvivorsPeak(p)
			}
			continue
		}
		kept = append(kept, hd)
	}
	setRaidHordes(p, kept)
	// 侧任务：奖励取存档里锁定的那份（生成时按任务类型 × 档位从
	// islands.json.rewards 算出），老存档没有 rewards 时按同一口径现算。
	//
	// 只结算 objectId 完全一致的那一条。这里曾经有一个 "side-tutorial-gas-1"
	// 的硬编码分支，条件是 `!= horde && horde != 该值`，结果任何带这个 id 的
	// 胜利请求都会把**全部**侧任务一次性结算发奖并入冷却。
	side := arr(p["sideMissions"])
	sideKept := []any{}
	for _, v := range side {
		e := obj(v)
		if "side-i"+strconv.Itoa(num(e["slot"])) != horde {
			sideKept = append(sideKept, v)
			continue
		}
		mode, tier := num(e["mode"]), num(e["tier"])
		if mode == 0 {
			if side := sideEntryMission(currentStage(def, p), e); side != nil {
				mode, tier = num(side["mode"]), num(side["tier"])
			}
		}
		rewards := rewardsFromJSON(arr(e["rewards"]))
		if len(rewards) == 0 {
			rewards = s.islandMissionRewards(def, mode, tier)
		}
		metalGain += metalInRewards(rewards)
		rewardsOut = append(rewardsOut, s.grantRewards(rewards)...)
		// 幸存者任务的奖励里有 Currency_Survivors：库存已由 grantRewards
		// 记入，进度必须同步加同一个数（两本账相等，见 AGENTS 术语映射）。
		rescued := survivorsInRewards(rewards)
		if rescued <= 0 && mode == 3 {
			// 数据缺口（幸存者任务却没写 Currency_Survivors）：兜底救 1 人，
			// 与营地 survivor 尸群的处理保持一致。
			rescued = 1
			s.addSurvivorStock(1)
		}
		if rescued > 0 {
			p["survivors"] = num(p["survivors"]) + rescued
			bumpSurvivorsPeak(p)
			sideRescued += rescued
		}
		clearedSide = true
		sideLoc = str(e["locationId"])
		cooldowns := arr(p["sideCooldowns"])
		keptCooldowns := []any{}
		for _, cv := range cooldowns {
			if num(obj(cv)["slot"]) != num(e["slot"]) {
				keptCooldowns = append(keptCooldowns, cv)
			}
		}
		keptCooldowns = append(keptCooldowns, map[string]any{
			"slot":        num(e["slot"]),
			"locationId":  str(e["locationId"]),
			"missionGuid": str(e["missionGuid"]),
			"availableAt": s.now().Add(s.sideMissionRespawnDelay(def)).UnixMilli(),
		})
		p["sideCooldowns"] = keptCooldowns
		p["sideCleared"] = appendSideCleared(p, horde)
	}
	p["sideMissions"] = sideKept
	p["metal"] = num(p["metal"]) + metalGain
	now := s.now()
	if clearedRaid {
		// 事件栏：这一仗打完了（battleResult 0=胜），以及救出的人数。
		// 时间戳取结算时刻；同一股尸群只可能赢一次，id 天然唯一。
		s.appendIslandEvent(p, map[string]any{
			"id": "evt-" + horde + "-battle-win", "type": eventBattle,
			"timeStamp": now.UnixMilli(), "locationId": battleLoc, "hordeId": horde,
			"battleResult": 0, "playerProfileId": s.playerID(),
		})
		if rescuedTotal > 0 {
			s.appendIslandEvent(p, map[string]any{
				"id": "evt-" + horde + "-survivors", "type": eventSurvivorAmountChanged,
				"timeStamp": now.UnixMilli(), "locationId": battleLoc,
				"amountChange": rescuedTotal, "playerProfileId": s.playerID(),
			})
		}
		if s.campProtected(p, now) {
			// “保护期：1 股” —— 不补员；重建那 1 股 loot 即可维持约定。
			s.enforceProtectionCap(cfg, def, p, now)
		} else {
			// 胜利是唯一允许补位的地方。
			s.maintainRaidHordes(cfg, def, p, now, true, false)
		}
	}
	if clearedSide {
		s.appendIslandEvent(p, map[string]any{
			"id": "evt-" + horde + "-battle-win", "type": eventBattle,
			"timeStamp": now.UnixMilli(), "locationId": sideLoc, "hordeId": horde,
			"battleResult": 0, "playerProfileId": s.playerID(),
		})
		if sideRescued > 0 {
			s.appendIslandEvent(p, map[string]any{
				"id": "evt-" + horde + "-survivors", "type": eventSurvivorAmountChanged,
				"timeStamp": now.UnixMilli(), "locationId": sideLoc,
				"amountChange": sideRescued, "playerProfileId": s.playerID(),
			})
		}
	}
	s.saveIslandProgress(cfg, p)
	return map[string]any{"islandResponse": s.Island(), "itemRewardResponse": s.itemReward(rewardsOut, []any{}, []any{}), "playerProfileResponse": s.Profile()}
}

// LoseHorde 处理战斗失败：扣除该尸群携带的金属、删除尸群，
// 并按 RaidProtectionInHours 处理保护期。
func (s *Store) LoseHorde(horde string, killedZombies int) map[string]any {
	cfg := s.CurrentIsland()
	def := obj(s.islandDefs()[cfg])
	ownCamp := str(def["campLocation"])
	now := s.now()
	s.addZombieKills(killedZombies)
	p := s.loadIslandProgress(cfg)
	kept := []Horde{}
	lost := false
	lostLoc := ""
	for _, hd := range raidHordes(p) {
		if hd.ID == horde && hd.targetsCamp(ownCamp) {
			lost = true
			lostLoc = hd.Target
			for _, r := range hd.Rewards {
				if r.GUID == MetalGUID {
					p["metal"] = max(0, num(p["metal"])-r.Amount)
				}
			}
			// 防守失败与无人防守一样，走同一个 RaidProtectionInHours 窗口；
			// 原版数据为 0（无护盾）。
			if windowMs := s.campProtectionMs(); windowMs > 0 {
				p["raidBlockedUntil"] = now.Add(time.Duration(windowMs) * time.Millisecond).UnixMilli()
			} else {
				delete(p, "raidBlockedUntil")
			}
			continue
		}
		kept = append(kept, hd)
	}
	setRaidHordes(p, kept)
	// 事件栏：防守失败（battleResult 1=败）。尸群随败北消失，事件仍要留痕。
	if lost {
		s.appendIslandEvent(p, map[string]any{
			"id": "evt-" + horde + "-battle-lose", "type": eventBattle,
			"timeStamp": now.UnixMilli(), "locationId": lostLoc, "hordeId": horde,
			"battleResult": 1, "playerProfileId": s.playerID(),
		})
	}
	s.saveIslandProgress(cfg, p)
	return map[string]any{"islandResponse": s.Island(), "itemRewardResponse": s.itemReward([]any{}, []any{}, []any{}), "playerProfileResponse": s.Profile()}
}

var tutorialHordeStage = map[string]int{"horde-a79b32a4": 2, "horde-h02": 3, "horde-h03": 4, "horde-h04": 5, "horde-h05": 6, "horde-h06": 7, "horde-h07": 8}

// tutorialFixedRewards 是 H01–H07 的通关奖励，逐项照抄资产
// IslandMissionConfig.FixedReward（用 .tmp/dump_fixed_rewards.py 导出）。
//
// 为什么不再用一张手写的「金币/箱子/金属」散表：原版就只有一个 FixedReward 列表，
// 箱子、金币、金属、幸存者都在里面，且 H01 唯一没有箱子。以前把箱子单独
// 写死在 WinTutorial 里、又在 tutorialBoxes() 里重复定义一份 ItemID 与额外奖励，
// 于是同一场胜利产生两套箱子账（boxes.json 真实例 + box_state 假标记），
// 客户端显示「并不存在的箱子」。
//
// 键为"打完的这一档"（与 tutorialHordeStage 同口径：H01 记为 1）。
var tutorialFixedRewards = map[int][]Reward{
	1: {{GUID: MetalGUID, Amount: 900}}, // H01：只有金属
	2: { // H02
		{GUID: "ada0c85e89e59c34e807174089095248", Amount: 1}, // GachaBox_GameEntry_H02
		{GUID: MetalGUID, Amount: 1000},
		{GUID: CoinGUID, Amount: 50},
	},
	3: { // H03
		{GUID: "8a1b87971e23ac3448dea6adb5a09d8d", Amount: 1}, // GachaBox_GameEntry_H03
		{GUID: MetalGUID, Amount: 1400},
		{GUID: CoinGUID, Amount: 50},
	},
	4: { // H04
		{GUID: "45a233981a4534b41a4c8294572e1d8d", Amount: 1}, // GachaBox_GameEntry_H04
		{GUID: CoinGUID, Amount: 50},
		{GUID: MetalGUID, Amount: 500},
	},
	5: { // H05
		{GUID: SurvivorsGUID, Amount: 1},
		{GUID: "d3432681bf50d0c4da5961d42c03ab63", Amount: 1}, // GachaBox_GameEntry_H05
		{GUID: CoinGUID, Amount: 65},
	},
	6: { // H06
		{GUID: SurvivorsGUID, Amount: 1},
		{GUID: "0f5b7f5a6368cc5409afc2726acb4a91", Amount: 1}, // GachaBox_GameEntry_H06
		{GUID: CoinGUID, Amount: 75},
	},
	7: { // H07
		{GUID: SurvivorsGUID, Amount: 1},
		{GUID: "882444689e8ad074cb15bcbf1e26e7f0", Amount: 1}, // GachaBox_GameEntry_H07
		{GUID: CoinGUID, Amount: 75},
	},
}

// WinTutorial 推进教程岛的尸群阶段机，返回本次实际发放的奖励视图。
//
// 返回的 []any 必须回填进 battlePayload：客户端的胜利结算面板读
// `itemRewardResponse.rewardItems` 决定显示哪些奖励，空数组时**整块不显示**。
// 曾经这里只返回 bool、调用方固定传 `battlePayload([]any{})`，于是：
// 箱子确实被 grantRewards 写进了 boxes.json，但结算面板一片空白，
// 玩家看到的就是"宝箱直接刷新出来、没有正常结算过程"。
//
// 第二个返回值表示是否命中当前教程阶段（false = 越级/重放，调用方应走通用路径）。
func (s *Store) WinTutorial(horde string) ([]any, bool) {
	next, ok := tutorialHordeStage[horde]
	if !ok {
		return nil, false
	}
	// 刚打完的这一档（H01 = 1）。
	stage := next - 1
	// 奖励优先取数据表 islands.json 的 tutorialStages[].rewards（面板可改），
	// 缺失时回落到硬编码 tutorialFixedRewards。
	var rewards []Reward
	if list := tutorialMissionsOf(obj(s.islandDefs()[TutorialIsland])); stage >= 1 && stage <= len(list) {
		rewards = list[stage-1].rewards
	}
	if len(rewards) == 0 {
		var ok2 bool
		rewards, ok2 = tutorialFixedRewards[stage]
		if !ok2 {
			return nil, false
		}
	}
	// 单一发放路径：grantRewards 会把箱子 GUID 变成 boxes.json 的真实例，
	// 把金属写进岛屿进度、把金币/幸存者写进银行与库存。
	// 不要再往 box_state.json 写任何标记——那是已废弃的第二本账。
	// 它的返回值是客户端结算面板要用的奖励清单，必须往上抛。
	out := s.grantRewards(rewards)

	state := s.save("island_state.json")
	state["stage"] = next
	_ = s.writeSave("island_state.json", state)
	return out, true
}

// BattlePayload 是 battlePayload 的导出包装，供 native 层调用。
func (s *Store) BattlePayload(rewards []any) map[string]any { return s.battlePayload(rewards) }
