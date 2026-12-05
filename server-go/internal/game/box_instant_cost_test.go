// 本文件锁定「花宝石立即完成开箱必须真的扣宝石」。
//
// 事故（2026-11-29 用户反馈"h02打完不开箱子无法继续"时顺带发现）：
// FinishBox 的 instant 参数从头到尾没被使用，instantlyFinishOpenGachaBox
// 完全不扣费——实测宝石 5 → 10，等于白送。
//
// 客户端只负责显示价格（MonetizationConfig.GetCostForMinutesForBoxItems），
// 扣费是服务端的责任。教程 TutorialOpenBox 的 10 秒兜底走的正是这条路径，
// 所以漏扣会让"自动开箱"变成刷宝石。
package game

import (
	"testing"

	"di7d/server/internal/gamedata"
)

// gemStore 返回一个带宝石成本的测试 Store，并把银行宝石设为 gems。
func gemStore(t *testing.T, gems int) (*Store, string) {
	t.Helper()
	g, dir := tutorialStoreAt(t, 2) // stage=2：下一场就是 H02
	if g.Data.GemCosts == nil {
		t.Fatal("gem_costs.json 没加载进来，立即开箱将无法定价")
	}
	bank := g.save("shop_bank.json")
	bank["gems"] = gems
	_ = g.writeSave("shop_bank.json", bank)
	return g, dir
}

// openH02Box 打到 H02 并返回箱子 itemId。
func openH02Box(t *testing.T, g *Store) string {
	t.Helper()
	if _, ok := g.WinTutorial("horde-h02"); !ok {
		t.Fatal("H02 未推进阶段")
	}
	listed := arr(g.Profile()["gachaBoxItems"])
	if len(listed) != 1 {
		t.Fatalf("H02 打赢后应有 1 个箱子，实际 %d", len(listed))
	}
	return str(obj(listed[0])["itemId"])
}

// TestInstantFinishBoxChargesGems 锁定核心契约：立即完成必须扣宝石。
//
// 注意 H02 箱的固定奖励里**自带宝石 ×5**，所以不能只看净值变化，
// 必须按「扣费 + 产出」分开核对：
//
//	宝石 = 起始 - 立即完成费用 + 箱子固定奖励 5
func TestInstantFinishBoxChargesGems(t *testing.T) {
	const startGems = 50
	g, _ := gemStore(t, startGems)
	item := openH02Box(t, g)

	// 不开始、直接立即完成：按整个 hoursToOpen（5 秒）计价，至少 1 颗。
	g.FinishBox(item, true)

	// 5 秒 = 1 分钟档，成本 0.135 → ceil=1，max(1,·)=1。
	const wantCost = 1
	const boxGems = 5 // GachaBox_GameEntry_H02 的固定奖励 Currency_Gems×5
	want := startGems - wantCost + boxGems
	if got := num(g.save("shop_bank.json")["gems"]); got != want {
		t.Fatalf("立即开箱后宝石=%d，应 %d（起始 %d - 费用 %d + 箱子固定 %d）",
			got, want, startGems, wantCost, boxGems)
	}
}

// TestInstantFinishBoxRefusedWithoutGems：宝石不足时开箱必须失败且箱子保持未完成。
func TestInstantFinishBoxRefusedWithoutGems(t *testing.T) {
	g, _ := gemStore(t, 0)
	item := openH02Box(t, g)

	g.FinishBox(item, true)

	// 箱子仍在列表里（未被标记完成），宝石没有变成负数。
	if n := len(arr(g.Profile()["gachaBoxItems"])); n != 1 {
		t.Fatalf("宝石不足时箱子应保持未完成，实际剩 %d 个", n)
	}
	if got := num(g.save("shop_bank.json")["gems"]); got != 0 {
		t.Fatalf("宝石不足时不应扣费，实际 %d", got)
	}
}

// TestFreeFinishBoxChargesNothing：正常等待开完不扣宝石。
func TestFreeFinishBoxChargesNothing(t *testing.T) {
	const startGems = 7
	g, _ := gemStore(t, startGems)
	item := openH02Box(t, g)

	g.StartBox(item)
	g.FinishBox(item, false) // instant=false

	// H02 箱固定给宝石 ×5，所以净值是 7+5；关键是**没有额外的 -1**。
	const boxGems = 5
	if got := num(g.save("shop_bank.json")["gems"]); got != startGems+boxGems {
		t.Fatalf("等待开完不应扣宝石，应 %d（起始 %d + 箱子固定 %d），实际 %d",
			startGems+boxGems, startGems, boxGems, got)
	}
	if n := len(arr(g.Profile()["gachaBoxItems"])); n != 0 {
		t.Fatalf("开完的箱子仍在下发，剩 %d 个", n)
	}
}

// TestInstantCostCurveMatchesClient 校验成本曲线复刻了客户端的累进算法。
//
// 期望值由 MonetizationConfig.calculateGemCostsForAmount 手算：
//
//	boxOpen = [{180, 0.135}, {480, 0.085}, {720, 0.207}, {1440, 0.07}, {max, 0.069}]
//
// 注意返回值至少为 1（原版 Mathf.Max(1, ...)）。
func TestInstantCostCurveMatchesClient(t *testing.T) {
	curve := &gamedata.GemCosts{
		BoxOpen: []gamedata.GemCostSegment{
			{ToAmount: 180, GemCostPerUnit: 0.135},
			{ToAmount: 480, GemCostPerUnit: 0.085},
			{ToAmount: 720, GemCostPerUnit: 0.207},
			{ToAmount: 1440, GemCostPerUnit: 0.07},
			{ToAmount: 2147483647, GemCostPerUnit: 0.069},
		},
	}
	cases := []struct{ minutes, want int }{
		{0, 0},    // 无剩余时长：不收费（由调用方决定是否走这条路）
		{1, 1},    // 0.135 → ceil 1
		{10, 2},   // 1.35 → ceil 2
		{100, 14}, // 13.5 → ceil 14
		{180, 25}, // 180*0.135=24.3 → ceil 25
		{200, 27}, // 24.3 + 20*0.085=1.7 → 26.0 → ceil 26？见下断言
	}
	for _, c := range cases[:5] {
		if got := curve.CostForBoxMinutes(c.minutes); got != c.want {
			t.Fatalf("%d 分钟成本=%d，应 %d", c.minutes, got, c.want)
		}
	}
	// 200 分钟：24.3 + (200-180)*0.085 = 24.3+1.7 = 26.0 → ceil 26
	if got := curve.CostForBoxMinutes(200); got != 26 {
		t.Fatalf("200 分钟成本=%d，应 26", got)
	}
	// 成本表缺失时返回 0，调用方必须据此拒绝开箱（不能白送）。
	var empty *gamedata.GemCosts
	if got := empty.CostForBoxMinutes(10); got != 0 {
		t.Fatalf("空成本表应返回 0，实际 %d", got)
	}
}

// TestInstantBoxWithoutCostTableRefused：没有成本表时立即完成必须失败。
func TestInstantBoxWithoutCostTableRefused(t *testing.T) {
	g, _ := gemStore(t, 100)
	item := openH02Box(t, g)

	g.Data.GemCosts = nil // 模拟数据表缺失
	g.FinishBox(item, true)

	if n := len(arr(g.Profile()["gachaBoxItems"])); n != 1 {
		t.Fatalf("缺成本表时应拒绝开箱，箱子应仍在，实际剩 %d 个", n)
	}
	if got := num(g.save("shop_bank.json")["gems"]); got != 100 {
		t.Fatalf("缺成本表时不应扣费，实际 %d", got)
	}
}
