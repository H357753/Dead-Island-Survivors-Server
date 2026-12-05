package game

import (
	"path/filepath"
	"testing"
	"time"
)

// TestEventHordeCarriesExpiresAt 是「点开首领尸群弹任务已过期」的回归。
//
// 客户端 HordeInfoDialog 对 IsSideMission 的尸群用 IslandHorde.ExpiresAt 判过期：
// 事件任务的 GameMode 是 Onslaught（非 0、非 Tutorial/EndFight），正好命中该分支。
// 字段缺失时会反序列化成 DateTime.MinValue，一打开就弹 MissionExpired。
func TestEventHordeCarriesExpiresAt(t *testing.T) {
	now := time.Date(2026, 11, 8, 8, 0, 0, 0, time.UTC)
	stay := 25 * time.Hour // 覆盖 24h 停留
	g, dir := worldTestStore(t, island2, map[string]any{
		"survivors": 0, "metal": 0,
		"eventAnchorAt": now.Add(-31 * time.Hour).UnixMilli(),
	}, now)

	out := g.IslandFor(island2)
	list := arr(out["eventHordes"])
	if len(list) != 1 {
		t.Fatalf("eventHordes=%d want 1", len(list))
	}
	horde := obj(obj(list[0])["islandHordeResponse"])
	if got := str(horde["expiresAt"]); got == "" {
		t.Fatal("事件尸群缺 expiresAt：客户端会判定为已过期")
	}
	spawnedAt := int64(num(islandProgress(t, dir, island2)["eventHorde"].(map[string]any)["spawnedAt"]))
	if want := fmtGMT(spawnedAt + int64(stay/time.Hour-1)*3600000); str(horde["expiresAt"]) != want {
		t.Fatalf("expiresAt=%q want %q（spawnedAt + 停留时长）", str(horde["expiresAt"]), want)
	}
}

// TestEventHordeWaitsForBossRaidHorde 是反向约束：营地 Boss 在岛上时，
// 到点的事件尸群先等待，避免地图上同时出现两枚首领图标。
func TestEventHordeWaitsForBossRaidHorde(t *testing.T) {
	now := time.Date(2026, 11, 8, 8, 0, 0, 0, time.UTC)
	camp := str(obj(readMap(filepath.Join("../../../server", "islands.json"))[island2])["campLocation"])
	g, _ := worldTestStore(t, island2, map[string]any{
		"survivors": 0, "metal": 0,
		"eventAnchorAt": now.Add(-31 * time.Hour).UnixMilli(),
		// 一只已抵达的营地 Boss：目标是玩家营地，抵达时间已过。
		"raidHordes": []any{map[string]any{
			"id": "boss-x", "kind": "survivor", "hordeLevel": 4, "mutationType": 3,
			"arrivalAt": now.Add(-time.Hour).UnixMilli(),
			"target":    camp,
		}},
	}, now)

	if n := len(arr(g.IslandFor(island2)["eventHordes"])); n != 0 {
		t.Fatalf("营地 Boss 在场时不应刷出事件尸群，实际 %d", n)
	}
}

// TestEventHordeCarriesSingleSidemissionBox 锁住「事件 Boss 只带一个箱子」：
// 事件 Boss 用 Boss 档任务，奖励表（CampMission boss 档）里已有传说箱，
// 服务端不能再补 BasicBox，否则和营地 Boss 双箱是同一类问题。
func TestEventHordeCarriesSingleSidemissionBox(t *testing.T) {
	now := time.Date(2026, 11, 8, 8, 0, 0, 0, time.UTC)
	g, _ := worldTestStore(t, island2, map[string]any{
		"survivors": 0, "metal": 0,
		"eventAnchorAt": now.Add(-31 * time.Hour).UnixMilli(),
	}, now)

	out := g.IslandFor(island2)
	list := arr(out["eventHordes"])
	if len(list) != 1 {
		t.Fatalf("eventHordes=%d want 1", len(list))
	}
	horde := obj(obj(list[0])["islandHordeResponse"])
	rewards := arr(horde["rewards"])
	n := 0
	for _, rv := range rewards {
		gid := str(obj(rv)["itemConfigId"])
		if g.Data.Boxes != nil && g.Data.Boxes.Boxes[gid] != nil {
			n++
		}
	}
	if n != 1 {
		t.Fatalf("事件 Boss 应只有 1 个箱子，实得 %d 个：%+v", n, rewards)
	}
}
