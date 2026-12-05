// 本文件锁定「营地设施升级需要时间」这条契约。
//
// 事故（2026-11-29 用户反馈"建筑升级需要一定时间，结果直接升级了"）：
// 两个地方都把 runningJob 写死成 nil——
//
//	· camp.go 的 BoostCamp 直接 boostLevel++，从不挂任务；
//	· profile_sections.go 的 campItems() 下发时恒置 runningJob: nil。
//
// 客户端 BaseGameItem.IsUpgrading => RunningJob != null && StartUpgradeTime.HasValue，
// 完成时刻 = StartUpgradeTime + CalculateFinishTime(this)，
// 对营地物品取 BoostUpgradeConfigs[Rarity].FinishTimeInMinutes
// （普通/稀有/史诗/传说 = 30/60/120/240 分钟，见 server/camp_upgrade.json）。
// runningJob 恒 nil 时客户端认为没有升级任务，于是「点一下就好了」。
package game

import (
	"testing"
	"time"
)

// boostTestStore 返回一个带营地升级配置、金属充足、已放好一台炮塔的 Store。
func boostTestStore(t *testing.T) (*Store, string) {
	t.Helper()
	g, _ := tutorialStoreAt(t, 0)
	if g.Data.CampUpgrades == nil {
		t.Fatal("camp_upgrade.json 没加载进来，升级将无法定时长")
	}
	// 金属给足（BoostCamp 固定扣 100）。
	all := g.save("islands_progress.json")
	cfg := g.CurrentIsland()
	p := obj(all[cfg])
	p["metal"] = 5000
	all[cfg] = p
	_ = g.writeSave("islands_progress.json", all)

	// 确保有一台炮塔摆件（教程岛预置）。
	g.ensureTutorialStarterTraps()
	for _, v := range arr(g.save("camp_items.json")[tutorialScene]) {
		if id := str(obj(v)["itemId"]); id != "" {
			return g, id
		}
	}
	t.Fatal("没有找到营地摆件")
	return nil, ""
}

// TestBoostCampStartsTimedJob 锁定：升级只挂任务，不立刻加等级。
func TestBoostCampStartsTimedJob(t *testing.T) {
	g, item := boostTestStore(t)

	before := g.campItemOf(item)
	if got := num(before["boostLevel"]); got != 0 {
		t.Fatalf("初始 boostLevel=%d，期望 0", got)
	}

	res := g.BoostCamp(item, false)
	if res["error"] != nil {
		t.Fatalf("BoostCamp 失败：%v", res["error"])
	}

	after := g.campItemOf(item)
	// 关键：等级**不能**立刻变。
	if got := num(after["boostLevel"]); got != 0 {
		t.Fatalf("升级刚开始 boostLevel 就变成 %d——升级必须等计时结束", got)
	}
	job := obj(after["runningJob"])
	if job == nil {
		t.Fatal("BoostCamp 没有挂 runningJob，客户端会认为升级立即完成")
	}
	if str(job["startTime"]) == "" {
		t.Fatal("runningJob 缺 startTime，客户端算不出完成时刻")
	}
	if got := num(job["targetLevel"]); got != 1 {
		t.Fatalf("targetLevel=%d，期望 1", got)
	}
}

// TestCampItemsExposeRunningJob 锁定：下发的 runningJob 必须原样透出。
//
// 这条最容易漏：即使存档里挂了任务，只要 campItems() 写死 nil，
// 客户端看到的还是"没有升级任务"。
func TestCampItemsExposeRunningJob(t *testing.T) {
	g, item := boostTestStore(t)
	if res := g.BoostCamp(item, false); res["error"] != nil {
		t.Fatalf("BoostCamp 失败：%v", res["error"])
	}

	found := false
	for _, v := range arr(g.Profile()["campItems"]) {
		e := obj(v)
		if str(e["itemId"]) != item {
			continue
		}
		found = true
		if e["runningJob"] == nil {
			t.Fatal("profile.campItems 里 runningJob 为 null——客户端会认为没有升级任务")
		}
		if num(obj(e["runningJob"])["targetLevel"]) != 1 {
			t.Fatalf("下发 targetLevel=%v，期望 1", obj(e["runningJob"])["targetLevel"])
		}
	}
	if !found {
		t.Fatal("profile.campItems 里找不到该摆件")
	}
}

// TestBoostCampFinishesAfterDuration 锁定：到点后等级才 +1、任务被清掉。
func TestBoostCampFinishesAfterDuration(t *testing.T) {
	g, item := boostTestStore(t)
	if res := g.BoostCamp(item, false); res["error"] != nil {
		t.Fatalf("BoostCamp 失败：%v", res["error"])
	}

	rarity := g.itemRarity(str(obj(g.campItemOf(item))["configId"]))
	minutes := g.Data.CampUpgrades.FinishMinutes(rarity)
	if minutes <= 0 {
		t.Fatalf("稀有度 %d 没有升级时长配置", rarity)
	}

	// 还没到点：等级不变、任务还在。
	g.WithClock(func() time.Time { return time.Now().Add(time.Duration(minutes-1) * time.Minute) })
	if changed := g.finishCampUpgrades(); changed {
		t.Fatal("未到点就结算了升级")
	}
	if got := num(g.campItemOf(item)["boostLevel"]); got != 0 {
		t.Fatalf("未到点 boostLevel 已变成 %d", got)
	}

	// 到点：等级 +1、任务清掉。
	g.WithClock(func() time.Time { return time.Now().Add(time.Duration(minutes+1) * time.Minute) })
	if changed := g.finishCampUpgrades(); !changed {
		t.Fatal("到点后没有结算升级")
	}
	done := g.campItemOf(item)
	if got := num(done["boostLevel"]); got != 1 {
		t.Fatalf("到点后 boostLevel=%d，期望 1", got)
	}
	if done["runningJob"] != nil {
		t.Fatal("结算后 runningJob 应被清掉")
	}
}

// TestCancelCampClearsRunningJob 锁定：取消后任务真的没了。
func TestCancelCampClearsRunningJob(t *testing.T) {
	g, item := boostTestStore(t)
	if res := g.BoostCamp(item, false); res["error"] != nil {
		t.Fatalf("BoostCamp 失败：%v", res["error"])
	}
	g.CancelCamp(item)
	if job := g.campItemOf(item)["runningJob"]; job != nil {
		t.Fatalf("取消后 runningJob 仍为 %v——进度条会继续走到完成", job)
	}
	if got := num(g.campItemOf(item)["boostLevel"]); got != 0 {
		t.Fatalf("取消后 boostLevel=%d，期望 0（取消不升级）", got)
	}
}

// TestBoostCampRejectsDuplicateAndMaxLevel 锁定两个拒绝分支。
func TestBoostCampRejectsDuplicateAndMaxLevel(t *testing.T) {
	g, item := boostTestStore(t)
	if res := g.BoostCamp(item, false); res["error"] != nil {
		t.Fatalf("首次 BoostCamp 失败：%v", res["error"])
	}
	// 同一件设施不能重复开始。
	if res := g.BoostCamp(item, false); res["error"] == nil {
		t.Fatal("重复开始升级没有被拒绝")
	}

	// 直接把等级顶到上限，验证 maxLevel 拒绝。
	camp := g.save("camp_items.json")
	for _, v := range arr(camp[tutorialScene]) {
		e := obj(v)
		if str(e["itemId"]) == item {
			e["boostLevel"] = g.Data.CampUpgrades.MaxLevel()
			e["runningJob"] = nil
		}
	}
	_ = g.writeSave("camp_items.json", camp)
	if res := g.BoostCamp(item, false); res["error"] == nil {
		t.Fatal("已达上限仍允许升级")
	}
}

// campItemOf 返回 camp_items.json 里指定 itemId 的条目。
func (s *Store) campItemOf(item string) map[string]any {
	for _, v := range s.save("camp_items.json") {
		for _, x := range arr(v) {
			if e := obj(x); str(e["itemId"]) == item {
				return e
			}
		}
	}
	return map[string]any{}
}

// TestCampUpgradeTimesMatchClient 锁定时长表与原版一致。
func TestCampUpgradeTimesMatchClient(t *testing.T) {
	g := MustNew(boxTestRoot(t), t.TempDir())
	up := g.Data.CampUpgrades
	if up == nil {
		t.Fatal("camp_upgrade.json 没加载")
	}
	// 原版 MetaGameGlobalConfig.BoostUpgradeConfigs 实测值。
	want := map[int]float64{0: 30, 1: 60, 2: 120, 3: 240}
	for rarity, minutes := range want {
		if got := up.FinishMinutes(rarity); got != minutes {
			t.Fatalf("稀有度 %d 升级时长=%v 分钟，原版是 %v", rarity, got, minutes)
		}
	}
	if got := up.MaxLevel(); got != 2 {
		t.Fatalf("MaxBoostLevel=%d，原版是 2", got)
	}
}
