// 本文件锁定「教程岛胜利后幸存者数量必须增加」这条界面契约。
//
// 事故（2026-11-29 用户反馈"胜利后幸存者数量未增加"）：
// profile_sections.go 的 islandStates() 把教程岛的
// totalRescuedSurvivors / survivorsAmount 硬编码成 3/3，完全没读
// tutorialSurvivorsFor(stage)。于是 H05/H06/H07 每关都发 1 个
// Currency_Survivors（shop_bank 里确实 +1 了），界面却永远显示 3。
// 那个 3 其实是 islandDef.goal（营救目标），被误当成已救援数。
//
// 同时 islandGoalProgress() 对教程岛直接 return 0，
// 导致 IslandProgressUI 的进度条永远停在 0/3（它按
// IslandGoalProgress × RescueSurvivorsGoal 算）。
package game

import (
	"testing"
)

// tutorialIslandState 从 islandStates() 里取出教程岛那一条。
func tutorialIslandState(t *testing.T, v *profileView) map[string]any {
	t.Helper()
	for _, raw := range v.islandStates() {
		e := obj(raw)
		if str(e["islandConfigId"]) == TutorialIsland {
			return e
		}
	}
	t.Fatal("islandStates 里没有教程岛记录")
	return nil
}

// TestTutorialIslandStateSurvivorsFollowStage 锁定幸存者数按 stage 演进。
func TestTutorialIslandStateSurvivorsFollowStage(t *testing.T) {
	// goal=3 与真实教程岛一致。
	v := &profileView{
		tutorial: true,
		def:      map[string]any{"goal": 3},
		curProg:  map[string]any{"survivors": 99}, // 干扰值：教程岛不该读它
	}

	cases := []struct {
		stage int
		want  int
	}{
		{0, 0}, {1, 0}, {2, 0}, {3, 0}, {4, 0}, {5, 0},
		{6, 1}, // H05 打赢 → stage=6，救出 1 人
		{7, 2}, // H06 → 2 人
		{8, 3}, // H07 → 3 人（= goal 满）
	}
	for _, c := range cases {
		v.stage = c.stage
		st := tutorialIslandState(t, v)
		if got := num(st["survivorsAmount"]); got != c.want {
			t.Fatalf("stage=%d survivorsAmount=%d want %d", c.stage, got, c.want)
		}
		if got := num(st["totalRescuedSurvivors"]); got != c.want {
			t.Fatalf("stage=%d totalRescuedSurvivors=%d want %d", c.stage, got, c.want)
		}
	}
}

// TestTutorialIslandStateIsNotHardcoded 直接对照硬编码值，防止回退。
//
// 硬编码 3/3 是那次事故的形态，单独锁一条：任何 stage 下都不该恰好等于
// 「goal 的固定值」而与本阶段真实人数无关。
func TestTutorialIslandStateIsNotHardcoded(t *testing.T) {
	v := &profileView{
		tutorial: true,
		def:      map[string]any{"goal": 3},
		curProg:  map[string]any{},
	}
	v.stage = 6 // 此时真实值应为 1
	st := tutorialIslandState(t, v)
	if num(st["survivorsAmount"]) == 3 {
		t.Fatal("stage=6 的 survivorsAmount 仍为 3——又回到硬编码 goal 的老路")
	}
}

// TestTutorialIslandGoalProgressAdvances 锁定进度条会随救人推进。
func TestTutorialIslandGoalProgressAdvances(t *testing.T) {
	v := &profileView{
		tutorial: true,
		def:      map[string]any{"goal": 3},
		curProg:  map[string]any{"survivors": 0},
	}
	want := map[int]float64{
		0: 0, 5: 0,
		6: 1.0 / 3.0,
		7: 2.0 / 3.0,
		8: 1.0,
	}
	for stage, exp := range want {
		v.stage = stage
		if got := v.islandGoalProgress(); got != exp {
			t.Fatalf("stage=%d islandGoalProgress=%v want %v", stage, got, exp)
		}
	}
}

// TestTutorialSurvivorsMatchRewards 锁定「每关发的幸存者数 == 阶段折算的增量」。
//
// 数据表里 H05/H06/H07 各发 1 个 Currency_Survivors，
// tutorialSurvivorsFor 也必须每关 +1，两者不能各说各话。
func TestTutorialSurvivorsMatchRewards(t *testing.T) {
	g := tutorialStore(t, 0)
	list := tutorialMissionsOf(obj(g.islandDefs()[TutorialIsland]))
	if len(list) < 7 {
		t.Fatalf("tutorialStages 只有 %d 条", len(list))
	}

	// 逐关累加数据表里的 SurvivorsGUID，与 tutorialSurvivorsFor(stage) 对账。
	// 打完第 i 关（1 基）后 stage = i+1。
	cum := 0
	for i, m := range list {
		for _, r := range m.rewards {
			if r.GUID == SurvivorsGUID {
				cum += r.Amount
			}
		}
		stage := i + 2 // 打完第 i+1 关后的 stage
		if got := tutorialSurvivorsFor(stage); got != cum {
			t.Fatalf("打完第 %d 关后 tutorialSurvivorsFor(%d)=%d，但数据表累计发放 %d 人",
				i+1, stage, got, cum)
		}
	}
	if cum == 0 {
		t.Fatal("教程数据表里一个幸存者都没有，测试没有意义")
	}
}
