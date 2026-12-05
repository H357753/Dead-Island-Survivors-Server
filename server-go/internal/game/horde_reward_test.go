// 本文件锁定营地尸群奖励档位与原版一致：
// survivor 尸群不发钢材（奖励用 Medium 档，Metal=0），loot 尸群用 Easy 档（Metal=900）。
// 依据：docs/original game images 里 survivor 尸群奖励无钢材、loot 尸群有金属 900。
package game

import (
	"os"
	"testing"
	"time"
)

func survivorRewards(t *testing.T) (h Horde, rewards []Reward) {
	t.Helper()
	root := "../../../server"
	if _, err := os.Stat(root); err != nil {
		t.Skip("workspace server data not available")
	}
	s := MustNew(root, t.TempDir())
	def := obj(s.data("islands.json")[Island1])
	now := time.Date(2023, 11, 14, 4, 0, 0, 0, time.UTC) // 北京 12:00，白天
	p := map[string]any{"survivors": float64(0), "raidHordes": []any{}, "raidSeq": float64(0)}
	h, ok := s.newRaidHorde(Island1, def, p, now, "survivor", "", false)
	if !ok {
		t.Fatal("survivor 尸群应生成成功")
	}
	return h, h.Rewards
}

func TestSurvivorHordeRewardsCarryNoMetal(t *testing.T) {
	_, rewards := survivorRewards(t)
	for _, r := range rewards {
		if r.GUID == MetalGUID {
			t.Fatalf("survivor 尸群不该发钢材：rewards=%+v", rewards)
		}
	}
}

// TestSurvivorHordeRewardsCarrySurvivor 锁定「幸存者×1」写在 rewards 里。
// Medium 档 CampMission 表 Survivors=0，只靠 WinHorde 兜底会让任务卡少画这一项。
func TestSurvivorHordeRewardsCarrySurvivor(t *testing.T) {
	_, rewards := survivorRewards(t)
	if got := survivorsInRewards(rewards); got != 1 {
		t.Fatalf("survivor 尸群奖励应含幸存者×1，实际 %d：rewards=%+v", got, rewards)
	}
}

func TestLootHordeRewardsCarryMetal(t *testing.T) {
	root := "../../../server"
	if _, err := os.Stat(root); err != nil {
		t.Skip("workspace server data not available")
	}
	s := MustNew(root, t.TempDir())
	def := obj(s.data("islands.json")[Island1])
	now := time.Date(2023, 11, 14, 4, 0, 0, 0, time.UTC)
	p := map[string]any{"survivors": float64(2), "raidHordes": []any{}, "raidSeq": float64(0)}
	h, ok := s.newRaidHorde(Island1, def, p, now, "loot", "", false)
	if !ok {
		t.Fatal("loot 尸群应生成成功")
	}
	found := false
	for _, r := range h.Rewards {
		if r.GUID == MetalGUID && r.Amount == 900 {
			found = true
		}
	}
	if !found {
		t.Fatalf("loot 尸群应携带金属 900：rewards=%+v", h.Rewards)
	}
}
