// 本文件负责“获救幸存者”的两本账：
//   - 岛屿进度 islands_progress.<cfg>.survivors（喂给 PlayerProfile.islandGoalProgress）
//   - Currency_Survivors 库存 shop_bank.items[312e…]（喂给 PublicPlayerProfile.SurvivorsCount）
//
// 客户端把同一个数画在两个地方，两本账必须始终相等，否则会出现
// “顶部已救援 4/7、营地头顶幸存者 5”这种自相矛盾的界面：
//   - IslandProgressUI / CampLevelProgressUI：round(islandGoalProgress × RescueSurvivorsGoal)
//   - IslandPlayerCampView.OverHeadUI：ShallowPlayerProfile.InventoryItems 里的 Survivors amount
//   - IslandHud 进度条提示：同样是库存 amount
//
// 历史上的错位来自三条各写一本账的路径：解救只加进度、袭击只减进度、
// 换岛谁都不清。所有增减都必须走本文件的函数。
package game

import (
	"log"

	"di7d/server/internal/applog"
)

// survivorsInRewards 汇总一股尸群奖励里 Currency_Survivors 的数量。
//
// 原版“救出几个”就是奖励表里 Currency_Survivors 的个数（Hard 1、Boss 5），
// 客户端胜利请求的 survivorsRescued 也是这个数（GameModeState 里逐人送达）。
func survivorsInRewards(rewards []Reward) int {
	total := 0
	for _, r := range rewards {
		if r.GUID == SurvivorsGUID {
			total += r.Amount
		}
	}
	return total
}

// backfillSurvivorHordeRewards 给历史上已生成、奖励里缺 Currency_Survivors 的
// survivor 尸群补一条「幸存者×1」，返回是否改动过。
//
// 为什么在读取时补而不是只改生成路径：已存在的尸群会一直在岛上活到被打完，
// 只改 newRaidHorde 意味着玩家要等它消失才看得到正确卡片。补进 rewards 后
// WinHorde 的兜底分支自然不再触发（survivorsInRewards > 0），不会双加。
func (s *Store) backfillSurvivorHordeRewards(p map[string]any) bool {
	list := raidHordes(p)
	changed := false
	for i := range list {
		h := &list[i]
		if h.Kind != "survivor" || survivorsInRewards(h.Rewards) > 0 {
			continue
		}
		h.Rewards = append([]Reward{{GUID: SurvivorsGUID, Amount: 1}}, h.Rewards...)
		changed = true
	}
	if changed {
		setRaidHordes(p, list)
	}
	return changed
}

// survivorStock 返回 Currency_Survivors 库存（缺失或负数按 0）。
func (s *Store) survivorStock() int {
	return max(0, num(obj(obj(s.save("shop_bank.json")["items"])[SurvivorsGUID])["amount"]))
}

// setSurvivorStock 把库存写成 n（下限 0），返回是否真的改动过。
//
// 只动这一件物品：shop_bank 里还有金币、宝石与其他背包物品，必须原样保留。
func (s *Store) setSurvivorStock(n int) bool {
	if n < 0 {
		n = 0
	}
	bank := s.save("shop_bank.json")
	items := obj(bank["items"])
	if items == nil {
		items = map[string]any{}
	}
	cur := obj(items[SurvivorsGUID])
	if cur == nil {
		cur = map[string]any{}
	}
	old := num(cur["amount"])
	if old == n {
		return false
	}
	cur["amount"] = n
	items[SurvivorsGUID] = cur
	bank["items"] = items
	if err := s.writeSave("shop_bank.json", bank); err != nil {
		return true
	}
	applog.Event("survivors.stock", "from", old, "to", n)
	return true
}

// addSurvivorStock 按增量调整库存（袭击减员用负数）。
func (s *Store) addSurvivorStock(delta int) {
	if delta == 0 {
		return
	}
	s.setSurvivorStock(s.survivorStock() + delta)
}

// rescuedFor 返回某座岛“当前活着”的幸存者数，也就是库存该有的口径。
// 教程岛的进度不在 p.survivors 里，而是按 island_state.stage 折算。
//
// 这里刻意不用 survivorsReached（高水位）：峰值只服务营地等级与进度宝箱
// （减员后不回锁），拿它同步库存会把已被袭击杀掉的幸存者重新算回营地头顶，
// 表现为“HUD 6/7、营地显示 7”。
func (s *Store) rescuedFor(configID string) int {
	if configID == TutorialIsland {
		return tutorialSurvivorsFor(num(s.save("island_state.json")["stage"]))
	}
	return max(0, num(s.loadIslandProgress(configID)["survivors"]))
}

// syncSurvivorStock 让库存等于该岛当前的已救援人数。
//
// 换岛时原版会清空 Currency_Survivors（新岛 survivors=0）；这里改成
// “同步到目标岛的人数”，既能清掉上一座岛的残留，也不会在回到老岛时把进度抹掉。
func (s *Store) syncSurvivorStock(configID string) {
	want := s.rescuedFor(configID)
	if have := s.survivorStock(); have != want {
		log.Printf("sync survivors stock %d -> %d island=%s", have, want, configID)
		s.setSurvivorStock(want)
	}
}
