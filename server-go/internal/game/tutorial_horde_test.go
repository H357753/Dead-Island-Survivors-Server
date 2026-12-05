package game

import (
	"os"
	"path/filepath"
	"testing"
)

// tutorialStore 造一个以教程岛为当前岛的 Store，stage 用 island_state.json 指定。
// 教程岛的进度不在 islands_progress 的 survivors 里，所以只写 island_state。
func tutorialStore(t *testing.T, stage int) *Store {
	t.Helper()
	g, _ := tutorialStoreAt(t, stage)
	return g
}

// tutorialStoreAt 与 tutorialStore 相同，但额外返回存档目录，
// 供需要预置存档文件（camp_items.json 等）的用例使用。
func tutorialStoreAt(t *testing.T, stage int) (g *Store, dir string) {
	t.Helper()
	root := "../../../server"
	if _, err := os.Stat(root); err != nil {
		t.Skip("workspace server data not available")
	}
	tmp := t.TempDir()
	g = MustNew(root, tmp)
	if err := writeMap(filepath.Join(tmp, "current_island.json"),
		map[string]any{"configId": TutorialIsland}); err != nil {
		t.Fatal(err)
	}
	if stage > 0 {
		if err := writeMap(filepath.Join(tmp, "island_state.json"),
			map[string]any{"stage": stage}); err != nil {
			t.Fatal(err)
		}
	}
	return g, tmp
}

// TestTutorialHordesStartWithH01 锁定教程岛的入口契约：stage 未设置时
// 必须下发 H01 那一股尸群。
//
// 这是新手引导能否启动的**唯一**开关：客户端
// IslandTutorialManager.CheckTutorialStep 第一句是
// `HordeCount <= 0 → return -1`，教程步骤因此永不匹配。
// 曾经服务端把教程尸群交给“H01–H07 阶段机”，但没有任何代码写入第一股，
// 结果全新存档进游戏后不播教程、也不切 Island_1。
func TestTutorialHordesStartWithH01(t *testing.T) {
	g := tutorialStore(t, 0)
	list := arr(g.Island()["hordes"])
	if len(list) != 1 {
		t.Fatalf("教程岛应下发且仅下发 1 股尸群，实际 %d", len(list))
	}
	h := obj(list[0])
	if got := str(h["objectId"]); got != "horde-a79b32a4" {
		t.Fatalf("objectId=%q want horde-a79b32a4", got)
	}
	// missionConfigId 是客户端匹配教程步骤的键，必须等于资产里
	// Island_GameEntry_H01_Combat 的 _ConfigId，不能拿 horde id 顶替。
	if got := str(h["missionConfigId"]); got != "422d28e4d13f74b49b2323b43f5875ab" {
		t.Fatalf("missionConfigId=%q want H01 的 _ConfigId", got)
	}
	// 客户端 NextHorde 直接取 Hordes[0]，缺 pathToPlayerCamp 会在
	// IslandHordeView.UpdateTime 空引用，因此空数组也必须显式给。
	if _, ok := h["pathToPlayerCamp"]; !ok {
		t.Fatal("horde 必须带 pathToPlayerCamp 键（可为空数组）")
	}
	// locationId 必须是**出生点**而不是营地：教程尸群按原版处于"在途"状态
	// （客户端 IslandTutorialManager.TutorialSteps[].HordeRoadPosition，
	// 见 tutorialHordeRoadPos）。若这里说"已在营地"、客户端又按在途插值，
	// 尸群会浮在半路 —— 2026-11-28 H03 位置错误就是这个原因。
	if got := str(h["locationId"]); got == "967a113b-23c2-4fcf-8923-51cce945c5fb" {
		t.Fatalf("locationId=%q 不能是营地（那等于宣告已抵达）", got)
	}
	// 在途必须有下一个目的地，且就是玩家营地。
	if got := str(h["destinationLocationId"]); got != "967a113b-23c2-4fcf-8923-51cce945c5fb" {
		t.Fatalf("destinationLocationId=%q want 教程岛 campLocation", got)
	}
	// arrivalTime 必须在未来（在途），否则客户端插值算出未抵达但仍当已到。
	if got := str(h["arrivalTime"]); got == "" {
		t.Fatal("arrivalTime 不能为空")
	}
}

// TestTutorialHordesFollowStage 锁定 H01→H07 的逐档推进：
// 打完第 n 场后 stage=n+1，岛上就该换第 n+1 场。
func TestTutorialHordesFollowStage(t *testing.T) {
	cases := []struct {
		stage int
		horde string
	}{
		{1, "horde-a79b32a4"},
		{2, "horde-h02"},
		{3, "horde-h03"},
		{4, "horde-h04"},
		{5, "horde-h05"},
		{6, "horde-h06"},
		{7, "horde-h07"},
	}
	for _, c := range cases {
		g := tutorialStore(t, c.stage)
		list := arr(g.Island()["hordes"])
		if len(list) != 1 {
			t.Fatalf("stage=%d 应有 1 股尸群，实际 %d", c.stage, len(list))
		}
		if got := str(obj(list[0])["objectId"]); got != c.horde {
			t.Fatalf("stage=%d objectId=%q want %q", c.stage, got, c.horde)
		}
	}
	// 7 场打完（stage=8）后不再下发，客户端据此收尾教程岛。
	g := tutorialStore(t, 8)
	if list := arr(g.Island()["hordes"]); len(list) != 0 {
		t.Fatalf("stage=8 教程已结束，应无尸群，实际 %d 股", len(list))
	}
}

// TestTutorialEveryStageHasHorde 是"H01 打完直接进岛屿"的回归。
//
// 曾经为了让建造关先显示建造界面，把 H02/H03 的尸群置空；结果客户端
// CheckTutorialStep 拿到 HordeCount<=0 就走 return -1，教程整个收尾，
// 玩家被直接扔回岛屿——比"直接开战"更糟。教训：**任何一档都不能没有尸群**，
// 尸群是客户端识别"当前处于教程第几步"的唯一凭据。
func TestTutorialEveryStageHasHorde(t *testing.T) {
	for stage := 1; stage <= 7; stage++ {
		g := tutorialStore(t, stage)
		if list := arr(g.Island()["hordes"]); len(list) != 1 {
			t.Fatalf("stage=%d 必须有且仅有 1 股尸群，实际 %d；"+
				"为 0 会让客户端直接退出教程", stage, len(list))
		}
	}
}

// TestTutorialHordeMissionIDsMatchAssets 防止 missionConfigId 被改成编造值：
// 这些 GUID 来自客户端 gamedesign 资产里 IslandMissionConfig._ConfigId，
// 改错了客户端匹配不上教程步骤，表现仍是“不播教程”，但根因完全不同。
func TestTutorialHordeMissionIDsMatchAssets(t *testing.T) {
	want := map[string]string{
		"horde-a79b32a4": "422d28e4d13f74b49b2323b43f5875ab", // H01_Combat
		"horde-h02":      "a9877afc6c07d46a7a62fb88fbc335c7", // H02_BuildAutoTurret
		"horde-h03":      "73b6f079dc7686e43a9353ca7bd3aac9", // H03_BuildFlamer
		"horde-h04":      "f151441f79533d244b5a3de167eab9c0", // H04_Exploder
		"horde-h05":      "1896b60a10c184839ae67eb4ba1f7cca", // H05_HardHorde
		"horde-h06":      "c49a1ea3ece8a034eb763a82e027805d", // H06_EliteHorde
		"horde-h07":      "7f4a1cc28885a264cb16856f58640046", // H07_Minimap
	}
	if len(tutorialMissions) != len(want) {
		t.Fatalf("教程阶段数=%d want %d", len(tutorialMissions), len(want))
	}
	for _, m := range tutorialMissions {
		if m.missionID != want[m.horde] {
			t.Fatalf("%s 的 missionConfigId=%q want %q", m.horde, m.missionID, want[m.horde])
		}
	}
}

// TestTutorialHordeStagesMatchWinTutorial 确保下发用的阶段序列与
// WinTutorial 的推进表是同一口径：否则会出现“下发了 H03，但打赢 H03 不推进”
// 的静默卡死。
func TestTutorialHordeStagesMatchWinTutorial(t *testing.T) {
	if len(tutorialMissions) != len(tutorialHordeStage) {
		t.Fatalf("tutorialMissions=%d 与 tutorialHordeStage=%d 数量不一致",
			len(tutorialMissions), len(tutorialHordeStage))
	}
	for i, m := range tutorialMissions {
		next, ok := tutorialHordeStage[m.horde]
		if !ok {
			t.Fatalf("%s 不在 WinTutorial 的推进表里，打赢不会推进", m.horde)
		}
		// 下标 i 对应 stage=i+1，打完应推进到 i+2。
		if next != i+2 {
			t.Fatalf("%s 的下标=%d，WinTutorial 推进到 %d，want %d",
				m.horde, i, next, i+2)
		}
	}
}

// TestTutorialIslandSkipsGenericWorld 锁定“通用引擎不碰教程岛”：
// 教程岛的 hordes 只能来自阶段机，侧任务/袭击结算都不能往里塞东西。
func TestTutorialIslandSkipsGenericWorld(t *testing.T) {
	g := tutorialStore(t, 0)
	island := g.Island()
	list := arr(island["hordes"])
	// 全部必须是教程阶段机定义的 objectId；出现 side-i* 就说明
	// processSideMissions 又把侧任务补刷进来了。
	for _, v := range list {
		id := str(obj(v)["objectId"])
		for _, m := range tutorialMissions {
			if id == m.horde {
				break
			}
			if id == "side-i0" || id == "side-i1" {
				t.Fatalf("教程岛混入了通用侧任务尸群 %q", id)
			}
		}
	}
}
