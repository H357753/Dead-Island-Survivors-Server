package game

import (
	"path/filepath"
	"testing"
)

// TestJoinIslandGrantsStartMetal 锁住 P1：首次进入一座岛按 startMetal 发起始钢材，
// 重复进入（客户端每次启动都会 createJoin 同一座岛）不重复发放。
func TestJoinIslandGrantsStartMetal(t *testing.T) {
	const island2 = "88c1a83888ff9044cb35e481ae014b37" // Island_2，startMetal=5600
	g, _ := raidTestStore(t, map[string]any{
		Island1: map[string]any{"survivors": 0, "metal": 0},
	})

	if err := g.JoinIsland(island2); err != nil {
		t.Fatal(err)
	}
	p := obj(g.save("islands_progress.json")[island2])
	if n := num(p["metal"]); n != 5600 {
		t.Fatalf("首次进入 Island_2 metal=%d want 5600", n)
	}

	// 切走再回来：progress 已存在，不重复发放。
	if err := g.JoinIsland(Island1); err != nil {
		t.Fatal(err)
	}
	if err := g.JoinIsland(island2); err != nil {
		t.Fatal(err)
	}
	p = obj(g.save("islands_progress.json")[island2])
	if n := num(p["metal"]); n != 5600 {
		t.Fatalf("重复进入后 metal=%d want 5600（不重复发）", n)
	}
}

// TestJoinIslandSkipsTutorialStartMetal 教程岛的金属由 H01~H04 奖励驱动，
// 不能走 startMetal（资产写 4000 但教程实际是 0+奖励）。
func TestJoinIslandSkipsTutorialStartMetal(t *testing.T) {
	g, _ := raidTestStore(t, map[string]any{
		Island1: map[string]any{"survivors": 0, "metal": 0},
	})
	if err := g.JoinIsland(TutorialIsland); err != nil {
		t.Fatal(err)
	}
	p := obj(g.save("islands_progress.json")[TutorialIsland])
	if n := num(p["metal"]); n != 0 {
		t.Fatalf("教程岛 metal=%d want 0（不发 startMetal）", n)
	}
}

// TestIslandPreviewDoesNotSpendFirstVisit 锁住 finish/v2 预览的只读性。
//
// 事故（2026-12-01 日志）：教程通关后 finish/v2 的 islandResponse 走 IslandFor
// 取了 Island_1 的状态，processWorld 顺手写下 sideMissions 与 eventAnchorAt，
// 于是 islands_progress 里提前出现 Island_1 条目；4 秒后 createJoin 真正进岛时
// grantStartMetalIfFirst 判定“已经来过”，3500 钢材一颗没发。
func TestIslandPreviewDoesNotSpendFirstVisit(t *testing.T) {
	const island2 = "88c1a83888ff9044cb35e481ae014b37" // Island_2，startMetal=5600
	g, _ := raidTestStore(t, map[string]any{
		Island1: map[string]any{"survivors": 0, "metal": 0},
	})

	// 预览一次：不能往存档里写这座岛的任何东西。
	preview := g.IslandPreview(island2)
	if got := str(preview["configId"]); got != island2 {
		t.Fatalf("预览 configId=%s want %s", got, island2)
	}
	if _, exists := g.save("islands_progress.json")[island2]; exists {
		t.Fatal("IslandPreview 不应写 islands_progress；写了下一次 createJoin 就发不出发起始钢材")
	}

	// 真正进岛：必须按 startMetal 发放。
	if err := g.JoinIsland(island2); err != nil {
		t.Fatal(err)
	}
	if n := num(obj(g.save("islands_progress.json")[island2])["metal"]); n != 5600 {
		t.Fatalf("预览后进岛 metal=%d want 5600", n)
	}
}

// TestStartMetalNotRegrantedAfterSpent 锁住「花光也不重新灌」：
// 「来过」的判据只能是存档里有该岛条目，不能看 metal 余额。
//
// 曾想过按 `metal > 0` 判重，那会让玩家把起始钢材花光后每次进岛都被重新灌满，
// 比不发起始钢材更糟。这里用「条目已在、metal=0」把口径钉死。
func TestStartMetalNotRegrantedAfterSpent(t *testing.T) {
	const island2 = "88c1a83888ff9044cb35e481ae014b37"
	g, _ := raidTestStore(t, map[string]any{
		Island1: map[string]any{"survivors": 0, "metal": 0},
	})
	if err := g.JoinIsland(island2); err != nil {
		t.Fatal(err)
	}
	// 玩家把 5600 花光。
	all := g.save("islands_progress.json")
	p := obj(all[island2])
	p["metal"] = 0
	all[island2] = p
	if err := writeMap(filepath.Join(g.SavesDir, "islands_progress.json"), all); err != nil {
		t.Fatal(err)
	}

	// 再次进岛（含切走再回来），不能把 5600 灌回去。
	if err := g.JoinIsland(Island1); err != nil {
		t.Fatal(err)
	}
	if err := g.JoinIsland(island2); err != nil {
		t.Fatal(err)
	}
	if n := num(obj(g.save("islands_progress.json")[island2])["metal"]); n != 0 {
		t.Fatalf("花光后重新进岛 metal=%d want 0（不能重发起始钢材）", n)
	}
}

// TestReturnToOldIslandKeepsRemainingMetal 锁住「只有解锁新岛才发」的另一半：
// 返回旧岛时既不能补发起始钢材，也不能把剩余钢材覆盖成资产值。
//
// 口令是「首次进入某岛」才发；已解锁过的岛再回去属于重访，
// 它的金属余额是玩家自己的账，必须原样保留（这里是 800，不是 5600、也不是补到 5600）。
func TestReturnToOldIslandKeepsRemainingMetal(t *testing.T) {
	const island2 = "88c1a83888ff9044cb35e481ae014b37"
	g, _ := raidTestStore(t, map[string]any{
		Island1: map[string]any{"survivors": 0, "metal": 0},
	})
	// 首次解锁 Island_2，随后在岛上花掉了大部分钢材，只剩 800。
	if err := g.JoinIsland(island2); err != nil {
		t.Fatal(err)
	}
	all := g.save("islands_progress.json")
	p := obj(all[island2])
	p["metal"] = 800
	all[island2] = p
	if err := writeMap(filepath.Join(g.SavesDir, "islands_progress.json"), all); err != nil {
		t.Fatal(err)
	}

	// 回 Island_1，再返回 Island_2。
	if err := g.JoinIsland(Island1); err != nil {
		t.Fatal(err)
	}
	if err := g.JoinIsland(island2); err != nil {
		t.Fatal(err)
	}
	if n := num(obj(g.save("islands_progress.json")[island2])["metal"]); n != 800 {
		t.Fatalf("返回旧岛后 metal=%d want 800（不补发、不重置）", n)
	}

	// 走 islands/my 兜底路径也不能动它：客户端不发 createJoin 时全靠这条。
	g.Island()
	if n := num(obj(g.save("islands_progress.json")[island2])["metal"]); n != 800 {
		t.Fatalf("islands/my 后 metal=%d want 800（兜底不能重复发）", n)
	}
}
