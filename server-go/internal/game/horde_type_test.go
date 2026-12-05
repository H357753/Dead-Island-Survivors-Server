// 本文件覆盖 Horde 的存档往返：读进来再写回去必须与原文一致，
// 否则重构会悄悄改写玩家存档。
package game

import (
	"encoding/json"
	"testing"
)

// TestHordeRoundTripPreservesFields：完整尸群往返后字段逐一相等。
func TestHordeRoundTripPreservesFields(t *testing.T) {
	src := map[string]any{
		"id":              "horde-i1-raid-19",
		"kind":            "survivor",
		"spawn":           "spawn-a",
		"target":          "camp-b",
		"targetKind":      "player",
		"missionConfigId": "e9496eb3",
		"hordeLevel":      float64(3),
		"mutationType":    float64(2),
		"hordeSeed":       float64(2047),
		"departureAt":     float64(1792846102868),
		"arrivalAt":       float64(1792860502868),
		"rewards": []any{
			map[string]any{"guid": "metal-guid", "amount": float64(120), "cards": float64(0)},
		},
	}
	got := hordeFromMap(src).mapOut()

	if got["id"] != src["id"] || got["kind"] != src["kind"] || got["targetKind"] != src["targetKind"] {
		t.Fatalf("identity fields changed: %v", got)
	}
	if num(got["hordeLevel"]) != 3 || num(got["mutationType"]) != 2 {
		t.Fatalf("level/mutation changed: %v", got)
	}
	if int64(num(got["arrivalAt"])) != 1792860502868 {
		t.Fatalf("arrivalAt changed: %v", got["arrivalAt"])
	}
	rewards := arr(got["rewards"])
	if len(rewards) != 1 || str(obj(rewards[0])["guid"]) != "metal-guid" || num(obj(rewards[0])["amount"]) != 120 {
		t.Fatalf("rewards changed: %v", got["rewards"])
	}
}

// TestHordeRoundTripKeepsMissingMutationType：老存档没有 mutationType，
// 往返后仍不能出现该键，否则 hordeMutationType 的任务档位回退会失效。
func TestHordeRoundTripKeepsMissingMutationType(t *testing.T) {
	src := map[string]any{
		"id": "horde-i1-raid-17", "kind": "loot", "spawn": "s", "target": "c",
		"targetKind": "other", "hordeLevel": float64(1), "departureAt": float64(1), "arrivalAt": float64(2),
	}
	h := hordeFromMap(src)
	if h.hasMutationType() {
		t.Fatal("hasMutationType should be false for a legacy horde")
	}
	got := h.mapOut()
	if _, ok := got["mutationType"]; ok {
		t.Fatalf("mutationType must stay absent, got %v", got["mutationType"])
	}
	if len(got) != len(src) {
		t.Fatalf("field count changed: got %d want %d (%v)", len(got), len(src), got)
	}
}

// TestHordeMapOutWritesAssignedMutationType：老存档被显式赋值后必须写回，
// 不能因为“原本没有这个键”而丢弃改动。
func TestHordeMapOutWritesAssignedMutationType(t *testing.T) {
	h := hordeFromMap(map[string]any{"id": "x", "kind": "loot"})
	h.MutationType = 3
	if got := h.mapOut(); num(got["mutationType"]) != 3 {
		t.Fatalf("assigned mutationType lost: %v", got)
	}
}

// TestHordeRoundTripKeepsUnknownKeys：未建模的键原样保留。
func TestHordeRoundTripKeepsUnknownKeys(t *testing.T) {
	src := map[string]any{"id": "x", "kind": "loot", "futureField": "keep-me"}
	if got := hordeFromMap(src).mapOut(); got["futureField"] != "keep-me" {
		t.Fatalf("unknown key dropped: %v", got)
	}
}

// TestHordeIsBoss：三种 Boss 判定入口都要覆盖。
func TestHordeIsBoss(t *testing.T) {
	cases := []struct {
		h    Horde
		want bool
	}{
		{Horde{Kind: "boss"}, true},
		{Horde{Kind: "survivor", HordeLevel: 4}, true},
		{Horde{Kind: "survivor", HordeLevel: 3, MutationType: 3}, true},
		{Horde{Kind: "survivor", HordeLevel: 3, MutationType: 2}, false},
		{Horde{Kind: "loot", HordeLevel: 1}, false},
	}
	for _, c := range cases {
		if got := c.h.isBoss(); got != c.want {
			t.Fatalf("isBoss(%+v)=%v want %v", c.h, got, c.want)
		}
	}
}

// TestRaidHordesListRoundTrip：整表读写后 JSON 语义不变。
func TestRaidHordesListRoundTrip(t *testing.T) {
	p := map[string]any{"raidHordes": []any{
		map[string]any{"id": "a", "kind": "loot", "arrivalAt": float64(11)},
		map[string]any{"id": "b", "kind": "survivor", "mutationType": float64(2)},
	}}
	list := raidHordes(p)
	if len(list) != 2 || list[0].ID != "a" || list[1].MutationType != 2 {
		t.Fatalf("parsed list wrong: %+v", list)
	}
	setRaidHordes(p, list)

	before, _ := json.Marshal(p)
	want, _ := json.Marshal(map[string]any{"raidHordes": []any{
		map[string]any{"id": "a", "kind": "loot", "arrivalAt": float64(11)},
		map[string]any{"id": "b", "kind": "survivor", "mutationType": float64(2)},
	}})
	if string(before) != string(want) {
		t.Fatalf("round trip changed save:\n got %s\nwant %s", before, want)
	}
}
