// 本文件锁定「教程期可免费立即完成营地升级」。
//
// 事故（2026-11-29 用户反馈"无法免费跳过"）：
// 客户端 RequestQuickFinishCampItem → BoostCampItem(isInstantFinish: true)，
// 但服务端 native 层只解析 itemId、完全忽略 instantFinish，
// BoostCamp 也只有挂任务一条路。于是客户端点了"免费跳过"，
// 服务端却当成"再开始一次升级"（或直接 busy/affordable 拒绝）。
//
// 客户端的免费额度判定（PlayerProfile.CheckIfCanReqQuickFinishCampItem）：
//
//	if (item.IsUpgrading && !Costs.IsAffordable())
//	    if (Tutorial.IsTutorialActive) {
//	        used = ServerSavegame.GetInt("FreeBoostsUsed", 0)
//	        if (used < GlobalTutorialConfig.FreeInstantBoostCount /* =1 */)
//	            → NoError（免费完成）
//	    }
//
// 即：免费额度只在「升级进行中 + 宝石不够」时生效，额度记在 clientSavegame
// 的 FreeBoostsUsed 上，服务端必须与客户端同一本账。
package game

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

// boostAndStart 在教程岛放好一台设施并开始计时升级，返回 itemId。
func boostAndStart(t *testing.T, g *Store) string {
	t.Helper()
	_, item := func() (*Store, string) { return g, firstCampItem(t, g) }()
	if res := g.BoostCamp(item, false); res["error"] != nil {
		t.Fatalf("开始升级失败：%v", res["error"])
	}
	return item
}

// firstCampItem 返回第一个营地摆件的 itemId。
func firstCampItem(t *testing.T, g *Store) string {
	t.Helper()
	for _, v := range arr(g.save("camp_items.json")[tutorialScene]) {
		if id := str(obj(v)["itemId"]); id != "" {
			return id
		}
	}
	t.Fatal("没有营地摆件")
	return ""
}

// TestFreeInstantBoostCompletesUpgrade 锁定：教程期 instant 能免费完成升级。
func TestFreeInstantBoostCompletesUpgrade(t *testing.T) {
	g, _ := boostTestStore(t)
	item := boostAndStart(t, g)

	// 确认现在处于升级中。
	if g.campItemOf(item)["runningJob"] == nil {
		t.Fatal("升级没有开始")
	}
	gemsBefore := num(g.save("shop_bank.json")["gems"])

	// instantFinish=true：应立即完成，且**不扣宝石**（教程免费额度）。
	if res := g.BoostCamp(item, true); res["error"] != nil {
		t.Fatalf("免费立即完成失败：%v", res["error"])
	}

	after := g.campItemOf(item)
	if got := num(after["boostLevel"]); got != 1 {
		t.Fatalf("立即完成后 boostLevel=%d，期望 1", got)
	}
	if after["runningJob"] != nil {
		t.Fatal("立即完成后 runningJob 应被清掉")
	}
	if got := num(g.save("shop_bank.json")["gems"]); got != gemsBefore {
		t.Fatalf("教程免费额度内不应扣宝石：%d → %d", gemsBefore, got)
	}
	// 额度要用掉一次。
	if used := num(g.savegameData()[FreeBoostsUsedKey]); used != 1 {
		t.Fatalf("FreeBoostsUsed=%v，期望 1", used)
	}
}

// TestFreeInstantBoostOnlyOnce 锁定：额度只有 1 次，第二次必须扣宝石。
func TestFreeInstantBoostOnlyOnce(t *testing.T) {
	g, _ := boostTestStore(t)
	// 预先把额度用掉。
	sg := g.savegameData()
	sg[FreeBoostsUsedKey] = freeInstantBoostCount
	g.writeSavegameData(sg)

	item := boostAndStart(t, g)
	// 给足宝石，让"扣宝石"这条路能走通。
	bank := g.save("shop_bank.json")
	bank["gems"] = 100
	_ = g.writeSave("shop_bank.json", bank)

	if res := g.BoostCamp(item, true); res["error"] != nil {
		t.Fatalf("额度用尽后应立即完成（扣宝石）：%v", res["error"])
	}
	if got := num(g.campItemOf(item)["boostLevel"]); got != 1 {
		t.Fatalf("boostLevel=%d，期望 1", got)
	}
	// 必须扣了宝石。
	if got := num(g.save("shop_bank.json")["gems"]); got >= 100 {
		t.Fatalf("额度用尽后应立即完成要扣宝石：100 → %d", got)
	}
	// 额度不能被继续累加。
	if used := num(g.savegameData()[FreeBoostsUsedKey]); used != freeInstantBoostCount {
		t.Fatalf("FreeBoostsUsed=%v，应保持 %d", used, freeInstantBoostCount)
	}
}

// TestInstantBoostWithoutGemsFails 锁定：非教程岛且宝石不足时必须失败。
func TestInstantBoostWithoutGemsFails(t *testing.T) {
	g, _ := boostTestStore(t)
	item := boostAndStart(t, g)

	// 把岛切成常规岛（非教程），额度失效。
	if err := os.WriteFile(filepath.Join(g.SavesDir, "current_island.json"),
		[]byte(`{"configId":"32d076732bc8f2a4ea70fffb3bb9b936"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	g2 := MustNew(boxTestRoot(t), g.SavesDir)
	// 宝石清零。
	bank := g2.save("shop_bank.json")
	bank["gems"] = 0
	_ = g2.writeSave("shop_bank.json", bank)

	// 该摆件在教程岛布局里，换岛后仍能按 itemId 找到。
	if res := g2.BoostCamp(item, true); res["error"] == nil {
		t.Fatal("非教程岛 + 宝石 0 时立即完成应失败")
	}
}

// TestInstantBoostDoesNotDoubleChargeMetal 锁定：已有 runningJob 时立即完成不再扣金属。
func TestInstantBoostDoesNotDoubleChargeMetal(t *testing.T) {
	g, _ := boostTestStore(t)
	item := boostAndStart(t, g)

	before := num(obj(g.save("islands_progress.json")[g.CurrentIsland()])["metal"])
	if res := g.BoostCamp(item, true); res["error"] != nil {
		t.Fatalf("立即完成失败：%v", res["error"])
	}
	after := num(obj(g.save("islands_progress.json")[g.CurrentIsland()])["metal"])
	if after != before {
		t.Fatalf("升级进行中立即完成不应再扣金属：%v → %v", before, after)
	}
}

// TestInstantBoostDirectlyWithoutRunningJob 锁定：没有 runningJob 时也能一键买满。
//
// 客户端也可能在没有进行中升级时点"立即完成"（直接买一级），
// 这时服务端要先扣金属再立即完成。
func TestInstantBoostDirectlyWithoutRunningJob(t *testing.T) {
	g, _ := boostTestStore(t)
	item := firstCampItem(t, g)

	before := num(obj(g.save("islands_progress.json")[g.CurrentIsland()])["metal"])
	if res := g.BoostCamp(item, true); res["error"] != nil {
		t.Fatalf("直接立即完成失败：%v", res["error"])
	}
	if got := num(g.campItemOf(item)["boostLevel"]); got != 1 {
		t.Fatalf("boostLevel=%d，期望 1", got)
	}
	after := num(obj(g.save("islands_progress.json")[g.CurrentIsland()])["metal"])
	if after >= before {
		t.Fatalf("直接立即完成应扣金属：%v → %v", before, after)
	}
}

// TestInstantBoostRespectsMaxLevel 锁定：满级时立即完成要被拒。
func TestInstantBoostRespectsMaxLevel(t *testing.T) {
	g, _ := boostTestStore(t)
	item := firstCampItem(t, g)

	camp := g.save("camp_items.json")
	for _, v := range arr(camp[tutorialScene]) {
		e := obj(v)
		if str(e["itemId"]) == item {
			e["boostLevel"] = g.Data.CampUpgrades.MaxLevel()
		}
	}
	_ = g.writeSave("camp_items.json", camp)

	if res := g.BoostCamp(item, true); res["error"] == nil {
		t.Fatal("满级仍允许立即完成")
	}
}

// TestFreeBoostKeyMatchesClient 锁定存档键名与客户端一致。
//
// 客户端 PlayerProfile.KeyFreeInstantBoostsUsed = "FreeBoostsUsed"；
// 写错键名等于额度永远用不掉（或永远用不完）。
func TestFreeBoostKeyMatchesClient(t *testing.T) {
	if FreeBoostsUsedKey != "FreeBoostsUsed" {
		t.Fatalf("FreeBoostsUsedKey=%q，客户端期望 \"FreeBoostsUsed\"", FreeBoostsUsedKey)
	}
}

// TestFinishCampUpgradesIgnoresInstantJobs 确认计时结算与立即完成互不干扰。
func TestFinishCampUpgradesIgnoresInstantJobs(t *testing.T) {
	g, _ := boostTestStore(t)
	item := boostAndStart(t, g)

	// 立即完成后再跑一次到期结算，不应把等级又 +1。
	if res := g.BoostCamp(item, true); res["error"] != nil {
		t.Fatalf("立即完成失败：%v", res["error"])
	}
	g.WithClock(func() time.Time { return time.Now().Add(24 * time.Hour) })
	g.finishCampUpgrades()
	if got := num(g.campItemOf(item)["boostLevel"]); got != 1 {
		t.Fatalf("结算把等级又加了一次：boostLevel=%d，期望 1", got)
	}
}
