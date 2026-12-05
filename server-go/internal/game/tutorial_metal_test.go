package game

import (
	"os"
	"path/filepath"
	"testing"
)

// TestTutorialMetalMatchesGrant 锁定教程岛金属的两个口径必须一致：
// Profile 折算用的 tutorialHordeMetals 与 WinTutorial 实际发放的量。
//
// 这两处一旦分叉，客户端显示的金属余额与背包里到账的金属会对不上，
// 表现为「H01 打完应该拿到 900，界面却还是 0」——H02 要求建造路障
// （200 金属），于是新手引导卡在第二步再也走不下去。
func TestTutorialMetalMatchesGrant(t *testing.T) {
	// H01..H04 发金属，H05..H07 不发（原版如此）。
	want := map[int]int{1: 900, 2: 1000, 3: 1400, 4: 500}
	for stage := 1; stage <= 7; stage++ {
		if got := tutorialHordeMetals[stage]; got != want[stage] {
			t.Fatalf("stage=%d 金属=%d want %d", stage, got, want[stage])
		}
	}
}

// TestTutorialMetalAccumulatesByStage 确认金属按"已打完的场数"累加。
//
// stage 语义：`stage = N` 表示下一场打 H_N、已打完 H01..H(N-1)。
// 初始 stage=0，打完 H01 后 WinTutorial 直接写回 stage=2——**stage=1 不会出现**。
//
// 真值佐证（docs/数值/数值核对报告.md §4.5）：H01 胜利后显示 900，
// 「路障 200 + 自动炮塔 700 = 900 恰好把 H01 的 900 花到 0」。
// 若把 H02 的 1000 也提前算进来（旧 bug），花掉 900 后还剩 1000，不会归零。
func TestTutorialMetalAccumulatesByStage(t *testing.T) {
	cases := []struct{ stage, want int }{
		{0, 0},    // 未开始：下一场 H01
		{1, 0},    // 不会出现的中间态，保守按"无已打完"处理
		{2, 900},  // 已打完 H01，下一场 H02
		{3, 1900}, // 已打完 H01,H02，下一场 H03
		{4, 3300}, // 已打完 H01..H03，下一场 H04
		{5, 3800}, // 已打完 H01..H04，下一场 H05（H05 起不发金属）
		{7, 3800}, // 打完 H06，下一场 H07
		{8, 3800}, // 全部打完
	}
	for _, c := range cases {
		// 用空 def 走硬编码兜底路径：本表验证的是兜底值，
		// 数据表路径由 TestTutorialMetalFollowsDataTable 单独覆盖。
		v := &profileView{def: map[string]any{}}
		if got := v.tutorialMetalThrough(c.stage); got != c.want {
			t.Fatalf("stage=%d 累计金属=%d want %d", c.stage, got, c.want)
		}
	}
}

// TestTutorialProfileShowsMetal 是端到端回归：全新教程账号打完 H01 后，
// Profile 里的金属必须够造第一座路障（trap_build_costs.json 里 Barricade=200）。
//
// 曾经 metalAmount 对教程岛硬编码返回 0，H01 的 900 金属只写进了 shop_bank
// 却没人读，客户端于是永远显示 0，H02 建造必然失败。
func TestTutorialProfileShowsMetal(t *testing.T) {
	root := "../../../server"
	if _, err := os.Stat(root); err != nil {
		t.Skip("workspace server data not available")
	}
	tmp := t.TempDir()
	g := MustNew(root, tmp)
	if err := writeMap(filepath.Join(tmp, "current_island.json"),
		map[string]any{"configId": TutorialIsland}); err != nil {
		t.Fatal(err)
	}
	// stage=2 = 已打完 H01（H01 给 900），下一场是 H02。
	if err := writeMap(filepath.Join(tmp, "island_state.json"),
		map[string]any{"stage": 2}); err != nil {
		t.Fatal(err)
	}
	inv := g.profileInventory()
	it := inv.itemMap(MetalGUID)
	if it == nil {
		t.Fatal("档案里没有金属条目")
	}
	metal := num(it["amount"])
	if metal != 900 {
		t.Fatalf("打完 H01 后金属=%d want 900", metal)
	}
	if cost := g.trapBuildCost(barricadeGUID); metal < cost {
		t.Fatalf("金属 %d 不够造路障（需要 %d），H02 会卡死", metal, cost)
	}
}

// TestTutorialMetalSpendPersists 确认建造花费会从折算余额里扣掉：
// 否则每次拉 Profile 都把花掉的金属算回来，等于无限金属。
func TestTutorialMetalSpendPersists(t *testing.T) {
	root := "../../../server"
	if _, err := os.Stat(root); err != nil {
		t.Skip("workspace server data not available")
	}
	tmp := t.TempDir()
	g := MustNew(root, tmp)
	if err := writeMap(filepath.Join(tmp, "current_island.json"),
		map[string]any{"configId": TutorialIsland}); err != nil {
		t.Fatal(err)
	}
	// stage=2 = 已打完 H01（H01 给 900），下一场是 H02；H02 正是要造路障的那一关。
	// 注意 stage=1 表示"无已打完"，写 1 会得到 0 金属。
	if err := writeMap(filepath.Join(tmp, "island_state.json"),
		map[string]any{"stage": 2}); err != nil {
		t.Fatal(err)
	}
	// 模拟已经造过一座路障（metalPaid 记在 camp_items）。
	campLoc := "967a113b-23c2-4fcf-8923-51cce945c5fb"
	if err := writeMap(filepath.Join(tmp, "camp_items.json"), map[string]any{
		campLoc: []any{map[string]any{
			"itemId": "camp-x", "configId": barricadeGUID, "level": 1,
			"metalPaid": 200, "island": TutorialIsland,
		}},
	}); err != nil {
		t.Fatal(err)
	}
	inv := g.profileInventory()
	if metal := num(inv.itemMap(MetalGUID)["amount"]); metal != 700 {
		t.Fatalf("造完路障后金属=%d want 700（900-200）", metal)
	}
}

// barricadeGUID 是教程 H02 要造的路障（trap_build_costs.json 里 metal=200）。
const barricadeGUID = "051b073c8e8a6214fb34382e9271e37e"
