// 本文件覆盖「宝箱只有一本账」这一契约：教程箱与普通箱都只存在于 boxes.json。
//
// 事故（2026-11-28）：
//
//	· 进岛后看到「自动获得一堆宝箱」——同一场胜利在下发时出现多个箱子；
//	· 出现「并不存在的箱子」——列表里有箱子，点开始却改不到任何实例。
//
// 根因是两本账：WinTutorial 通过 grantRewards 写 boxes.json 真实例，
// 同时 gachaBoxes() 又用硬编码的 tutorialBoxes() + box_state.json 展开一份幽灵箱。
package game

import (
	"os"
	"path/filepath"
	"testing"
)

// TestTutorialWinReturnsRewards 锁定"教程胜利必须把奖励回填给结算面板"。
//
// 事故（2026-11-29 用户反馈）：H02 打赢后宝箱"直接刷新出来"，没有正常结算过程。
// 根因是 WinHorde 走教程分支时固定传 `battlePayload([]any{})`：
// 箱子确实被 grantRewards 写进了 boxes.json，但响应里的
// itemRewardResponse.rewardItems 是空的——客户端结算面板读它决定显示什么，
// 空数组就整块不显示，看起来像凭空多出一个箱子。
func TestTutorialWinReturnsRewards(t *testing.T) {
	g := tutorialStore(t, 0)

	// H01 只有金属：奖励清单里必须有那 900 金属。
	// 结算面板靠 itemConfigId/amount 展示，字段名与 rewardViews 一致。
	if _, ok := g.WinTutorial("horde-a79b32a4"); !ok {
		t.Fatal("H01 未推进")
	}
	// H02 有箱子+金属+金币，逐项核对必须非空且含箱子。
	payload := g.WinHorde("horde-h02", 10)
	items := arr(obj(payload["itemRewardResponse"])["rewardItems"])
	if len(items) == 0 {
		t.Fatal("H02 胜利响应里 rewardItems 为空——客户端结算面板会整块不显示，表现为宝箱凭空刷新")
	}
	var sawBox, sawMetal, sawCoin bool
	for _, v := range items {
		id := str(obj(v)["itemConfigId"])
		switch id {
		case "ada0c85e89e59c34e807174089095248":
			sawBox = true
		case MetalGUID:
			sawMetal = true
		case CoinGUID:
			sawCoin = true
		}
	}
	if !sawBox {
		t.Fatalf("结算里没有 H02 箱子，实际 %v", items)
	}
	if !sawMetal || !sawCoin {
		t.Fatalf("结算里缺少金属或金币，实际 %v", items)
	}
}

// TestTutorialWinRewardsMatchConfig 锁定"结算面板显示的 == 配置表里的"。
//
// 面板改 islands.json 的 tutorialStages[].rewards 后，结算面板必须跟着变，
// 否则会出现"界面写着给 1400、实际也给 1400，但结算弹窗显示 900"的错位。
//
// 比较对象必须是**数据表**（islands.json 的 tutorialStages），不是硬编码的
// tutorialFixedRewards：后者只是数据表缺失时的兜底。早先这里比的是兜底表，
// 于是面板把 H02 金币从 50 改成别的值后，这条测试反而会拦住正确的行为。
func TestTutorialWinRewardsMatchConfig(t *testing.T) {
	g := tutorialStore(t, 0)
	_, _ = g.WinTutorial("horde-a79b32a4") // 推到 H02
	payload := g.WinHorde("horde-h02", 5)

	// H02 = tutorialStages[1]（下标 1，对应第 2 关）。
	list := tutorialMissionsOf(obj(g.islandDefs()[TutorialIsland]))
	if len(list) < 2 {
		t.Fatalf("tutorialStages 只有 %d 条，无法核对 H02", len(list))
	}
	want := list[1].rewards
	if len(want) == 0 {
		t.Fatal("数据表里 H02 的 rewards 为空")
	}

	items := arr(obj(payload["itemRewardResponse"])["rewardItems"])
	got := map[string]int{}
	for _, v := range items {
		e := obj(v)
		got[str(e["itemConfigId"])] = num(e["amount"])
	}
	for _, w := range want {
		if got[w.GUID] != w.Amount {
			t.Fatalf("物品 %s 结算=%d 配置=%d（结算必须与 islands.json 的 tutorialStages 一致）",
				w.GUID, got[w.GUID], w.Amount)
		}
	}
}

// TestTutorialBoxSingleLedger 锁定：打赢多少场，boxes.json 里就有多少个实例。
//
// 不允许再出现第二套账（box_state.json 的 done/started 标记）。
func TestTutorialBoxSingleLedger(t *testing.T) {
	g, dir := tutorialStoreAt(t, 0)

	// 依次打完 H01..H03，H01 无箱，H02/H03 各 1 个。
	for _, horde := range []string{"horde-a79b32a4", "horde-h02", "horde-h03"} {
		if _, ok := g.WinTutorial(horde); !ok {
			t.Fatalf("%s 未推进阶段", horde)
		}
	}

	instances := arr(g.save("boxes.json")["instances"])
	if len(instances) != 2 {
		t.Fatalf("打完 H01-H03 应有 2 个箱子实例（H01 无箱），实际 %d", len(instances))
	}
	// 下发列表必须与实例一一对应，不能多也不能少。
	listed := arr(g.Profile()["gachaBoxItems"])
	if len(listed) != len(instances) {
		t.Fatalf("下发 %d 个但实例只有 %d 个（出现幽灵箱）", len(listed), len(instances))
	}
	real := map[string]bool{}
	for _, v := range instances {
		real[str(obj(v)["itemId"])] = true
	}
	for _, v := range listed {
		if !real[str(obj(v)["itemId"])] {
			t.Fatalf("下发了不存在的箱子 %q", str(obj(v)["itemId"]))
		}
	}
	// 绝不能再写 box_state.json（旧第二本账）。
	if _, err := os.Stat(filepath.Join(dir, "box_state.json")); err == nil {
		raw, _ := os.ReadFile(filepath.Join(dir, "box_state.json"))
		if len(raw) > 2 && string(raw) != "{}" {
			t.Fatalf("box_state.json 又被写入：%s（教程箱只能走 boxes.json）", raw)
		}
	}
}

// TestTutorialBoxOpenCloseLoop 锁定开箱闭环：开始 → 立即完成 → 箱子消失。
//
// 这条曾经是坏的：`p[LastIndex("/")+1:]` 在带尾斜杠的路径上取到空 itemId，
// StartBox/FinishBox 拿空串比对永远找不到箱子，表现为「点了开箱没反应」。
func TestTutorialBoxOpenCloseLoop(t *testing.T) {
	g := tutorialStore(t, 2) // stage=2：已打完 H02
	// 立即完成要扣宝石（H02 箱 5 秒 → 1 颗），先给银行备足。
	bank := g.save("shop_bank.json")
	bank["gems"] = 10
	_ = g.writeSave("shop_bank.json", bank)
	if _, ok := g.WinTutorial("horde-h02"); !ok {
		t.Fatal("H02 未推进阶段")
	}
	listed := arr(g.Profile()["gachaBoxItems"])
	if len(listed) != 1 {
		t.Fatalf("应有 1 个 h02 箱，实际 %d", len(listed))
	}
	item := str(obj(listed[0])["itemId"])

	// 开始开箱：必须写 startedAt，profile 里随之出现 openingTime。
	g.StartBox(item)
	after := obj(arr(g.Profile()["gachaBoxItems"])[0])
	if _, ok := after["openingTime"]; !ok {
		t.Fatal("StartBox 后应带 openingTime（否则客户端显示不出倒计时）")
	}

	// 立即完成：箱子标记 done，不再出现在列表里。
	g.FinishBox(item, true)
	if n := len(arr(g.Profile()["gachaBoxItems"])); n != 0 {
		t.Fatalf("开完的箱子仍在下发，剩余 %d 个", n)
	}
	// boxes.json 里那条必须是 done=true。
	done := false
	for _, v := range arr(g.save("boxes.json")["instances"]) {
		e := obj(v)
		if str(e["itemId"]) == item {
			done = e["done"] == true
		}
	}
	if !done {
		t.Fatal("boxes.json 里该实例没有标记 done=true")
	}
}

// TestLastPathSegment 已移到 internal/native（辅助函数在那一层）：
// 见 native_test.go 的 TestLastPathSegmentIgnoresTrailingSlash。
