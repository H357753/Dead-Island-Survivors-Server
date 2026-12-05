package game

import (
	"di7d/server/internal/gamedata"
	"os"
	"testing"
	"time"
)

// 同一档位多个变体时，按 weight 加权抽签；0.0/0.5/0.8 是三条候选的边界。
func TestPickCampMissionWeighted(t *testing.T) {
	camps := []any{
		map[string]any{"guid": "a", "tier": float64(0), "weight": float64(5)},
		map[string]any{"guid": "b", "tier": float64(0), "weight": float64(3)},
		map[string]any{"guid": "c", "tier": float64(0), "weight": float64(2)},
	}
	for _, tc := range []struct {
		r    float64
		want string
	}{
		{0.0, "a"}, {0.49, "a"},
		{0.5, "b"}, {0.79, "b"},
		{0.8, "c"}, {0.99, "c"},
	} {
		s := &Store{}
		s.WithRand(nil, func() float64 { return tc.r })
		got := s.pickCampMission(camps, 0)
		if got == nil {
			t.Fatalf("r=%v: nil mission", tc.r)
		}
		if str(got["guid"]) != tc.want {
			t.Fatalf("r=%v: got %s want %s", tc.r, str(got["guid"]), tc.want)
		}
	}
}

// 单条候选（或全部缺省 weight）时保持旧行为：直接取第一条，不消耗随机数。
func TestPickCampMissionSingleKeepsLegacy(t *testing.T) {
	camps := []any{
		map[string]any{"guid": "only", "tier": float64(0)},
	}
	s := &Store{}
	s.WithRand(nil, func() float64 { panic("should not roll") })
	if got := s.pickCampMission(camps, 0); str(got["guid"]) != "only" {
		t.Fatalf("got %v", got)
	}
}

// weight=0 的条目不应被抽中。
func TestPickCampMissionSkipsZeroWeight(t *testing.T) {
	camps := []any{
		map[string]any{"guid": "off", "tier": float64(0), "weight": float64(0)},
		map[string]any{"guid": "on", "tier": float64(0), "weight": float64(1)},
	}
	s := &Store{}
	s.WithRand(nil, func() float64 { return 0.99 })
	if got := s.pickCampMission(camps, 0); str(got["guid"]) != "on" {
		t.Fatalf("got %v", got)
	}
}

// 尸群已锁定的 mission 只要还在当前阶段的同档位池里，就必须原样保留，
// 不能被轮询迁移到池里的第一条。
func TestCampMissionForStageKeepsLockedVariant(t *testing.T) {
	def := map[string]any{
		"stages": []any{
			map[string]any{
				"survivorsNeeded": float64(0),
				"camps": []any{
					map[string]any{"guid": "stage0-easy", "tier": float64(0)},
				},
			},
			map[string]any{
				"survivorsNeeded": float64(2),
				"camps": []any{
					map[string]any{"guid": "a", "tier": float64(0), "weight": float64(5)},
					map[string]any{"guid": "b", "tier": float64(0), "weight": float64(3)},
					map[string]any{"guid": "c", "tier": float64(0), "weight": float64(2)},
				},
			},
		},
	}
	p := map[string]any{"survivors": float64(2)}
	for _, id := range []string{"a", "b", "c"} {
		if got := campMissionForStage(def, p, id, "loot"); str(got["guid"]) != id {
			t.Fatalf("locked mission %s was migrated to %s", id, str(got["guid"]))
		}
	}
	// 不在池里的旧 mission 才回退到当前阶段第一条同档位任务。
	if got := campMissionForStage(def, p, "stage0-easy", "loot"); str(got["guid"]) != "a" {
		t.Fatalf("stale mission not migrated: %v", got)
	}
}

// 奖励变体按 weight 抽；没有变体时返回空表，调用方回退到默认 rewards。
func TestPickRewardVariant(t *testing.T) {
	variants := []gamedata.HordeVariant{
		{Weight: 3, Rewards: []gamedata.HordeReward{{ItemConfigID: "silver"}}},
		{Weight: 1, Rewards: []gamedata.HordeReward{{ItemConfigID: "zombie"}}},
	}
	s := &Store{}
	s.WithRand(nil, func() float64 { return 0.5 })
	for _, tc := range []struct {
		r    float64
		want string
	}{
		{0.0, "silver"}, {0.74, "silver"}, {0.75, "zombie"}, {0.99, "zombie"},
	} {
		s.WithRand(nil, func() float64 { return tc.r })
		got := s.pickRewardVariant(variants)
		if got == nil || len(got.Rewards) != 1 || got.Rewards[0].ItemConfigID != tc.want {
			t.Fatalf("r=%v: got %v", tc.r, got)
		}
	}
	if got := s.pickRewardVariant(nil); got != nil {
		t.Fatalf("expected nil, got %v", got)
	}
}

// 用真实 islands.json 跑 300 次补位，确认 loot 尸群稳定取唯一的 Easy 任务。
// 2026-10-25 起同阶段变体池已撤销（只留 Camp_2.1_Easy），抽签机制保留但池里只有一条；
// 以后重新挂变体时，这个断言会失败，需要改成「每个 guid 都出现」。
func TestRaidHordeMissionSingleTemplate(t *testing.T) {
	root := "../../../server"
	if _, err := os.Stat(root); err != nil {
		t.Skip("workspace server data not available")
	}
	s := MustNew(root, t.TempDir())
	def := obj(s.data("islands.json")[Island1])
	// 北京时间 12:00：夜间免袭击窗口（23:00~08:00）内不生成新尸群，
	// 这个测试要验证白天连续补位，所以时刻必须落在窗口外。
	now := time.Date(2023, 11, 14, 4, 0, 0, 0, time.UTC)
	p := map[string]any{
		"survivors":  float64(2),
		"raidHordes": []any{},
		"raidSeq":    0,
	}
	const want = "1553e774599b4494ca5bad09475d5965" // Camp_2.1_Easy
	got := map[string]int{}
	for i := 0; i < 300; i++ {
		h, ok := s.newRaidHorde(Island1, def, p, now, "loot", "", false)
		if !ok {
			t.Fatalf("newRaidHorde failed at %d", i)
		}
		got[h.MissionConfigID]++
		p["raidHordes"] = []any{}
		p["raidSeq"] = i + 1
	}
	if len(got) != 1 || got[want] != 300 {
		t.Fatalf("loot mission should be single-template %s, got %v", want, got)
	}
	t.Logf("loot mission distribution over 300 rolls: %s=%d", want, got[want])
}
