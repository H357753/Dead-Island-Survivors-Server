// 本文件锁定「三条宝石成本曲线各管一件事，不能混用」。
//
// 事故（2026-11-29 用户反馈"UI 显示跳过需要 10 宝石，结果只扣了 5"）：
// 服务端把营地升级的定价错用了宝箱曲线。两条曲线差一倍：
//
//	campUpgrade: 30min × 0.333 ≈ 9.99 → ceil 10   ← UI 显示的就是这个
//	boxOpen:     30min × 0.135 ≈ 4.05 → ceil 5    ← 服务端错扣的
//
// 客户端的三个入口（MonetizationConfig）：
//
//	GetCostForMinutesForBoxItems        → 宝箱立即开启
//	GetCostForMinutesForInventoryItems  → 背包物品升级
//	GetCostForMinutesForCampItems       → 营地设施升级
//
// 服务端必须一一对应，否则「UI 价格」与「实扣」对不上。
package game

import (
	"testing"

	"di7d/server/internal/gamedata"
)

// realGemCosts 从真实数据表构造，避免测试与线上曲线脱节。
func realGemCosts(t *testing.T) *gamedata.GemCosts {
	t.Helper()
	g := MustNew(boxTestRoot(t), t.TempDir())
	if g.Data.GemCosts == nil {
		t.Fatal("gem_costs.json 没加载")
	}
	return g.Data.GemCosts
}

// TestCampUpgradeCostUsesCampCurve 锁定营地升级必须用 campUpgrade 曲线。
//
// 这条是本次事故的直接回归测试：30 分钟的普通稀有度设施，
// UI 显示 10 颗，服务端也必须扣 10 颗。
func TestCampUpgradeCostUsesCampCurve(t *testing.T) {
	costs := realGemCosts(t)

	// 原版 campUpgrade = [{60, 0.333}, {max, 0.1}]
	// 30min → 30*0.333 = 9.99 → ceil 10
	if got := costs.CostForCampMinutes(30); got != 10 {
		t.Fatalf("30 分钟营地升级=%d 颗，UI 显示 10 颗（campUpgrade 曲线）", got)
	}
	// 60min → 60*0.333 = 19.98 → ceil 20
	if got := costs.CostForCampMinutes(60); got != 20 {
		t.Fatalf("60 分钟营地升级=%d 颗，应为 20", got)
	}
	// 120min → 60*0.333 + 60*0.1 = 19.98+6 = 25.98 → ceil 26
	if got := costs.CostForCampMinutes(120); got != 26 {
		t.Fatalf("120 分钟营地升级=%d 颗，应为 26", got)
	}
	// 240min → 19.98 + 180*0.1 = 37.98 → ceil 38
	if got := costs.CostForCampMinutes(240); got != 38 {
		t.Fatalf("240 分钟营地升级=%d 颗，应为 38", got)
	}
}

// TestCurvesAreNotInterchangeable 锁定三条曲线确实不同，防止有人图省事合成一个。
func TestCurvesAreNotInterchangeable(t *testing.T) {
	costs := realGemCosts(t)
	const minutes = 30

	camp := costs.CostForCampMinutes(minutes)
	box := costs.CostForBoxMinutes(minutes)
	inv := costs.CostForInventoryMinutes(minutes)

	if camp == box {
		t.Fatalf("30 分钟的 campUpgrade(%d) 与 boxOpen(%d) 相等——"+
			"若数据变了请确认不是把两条曲线接反了", camp, box)
	}
	// 事故当时的形态：营地该收 10，宝箱曲线只收 5。
	if camp != 10 {
		t.Fatalf("30 分钟营地升级应为 10 颗，实际 %d", camp)
	}
	if box != 5 {
		t.Fatalf("30 分钟宝箱开启应为 5 颗，实际 %d", box)
	}
	_ = inv // 背包升级曲线此处只确保不 panic
}

// TestBoxCostUsesBoxCurve 锁定宝箱开启仍用 boxOpen 曲线（别被顺手改错）。
func TestBoxCostUsesBoxCurve(t *testing.T) {
	costs := realGemCosts(t)
	// boxOpen 首段 [{180, 0.135}]：1 分钟 → 0.135 → ceil 1（下限 1）
	if got := costs.CostForBoxMinutes(1); got != 1 {
		t.Fatalf("1 分钟宝箱=%d，应为 1（下限）", got)
	}
	// 10 分钟 → 1.35 → ceil 2
	if got := costs.CostForBoxMinutes(10); got != 2 {
		t.Fatalf("10 分钟宝箱=%d，应为 2", got)
	}
	// 180 分钟 → 24.3 → ceil 25
	if got := costs.CostForBoxMinutes(180); got != 25 {
		t.Fatalf("180 分钟宝箱=%d，应为 25", got)
	}
}

// TestInstantCampUpgradeChargesCampCurve 端到端锁定：立即完成扣的是营地曲线价。
//
// 把宝石设成 9（不够 10）→ 必须失败；
// 设成 10（刚好）→ 必须成功且扣到 0。
// 这条能同时抓住「用错曲线」（9 就够）与「不扣费」两种退化。
func TestInstantCampUpgradeChargesCampCurve(t *testing.T) {
	// 先确认 30 分钟的价是 10。
	costs := realGemCosts(t)
	price := costs.CostForCampMinutes(30)
	if price != 10 {
		t.Fatalf("前置条件不成立：30 分钟营地升级价=%d，期望 10", price)
	}

	t.Run("宝石差一颗要失败", func(t *testing.T) {
		g, _ := boostTestStore(t)
		item := firstCampItem(t, g)
		// 用掉免费额度，强制走扣宝石路径。
		sg := g.savegameData()
		sg[FreeBoostsUsedKey] = freeInstantBoostCount
		g.writeSavegameData(sg)
		bank := g.save("shop_bank.json")
		bank["gems"] = price - 1
		_ = g.writeSave("shop_bank.json", bank)

		if res := g.BoostCamp(item, true); res["error"] == nil {
			t.Fatalf("宝石 %d 颗（价 %d）应立即完成失败——"+
				"能成功说明用错了曲线（宝箱曲线只要 5 颗）", price-1, price)
		}
		if got := num(g.campItemOf(item)["boostLevel"]); got != 0 {
			t.Fatalf("失败后 boostLevel 不应变化，实际 %d", got)
		}
	})

	t.Run("宝石刚好要成功", func(t *testing.T) {
		g, _ := boostTestStore(t)
		item := firstCampItem(t, g)
		sg := g.savegameData()
		sg[FreeBoostsUsedKey] = freeInstantBoostCount
		g.writeSavegameData(sg)
		bank := g.save("shop_bank.json")
		bank["gems"] = price
		_ = g.writeSave("shop_bank.json", bank)

		if res := g.BoostCamp(item, true); res["error"] != nil {
			t.Fatalf("宝石 %d 颗（价 %d）应立即完成成功：%v", price, price, res["error"])
		}
		if got := num(g.save("shop_bank.json")["gems"]); got != 0 {
			t.Fatalf("应扣光 %d 颗，剩余 %d", price, got)
		}
		if got := num(g.campItemOf(item)["boostLevel"]); got != 1 {
			t.Fatalf("boostLevel=%d，期望 1", got)
		}
	})
}
