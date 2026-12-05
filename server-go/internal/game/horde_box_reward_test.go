package game

import (
	"testing"
	"time"
)

// boxRewardCount 统计奖励列表里的箱子条数（以真实箱表为准）。
func boxRewardCount(g *Store, rewards []Reward) int {
	n := 0
	for _, r := range rewards {
		if g.Data.Boxes != nil && g.Data.Boxes.Boxes[r.GUID] != nil {
			n++
		}
	}
	return n
}

// loot（Easy）档奖励表里没有箱子，服务端应补 1 个 BasicBox。
func TestLootHordeCarriesBasicBox(t *testing.T) {
	g, progress := raidTestStore(t, map[string]any{Island1: map[string]any{"survivors": 4}})
	g.WithClock(func() time.Time { return time.Date(2030, 1, 2, 3, 0, 0, 0, time.UTC) })
	g.WithRand(func(n int) int { return 0 }, func() float64 { return 0 })

	def := islandDef(t, g)
	p := obj(progress[Island1])
	h, ok := g.newRaidHorde(Island1, def, p, g.now(), "loot", "", false)
	if !ok {
		t.Fatal("newRaidHorde 未生成 loot 尸群")
	}
	if n := boxRewardCount(g, h.Rewards); n != 1 {
		t.Fatalf("loot 档应补 1 个箱子，实得 %d 个：%+v", n, h.Rewards)
	}
}
