// 本文件负责成就领取与每日奖励箱。
package game

import (
	"os"

	"encoding/json"
	"log"
	"path/filepath"
)

// CollectAchievement 领取某个成就档位的奖励，已领取或条件不足时返回 error。
func (s *Store) CollectAchievement(configID string, tier int) map[string]any {
	var defs []map[string]any
	if b, err := os.ReadFile(filepath.Join(s.DataDir, "achievements_data.json")); err == nil {
		_ = json.Unmarshal(b, &defs)
	}
	var def map[string]any
	for _, d := range defs {
		if str(d["configId"]) == configID {
			def = d
		}
	}
	if def == nil {
		return map[string]any{"error": "notfound"}
	}
	tiers := arr(def["tiers"])
	if tier < 0 || tier >= len(tiers) {
		return map[string]any{"error": "notfound"}
	}
	tr := obj(tiers[tier])
	rewards := []Reward{}
	for _, rv := range arr(tr["rewards"]) {
		r := obj(rv)
		if str(r["configId"]) != "" && num(r["amount"]) > 0 {
			rewards = append(rewards, Reward{GUID: str(r["configId"]), Amount: num(r["amount"])})
		}
	}
	granted := s.grantRewards(rewards)
	state := s.save("achievements_state.json")
	st := obj(state[configID])
	if st == nil {
		st = map[string]any{}
	}
	st["collected"] = max(num(st["collected"]), tier+1)
	st["fulfilled"] = max(num(st["fulfilled"]), tier+1)
	g := obj(st["granted"])
	if g == nil {
		g = map[string]any{}
	}
	for _, r := range rewards {
		g[r.GUID] = num(g[r.GUID]) + r.Amount
	}
	st["granted"] = g
	state[configID] = st
	_ = s.writeSave("achievements_state.json", state)
	changed := []any{}
	inv := s.profileInventory()
	for _, r := range granted {
		if x := inv.itemMap(str(obj(r)["itemConfigId"])); x != nil {
			changed = append(changed, map[string]any{"$type": "Fishlabs.MetaGame.InventoryItem, Assembly-CSharp", "level": x["level"], "boostLevel": 0, "configId": x["configId"], "itemId": x["itemId"], "amount": x["amount"], "cardsAmount": x["cardsAmount"]})
		}
	}
	return s.itemReward(nil, changed, []any{})
}

// bonusBoxConfigID 是“丧尸手提箱”开出的箱子配置。
//
// 取证（2026-10-25，UnityPy 读 gamedata/build/gamedesign）：
// Meta_Game_Global_Config.BonusBoxRewardConfig 的 m_PathID=-4132845925885821731
// 指向 `GachaBox_Zombie`，ConfigId=31512b7c47ef739499d35eabd4c75c8e。
// 该箱 13 个 BoxLevelConfigs（6→20 张卡 + 金币 75→…+ 3 宝石），等级按当前岛索引取。
const bonusBoxConfigID = "31512b7c47ef739499d35eabd4c75c8e"

// bonusBoxMaxKills 返回开箱门槛：MetaGameGlobalConfig.BonusBoxMaxAmount（发行版 200）。
// 客户端 BonusBoxHolder.State 也是 `ZOMBIES_KILLED >= BonusBoxMaxAmount` 才算 Fullfilled。
func (s *Store) bonusBoxMaxKills() int {
	if n := s.config().BonusBoxMaxAmount; n > 0 {
		return n
	}
	return 200
}

// bonusBoxOpensPerDay 返回每日可开次数：NumBonusBoxesPerDay（发行版 5）。
// 与客户端 BonusBoxHolder.HasOpeningsLeft 同口径：每开一次 openedToday +1，
// 攒满击杀后可继续开，直到当日上限（见 OpenBonusBox）。
func (s *Store) bonusBoxOpensPerDay() int {
	if n := s.config().BonusBoxOpensPerDay; n > 0 {
		return n
	}
	return 5
}

// bonusState 读取奖励箱状态（纯读）。
// 跨营业日的次数清零由 DailyTick 负责。
func (s *Store) bonusState() map[string]any {
	return s.save("bonus_box.json")
}

// OpenBonusBox 开启丧尸手提箱：校验击杀门槛与每日次数 → 抽 GachaBox_Zombie
// → 发奖 → 清零击杀进度，返回 {playerProfileResponse, itemRewardResponse}。
//
// 每日次数按资产 NumBonusBoxesPerDay（发行版 5）：每开一次 openedToday +1，
// 击杀清零后要重新攒满 bonusBoxMaxAmount 才能再开下一次；客户端的
// Progress / 冷却都只看这两个值。
//
// 2026-10-25 修复：此前这里只回 `CampRewardResponse()`（rewardItems 恒为空），
// 客户端 OpenBoxScreen 收到 0 条奖励 → 日志 `Invalid RewardPage 0 . Max reward list
// contains 0 items`，表现为“手提箱开了但什么都没有”，而击杀进度已经被清零。
func (s *Store) OpenBonusBox() map[string]any {
	// 每日次数可能在本次请求前刚跨日，先走一次重置再判断。
	s.DailyTick()
	bonus := s.bonusState()
	if num(bonus["openedToday"]) >= s.bonusBoxOpensPerDay() {
		return map[string]any{"error": "bonusAlreadyOpened"}
	}
	if num(bonus["kills"]) < s.bonusBoxMaxKills() {
		return map[string]any{"error": "bonusNotFulfilled"}
	}
	// 箱子等级与其它箱子同口径：当前岛索引（rollBoxRewards 内部会再夹一次）。
	level := s.boxIslandIndex()
	rewards := s.grantRewards(s.rollBoxRewards(bonusBoxConfigID, level, level))
	if len(rewards) == 0 {
		// 数据坏了才会走到这里（箱子没有任何资源/卡）。宁可留日志，也不要
		// 让客户端再收到一个空箱子。
		log.Printf("BONUS_BOX_EMPTY: %s level=%d 没抽出任何奖励", bonusBoxConfigID, level)
	}
	bonus["lastOpened"] = s.now().UnixMilli()
	// 客户端 BonusBoxHolder 允许每天开 NumBonusBoxesPerDay（5）次：
	// 每开一次计数 +1，下一次仍需重新攒满 200 击杀；到上限后客户端进入
	// Cooldown，直到 DailyTick 在 08:00 清零 openedToday。
	bonus["openedToday"] = num(bonus["openedToday"]) + 1
	// 奖励箱靠击杀累积。领取后清零进度，让下一个箱子从空开始，
	// 而不是立刻又显示“已满足”。
	bonus["kills"] = 0
	_ = s.writeSave("bonus_box.json", bonus)
	// changedItems 给客户端刷新背包条目（货币由 playerProfileResponse 兜底）。
	changed := []any{}
	inv := s.profileInventory()
	for _, r := range rewards {
		if x := inv.itemMap(str(obj(r)["itemConfigId"])); x != nil {
			changed = append(changed, map[string]any{"$type": "Fishlabs.MetaGame.InventoryItem, Assembly-CSharp", "level": x["level"], "boostLevel": 0, "configId": x["configId"], "itemId": x["itemId"], "amount": x["amount"], "cardsAmount": x["cardsAmount"]})
		}
	}
	return map[string]any{"playerProfileResponse": s.Profile(), "itemRewardResponse": s.itemReward(rewards, changed, []any{})}
}
