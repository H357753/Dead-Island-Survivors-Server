package game

import (
	"os"
	"testing"
	"time"
)

// 夜间窗口内不生成新尸群，窗口外正常生成。
// 时刻用 UTC 表达，北京时间 = UTC+8，这样在任何机器上行为一致。
func TestNightRaidBlocksSpawn(t *testing.T) {
	root := "../../../server"
	if _, err := os.Stat(root); err != nil {
		t.Skip("workspace server data not available")
	}
	s := MustNew(root, t.TempDir())
	def := obj(s.data("islands.json")[Island1])
	p := map[string]any{"survivors": float64(2), "raidHordes": []any{}, "raidSeq": float64(0)}

	// 北京 23:30，落在 23:00~08:00 窗口内
	night := time.Date(2023, 11, 14, 15, 30, 0, 0, time.UTC)
	if _, ok := s.newRaidHorde(Island1, def, p, night, "loot", "", false); ok {
		t.Fatal("夜间不应生成尸群")
	}

	// 北京 12:00，窗口外
	day := time.Date(2023, 11, 14, 4, 0, 0, 0, time.UTC)
	if _, ok := s.newRaidHorde(Island1, def, p, day, "loot", "", false); !ok {
		t.Fatal("白天应该能生成尸群")
	}
}

// 关掉"每出生点仅一支"之后，出生点不再被在途尸群独占，允许重叠。
func TestSpawnOnlyOneHordeToggle(t *testing.T) {
	root := "../../../server"
	if _, err := os.Stat(root); err != nil {
		t.Skip("workspace server data not available")
	}
	s := MustNew(root, t.TempDir())
	def := obj(s.data("islands.json")[Island1])
	now := time.Date(2023, 11, 14, 4, 0, 0, 0, time.UTC)

	// 先造一股在途尸群，占住它的出生点
	p := map[string]any{"survivors": float64(2), "raidHordes": []any{}, "raidSeq": float64(0)}
	first, ok := s.newRaidHorde(Island1, def, p, now, "loot", "", false)
	if !ok {
		t.Fatal("第一股尸群应生成成功")
	}
	p["raidHordes"] = []any{first.mapOut()}
	p["raidSeq"] = float64(1)

	// 默认开启：不能再用同一个出生点
	blocked := true
	for i := 0; i < 30; i++ {
		h, ok := s.newRaidHorde(Island1, def, p, now, "loot", "", false)
		if ok && h.Spawn == first.Spawn {
			blocked = false
			break
		}
	}
	if !blocked {
		t.Fatal("开启独占时不应复用在途尸群的出生点")
	}

	// 关掉独占：允许出现同一个出生点
	s.Data.Config.SpawnOnlyOneMovingHordePerSpawnPoint = false
	reused := false
	for i := 0; i < 200; i++ {
		h, ok := s.newRaidHorde(Island1, def, p, now, "loot", "", false)
		if ok && h.Spawn == first.Spawn {
			reused = true
			break
		}
	}
	if !reused {
		t.Fatal("关闭独占后应允许复用出生点")
	}
}
