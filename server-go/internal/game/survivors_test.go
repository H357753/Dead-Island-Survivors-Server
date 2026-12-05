package game

import (
	"path/filepath"
	"testing"
	"time"
)

// 本文件覆盖“获救幸存者”两本账的同步：
// 岛屿进度 islands_progress.<cfg>.survivors 与 Currency_Survivors 库存。
//
// 事故：营地头顶显示“营地等级3 / 幸存者5”，顶部 HUD 却是“已救援幸存者 4/7”。
// HUD 读 islandGoalProgress（进度），营地读库存；袭击减员只减进度、换岛谁都不清，
// 两条账就此分叉。下面三条用例分别锁住“袭击”“解救”“换岛”。

// writeSurvivorStock 直接写 shop_bank 里的幸存者库存（夹具用）。
func writeSurvivorStock(t *testing.T, g *Store, n int) {
	t.Helper()
	bank := map[string]any{"items": map[string]any{
		SurvivorsGUID: map[string]any{"amount": n},
	}}
	if err := writeMap(filepath.Join(g.SavesDir, "shop_bank.json"), bank); err != nil {
		t.Fatal(err)
	}
}

// raidHorde 造一股停在玩家营地、已过 48h 袭击窗口的幸存者尸群。
func raidHorde(t *testing.T, g *Store, now time.Time, kind string, rewards []any) map[string]any {
	t.Helper()
	def := islandDef(t, g)
	return map[string]any{
		"id": "horde-test-raid", "kind": kind,
		"spawn": "test-spawn", "target": str(def["campLocation"]), "targetKind": "player",
		"hordeLevel": 1, "mutationType": 2, "hordeSeed": 7,
		"departureAt": now.Add(-53 * time.Hour).UnixMilli(),
		"arrivalAt":   now.Add(-49 * time.Hour).UnixMilli(),
		"legMs":       int64(4 * 3600000),
		"rewards":     rewards,
	}
}

// TestRaidLossDeductsSurvivorStock 无人防守的袭击打死 1 人：进度与库存都要 -1。
func TestRaidLossDeductsSurvivorStock(t *testing.T) {
	fixed := time.Date(2030, 1, 2, 3, 0, 0, 0, time.UTC)
	g, progress := raidTestStore(t, map[string]any{Island1: map[string]any{
		"metal": 3500, "survivors": 4, "survivorsPeak": 4,
	}})
	g.WithClock(func() time.Time { return fixed })
	writeSurvivorStock(t, g, 4)

	p := obj(progress[Island1])
	p["raidHordes"] = []any{raidHorde(t, g, fixed, "survivor", []any{
		map[string]any{"guid": SurvivorsGUID, "amount": 1},
	})}
	if err := writeMap(filepath.Join(g.SavesDir, "islands_progress.json"), progress); err != nil {
		t.Fatal(err)
	}

	g.Island()

	got := obj(g.save("islands_progress.json")[Island1])
	if n := num(got["survivors"]); n != 3 {
		t.Fatalf("袭击后 survivors=%d want 3", n)
	}
	if n := g.survivorStock(); n != 3 {
		t.Fatalf("袭击后库存=%d want 3（营地头顶读库存，必须与进度同减）", n)
	}
	if n := countIslandEvents(got, eventRaid); n != 1 {
		t.Fatalf("袭击事件未记录: %v", islandEventIDs(got))
	}
	if n := countIslandEvents(got, eventSurvivorAmountChanged); n != 1 {
		t.Fatalf("幸存者减少事件=%d want 1: %v", n, islandEventIDs(got))
	}
}

// TestWinSurvivorHordeSyncsRewardSurvivors 胜利按奖励表人数解救：进度与库存同增。
// Boss 档奖励是 5 人，不能像旧版那样固定 +1，否则一次就错开 4。
func TestWinSurvivorHordeSyncsRewardSurvivors(t *testing.T) {
	fixed := time.Date(2030, 1, 2, 3, 0, 0, 0, time.UTC)
	g, progress := raidTestStore(t, map[string]any{Island1: map[string]any{
		"metal": 3500, "survivors": 4, "survivorsPeak": 4,
	}})
	g.WithClock(func() time.Time { return fixed })
	g.WithRand(func(n int) int { return 0 }, func() float64 { return 0 })
	writeSurvivorStock(t, g, 4)

	horde := raidHorde(t, g, fixed, "survivor", []any{
		map[string]any{"guid": SurvivorsGUID, "amount": 5},
		map[string]any{"guid": CoinGUID, "amount": 5000},
	})
	// 还没到袭击窗口（刚抵达），本场是玩家打赢，不能被当成“无人防守”。
	horde["arrivalAt"] = fixed.UnixMilli()
	horde["departureAt"] = fixed.Add(-4 * time.Hour).UnixMilli()
	p := obj(progress[Island1])
	p["raidHordes"] = []any{horde}
	if err := writeMap(filepath.Join(g.SavesDir, "islands_progress.json"), progress); err != nil {
		t.Fatal(err)
	}

	resp := g.WinHorde("horde-test-raid", 0)
	if resp == nil {
		t.Fatal("WinHorde 返回 nil")
	}

	got := obj(g.save("islands_progress.json")[Island1])
	if n := num(got["survivors"]); n != 9 {
		t.Fatalf("胜利后 survivors=%d want 9（4+5）", n)
	}
	if n := g.survivorStock(); n != 9 {
		t.Fatalf("胜利后库存=%d want 9（4+5）", n)
	}
}

// TestJoinIslandSyncsSurvivorStock 换岛把库存同步成目标岛人数：
// 新岛（0 人）等于清空，回到打过的老岛则恢复该岛人数。
func TestJoinIslandSyncsSurvivorStock(t *testing.T) {
	const island2 = "88c1a83888ff9044cb35e481ae014b37"
	g, _ := raidTestStore(t, map[string]any{
		Island1: map[string]any{"survivors": 4, "survivorsPeak": 4, "metal": 100},
		island2: map[string]any{"survivors": 0, "metal": 5600},
	})
	writeSurvivorStock(t, g, 4)

	if err := g.JoinIsland(island2); err != nil {
		t.Fatal(err)
	}
	if n := g.survivorStock(); n != 0 {
		t.Fatalf("进入新岛后库存=%d want 0（原版切岛清空 Currency_Survivors）", n)
	}
	if err := g.JoinIsland(Island1); err != nil {
		t.Fatal(err)
	}
	if n := g.survivorStock(); n != 4 {
		t.Fatalf("回到 Island_1 后库存=%d want 4", n)
	}
	// 重复进入当前岛（客户端每次启动都会 createJoin）不能改动库存。
	g.addSurvivorStock(1)
	if err := g.JoinIsland(Island1); err != nil {
		t.Fatal(err)
	}
	if n := g.survivorStock(); n != 5 {
		t.Fatalf("重复进入当前岛后库存=%d want 5（不做同步）", n)
	}
}

// TestJoinIslandUsesCurrentSurvivorsNotPeak 锁住换岛同步的口径：
// 被袭击减员后（survivors 6 / peak 7），回到该岛库存必须是 6，
// 不能拿高水位 7 把已经杀掉的幸存者复活成营地头顶人数。
func TestJoinIslandUsesCurrentSurvivorsNotPeak(t *testing.T) {
	const island2 = "88c1a83888ff9044cb35e481ae014b37"
	g, _ := raidTestStore(t, map[string]any{
		Island1: map[string]any{"survivors": 6, "survivorsPeak": 7, "metal": 100},
		island2: map[string]any{"survivors": 0, "metal": 5600},
	})
	writeSurvivorStock(t, g, 0)

	// 夹具的当前岛就是 Island1，先切走再切回，才会走同步分支。
	if err := g.JoinIsland(island2); err != nil {
		t.Fatal(err)
	}
	if err := g.JoinIsland(Island1); err != nil {
		t.Fatal(err)
	}
	if n := g.survivorStock(); n != 6 {
		t.Fatalf("回岛后库存=%d want 6（当前人数，不是峰值 7）", n)
	}
	// 营地等级仍按高水位：减员不回退已解锁的营地阶段。
	v := g.newProfileView()
	if got := v.campLevel(); got != campStageIndexFor(v.def, 7)+1 {
		t.Fatalf("campLevel=%d 应按峰值 7 计算", got)
	}
}
