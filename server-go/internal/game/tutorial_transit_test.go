// 本文件覆盖两个与教程进度强相关的下发口径：
//
//  1. 教程尸群必须处于「在途」状态（H03 位置错误的根因）
//  2. 教程箱只能下发已经打到的那几档（"自动获得一堆宝箱"的根因）
package game

import (
	"testing"
	"time"
)

// TestTutorialHordeIsInTransit 锁定"在途"语义。
//
// 客户端 IslandVisual.OverrideHordePositionForTutorial 在 campLevel<=1 时
// 会用场景里配的 HordeRoadPosition 覆盖 horde 的抵达时间与目标，但**不改** LocationId。
// 如果服务端把 LocationId 设成营地（= 已抵达）而 ArrivalTime 又按在途推后，
// 客户端拿到自相矛盾的状态，尸群会浮在半路 —— 这就是 H03「刷新位置错误」。
func TestTutorialHordeIsInTransit(t *testing.T) {
	const camp = "967a113b-23c2-4fcf-8923-51cce945c5fb"
	// H04 是唯一 roadPos=0.0 的档，其余都在 0.5；两档都必须"在途"。
	for _, tc := range []struct {
		stage int
		horde string
	}{
		{3, "horde-h03"}, // H03_BuildFlamer，roadPos 0.5
		{4, "horde-h04"}, // H04_Exploder，roadPos 0.0
		{7, "horde-h07"}, // H07_Minimap，roadPos 0.5
	} {
		g := tutorialStore(t, tc.stage)
		list := arr(g.Island()["hordes"])
		if len(list) != 1 {
			t.Fatalf("stage=%d 应有 1 股尸群，实际 %d", tc.stage, len(list))
		}
		h := obj(list[0])
		if got := str(h["objectId"]); got != tc.horde {
			t.Fatalf("stage=%d objectId=%q want %q", tc.stage, got, tc.horde)
		}
		if got := str(h["locationId"]); got == camp {
			t.Fatalf("stage=%d locationId 不能是营地（等于已抵达），会被客户端按在途插值到半路", tc.stage)
		}
		if got := str(h["destinationLocationId"]); got != camp {
			t.Fatalf("stage=%d destinationLocationId=%q want 营地 %q", tc.stage, got, camp)
		}
		// arrivalTime 必须是未来时刻：在途尸群的抵达时间不能是过去。
		at, err := time.Parse(time.RFC1123, str(h["arrivalTime"]))
		if err != nil {
			t.Fatalf("stage=%d arrivalTime 不是 RFC1123：%v", tc.stage, err)
		}
		if !at.After(time.Now().UTC().Add(-time.Minute)) {
			t.Fatalf("stage=%d arrivalTime=%v 应在未来（在途）", tc.stage, at)
		}
	}
}

// TestTutorialRoadPositionsMatchScene 锁死 roadPos 表与场景配置同源。
//
// 真值在 OBB 的 assets/prefabs_globals → IslandTutorialManager.TutorialSteps
// （11 个步骤，用 .tmp/dump_tutorial_steps_scene.py 导出）。改表前先重跑那个脚本。
func TestTutorialRoadPositionsMatchScene(t *testing.T) {
	// 场景实测值：H03/H05/H06/H07 = 0.5，H04 = 0.0。
	want := map[string]float64{
		"horde-h03": 0.5,
		"horde-h04": 0.0,
		"horde-h05": 0.5,
		"horde-h06": 0.5,
		"horde-h07": 0.5,
	}
	for horde, pos := range want {
		if got, ok := tutorialHordeRoadPos[horde]; !ok || got != pos {
			t.Fatalf("%s roadPos=%v want %v（按场景 TutorialSteps 真值）", horde, got, pos)
		}
	}
	// 每一档都必须有值，否则会落到缺省 0.5，静默偏离配置。
	for _, m := range tutorialMissions {
		if _, ok := tutorialHordeRoadPos[m.horde]; !ok {
			t.Fatalf("%s 缺少 roadPos 配置", m.horde)
		}
	}
}

// TestTutorialHordeCarriesRewards 锁定"教程尸群必须带回奖励"。
//
// 客户端 HordeInfoDialog.InitRewardsUI 直接遍历 horde.Rewards 渲染奖励栏，
// 空数组时界面一片空白（玩家报"H03 僵尸群未显示奖励"）。
// 下发内容必须与该档 IslandMissionConfig.FixedReward 一致，才能保证
// 「界面显示 == 打赢到手」。
func TestTutorialHordeCarriesRewards(t *testing.T) {
	// 每档的期望奖励数量（来自 FixedReward 真值，见 .tmp/dump_fixed_rewards.py）：
	// H01 只有金属 1 项；H02–H04 各 3 项；H05–H07 各 3 项（幸存者+箱+金币）。
	want := map[string]int{
		"horde-a79b32a4": 1, // H01: Metal 900
		"horde-h02":      3, // 箱 + Metal + Coins
		"horde-h03":      3,
		"horde-h04":      3,
		"horde-h05":      3,
		"horde-h06":      3,
		"horde-h07":      3,
	}
	for _, m := range tutorialMissions {
		g := tutorialStore(t, tutorialHordeStage[m.horde]-1)
		list := arr(g.Island()["hordes"])
		if len(list) != 1 {
			t.Fatalf("%s 应有 1 股尸群，实际 %d", m.horde, len(list))
		}
		rewards := arr(obj(list[0])["rewards"])
		if len(rewards) != want[m.horde] {
			t.Fatalf("%s rewards=%d want %d（空数组会让奖励栏空白）",
				m.horde, len(rewards), want[m.horde])
		}
		// 每条都要是客户端认的形状：itemConfigId/amount/numCards。
		for _, rv := range rewards {
			r := obj(rv)
			if str(r["itemConfigId"]) == "" {
				t.Fatalf("%s 有奖励项缺 itemConfigId：%v", m.horde, r)
			}
			if _, ok := r["amount"]; !ok {
				t.Fatalf("%s 有奖励项缺 amount：%v", m.horde, r)
			}
			if _, ok := r["numCards"]; !ok {
				t.Fatalf("%s 有奖励项缺 numCards：%v", m.horde, r)
			}
		}
	}
}

// TestTutorialRewardsMatchWinTutorial 锁死"显示 == 实发"。
//
// 界面显示的 rewards 与 WinTutorial 真正 grantRewards 的必须是同一张表，
// 否则会出现"界面写着给箱子、打赢却不给"或反之。
func TestTutorialRewardsMatchWinTutorial(t *testing.T) {
	for _, m := range tutorialMissions {
		shown := tutorialRewardsForHorde(m.horde)
		stage := tutorialHordeStage[m.horde] - 1
		granted := tutorialFixedRewards[stage]
		if len(shown) != len(granted) {
			t.Fatalf("%s 显示 %d 项、实发 %d 项", m.horde, len(shown), len(granted))
		}
		for i := range shown {
			if shown[i].GUID != granted[i].GUID || shown[i].Amount != granted[i].Amount {
				t.Fatalf("%s 第 %d 项不一致：显示 %v / 实发 %v",
					m.horde, i, shown[i], granted[i])
			}
		}
	}
}

// TestTutorialBoxesFollowStage 锁定教程箱「打赢才发、只发一个」。
//
// 原版真值是 IslandMissionConfig.FixedReward：H01 无箱，H02~H07 各 1 个
// GachaBox_GameEntry_HNN（用 .tmp/dump_fixed_rewards.py 导出）。
// 箱子实例只存在 boxes.json，由 grantRewards → addBoxAtLevel 生成。
//
// 曾经的错误：WinTutorial 同时写 boxes.json 真实例与 box_state 假标记，
// gachaBoxes() 又把硬编码表展开一遍，于是同一场胜利出现两个箱子
// （一个真实例 + 一个幽灵箱），玩家看到「并不存在的箱子」。
func TestTutorialBoxesFollowStage(t *testing.T) {
	// 打完 H01 后 stage=2：只有 h02 这一个箱子，且必须是未开启状态。
	g := tutorialStore(t, 0)
	if _, ok := g.WinTutorial("horde-a79b32a4"); !ok { // H01
		t.Fatal("H01 未推进阶段")
	}
	list := arr(g.Profile()["gachaBoxItems"])
	if len(list) != 0 {
		t.Fatalf("打完 H01 不该有箱子（FixedReward 只有金属），实际 %d 个", len(list))
	}

	// 打完 H02 → 恰好 1 个 h02 箱。
	if _, ok := g.WinTutorial("horde-h02"); !ok {
		t.Fatal("H02 未推进阶段")
	}
	list = arr(g.Profile()["gachaBoxItems"])
	if len(list) != 1 {
		t.Fatalf("打完 H02 应恰好 1 个箱子，实际 %d", len(list))
	}
	if got := str(obj(list[0])["configId"]); got != "ada0c85e89e59c34e807174089095248" {
		t.Fatalf("箱子 configId=%q want GachaBox_GameEntry_H02", got)
	}

	// 打完 H03 → 2 个（h02 未开 + h03），验证不会凭空多出后续档的箱子。
	if _, ok := g.WinTutorial("horde-h03"); !ok {
		t.Fatal("H03 未推进阶段")
	}
	list = arr(g.Profile()["gachaBoxItems"])
	if len(list) != 2 {
		t.Fatalf("打完 H03 应有 2 个箱子，实际 %d", len(list))
	}
	// 全部都必须能在 boxes.json 里找到真实例——不允许出现"幽灵箱"。
	real := map[string]bool{}
	for _, v := range arr(g.save("boxes.json")["instances"]) {
		real[str(obj(v)["itemId"])] = true
	}
	for _, v := range list {
		item := str(obj(v)["itemId"])
		if !real[item] {
			t.Fatalf("下发了 boxes.json 里不存在的箱子 %q（幽灵箱）", item)
		}
	}
}
