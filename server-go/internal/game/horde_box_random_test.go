package game

import (
	"testing"
	"time"
)

// 原版营地尸群胜利补的箱子在「普通银箱(Ordinary) / 特级金箱(Superior)」之间随机，
// 与尸群类型(loot/survivor)无关。档位仍由 addBoxAtLevel 按当前岛索引定档。
// 依据：docs/original game images 里同一岛、同一幸存者数、同样打 loot 尸群，
// 既出现过普通手提箱也出现过 SUPERIOR 手提箱。
func TestCampHordeBoxRandomSilverOrGold(t *testing.T) {
	now := time.Date(2030, 1, 1, 12, 0, 0, 0, time.UTC)
	has := func(rewards []Reward, guid string) bool {
		for _, r := range rewards {
			if r.GUID == guid {
				return true
			}
		}
		return false
	}

	// randN(2)==0 → 银箱（普通 Ordinary）
	g, _ := worldTestStore(t, Island1, map[string]any{"survivors": 0, "metal": 0}, now)
	g.WithRand(func(int) int { return 0 }, func() float64 { return 0 })
	h, ok := g.newRaidHorde(Island1, islandDef(t, g), map[string]any{"survivors": 0, "metal": 0}, now, "loot", "", false)
	if !ok {
		t.Fatal("loot 尸群生成失败")
	}
	if !has(h.Rewards, BasicBoxGUID) || has(h.Rewards, SuperiorBoxGUID) {
		t.Fatalf("randN=0 应只补银箱：rewards=%+v", h.Rewards)
	}

	// randN(2)==1 → 金箱（特级 Superior）
	g2, _ := worldTestStore(t, Island1, map[string]any{"survivors": 0, "metal": 0}, now)
	g2.WithRand(func(int) int { return 1 }, func() float64 { return 0 })
	h2, ok := g2.newRaidHorde(Island1, islandDef(t, g2), map[string]any{"survivors": 0, "metal": 0}, now, "loot", "", false)
	if !ok {
		t.Fatal("loot 尸群生成失败")
	}
	if !has(h2.Rewards, SuperiorBoxGUID) {
		t.Fatalf("randN=1 应补金箱：rewards=%+v", h2.Rewards)
	}
}
