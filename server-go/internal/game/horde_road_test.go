// 本文件覆盖“行军节奏”：单段时长从 islands_config.json 的 roadHours 取，
// 且必须与客户端资产 RoadDurationInHours 一致（否则客户端插值口径不同步）。
//
// 改 roadHours 是一个可调参数，因此这里断言两件事：
//  1. 新生成尸群的 arrivalAt = 出发 + 路数 × 段长；
//  2. 段长随尸群锁定（legMs），改配置不会让在途尸群跳段或 ETA 跳变。
package game

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

// roadTestStore 构造一个只改 roadHours 的 Store（数据目录仍是 workspace 的 server/）。
func roadTestStore(t *testing.T, roadHours float64) (*Store, map[string]any) {
	t.Helper()
	root := "../../../server"
	if _, err := os.Stat(filepath.Join(root, "islands_config.json")); err != nil {
		t.Skip("workspace server data not available")
	}
	dir := t.TempDir()
	for _, name := range []string{"islands.json", "islands_config.json", "island_roads.json", "horde_templates.json"} {
		b, err := os.ReadFile(filepath.Join(root, name))
		if err != nil {
			t.Skipf("missing %s: %v", name, err)
		}
		if err := os.WriteFile(filepath.Join(dir, name), b, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	cfg := readMap(filepath.Join(dir, "islands_config.json"))
	cfg["roadHours"] = roadHours
	if err := writeMap(filepath.Join(dir, "islands_config.json"), cfg); err != nil {
		t.Fatal(err)
	}
	saves := t.TempDir()
	g := MustNew(dir, saves)
	progress := map[string]any{Island1: map[string]any{"survivors": 0}}
	if err := writeMap(filepath.Join(saves, "islands_progress.json"), progress); err != nil {
		t.Fatal(err)
	}
	return g, progress
}

// TestRoadSegmentFollowsConfig：段长直接来自 roadHours，缺省回落到 defaultRoadHours。
func TestRoadSegmentFollowsConfig(t *testing.T) {
	for _, hours := range []float64{2, 4, 6} {
		g, _ := roadTestStore(t, hours)
		want := time.Duration(hours * float64(time.Hour))
		if got := g.roadSegment(); got != want {
			t.Fatalf("roadHours=%v: roadSegment=%v want %v", hours, got, want)
		}
	}
}

// TestRoadSegmentFallback：数据里没有 roadHours（或 <=0）时用 defaultRoadHours，
// 不能退化成 0 —— 0 会让尸群瞬间抵达。
func TestRoadSegmentFallback(t *testing.T) {
	g, _ := roadTestStore(t, 0)
	want := time.Duration(defaultRoadHours) * time.Hour
	if got := g.roadSegment(); got != want {
		t.Fatalf("roadSegment=%v want %v", got, want)
	}
}

// TestNewRaidHordeArrivalUsesRoadSegment：新尸群的抵达时间 = 路数 × 段长，
// 并把该段长写进 legMs（后续配置变更不影响它）。
func TestNewRaidHordeArrivalUsesRoadSegment(t *testing.T) {
	const hours = 4
	g, progress := roadTestStore(t, hours)
	fixed := time.Date(2030, 3, 4, 5, 6, 0, 0, time.UTC)
	g.WithClock(func() time.Time { return fixed })

	def := islandDef(t, g)
	p := obj(progress[Island1])
	h, ok := g.newRaidHorde(Island1, def, p, g.now(), "loot", "", false)
	if !ok {
		t.Fatal("newRaidHorde 未生成尸群")
	}
	route := g.roadPath(Island1, h.Spawn, h.Target)
	if len(route) == 0 {
		t.Fatal("route empty")
	}
	want := fixed.Add(time.Duration(len(route)*hours) * time.Hour).UnixMilli()
	if h.ArrivalAt != want {
		t.Fatalf("arrivalAt=%d want %d (%d 段 × %dh)", h.ArrivalAt, want, len(route), hours)
	}
	if h.LegMs != int64(hours)*3600000 {
		t.Fatalf("legMs=%d want %dh", h.LegMs, hours)
	}
}

// TestHordeLegDurationPrefersStoredValue：存档里带 legMs 时必须用它，
// 即便当前配置已经改成别的值。
func TestHordeLegDurationPrefersStoredValue(t *testing.T) {
	g, _ := roadTestStore(t, 8)
	route := []string{"a", "b"}
	h := Horde{DepartureAt: 0, ArrivalAt: 4 * 3600000, LegMs: 2 * 3600000}
	if got := g.hordeLegDuration(h, route); got != 2*time.Hour {
		t.Fatalf("leg=%v want 2h（应使用存档里的 legMs）", got)
	}
}

// TestHordeLegDurationFallsBackToSpan：老存档没有 legMs 时按
// (arrivalAt-departureAt)/路数 反推，避免改配置后旧尸群跳段。
func TestHordeLegDurationFallsBackToSpan(t *testing.T) {
	g, _ := roadTestStore(t, 8)
	route := []string{"a", "b", "c"}
	h := Horde{DepartureAt: 1000, ArrivalAt: 1000 + 3*2*3600000}
	if got := g.hordeLegDuration(h, route); got != 2*time.Hour {
		t.Fatalf("leg=%v want 2h（应按 arrival-departure 反推）", got)
	}
}

// TestHordeLegDurationWithoutSpanUsesConfig：既无 legMs 又无可推算区间时，
// 才回落到当前配置。
func TestHordeLegDurationWithoutSpanUsesConfig(t *testing.T) {
	g, _ := roadTestStore(t, 6)
	if got := g.hordeLegDuration(Horde{}, []string{"a"}); got != 6*time.Hour {
		t.Fatalf("leg=%v want 6h（应回落到 roadHours）", got)
	}
}

// TestInFlightHordeKeepsPaceAfterConfigChange：这是改 roadHours 时最容易出错的点——
// 已经在路上的尸群不能因为配置变化而跳到另一段路，ETA 也不能突变。
func TestInFlightHordeKeepsPaceAfterConfigChange(t *testing.T) {
	g, progress := roadTestStore(t, 2)
	now := time.Date(2030, 5, 6, 12, 0, 0, 0, time.UTC)
	g.WithClock(func() time.Time { return now })

	def := islandDef(t, g)
	// 找一条至少两段路的路线，才能验证“是否跳段”。
	spawn, target, route := "", "", []string{}
	for _, sv := range arr(def["spawnLocations"]) {
		for _, c := range otherCamps(def) {
			if r := g.roadPath(Island1, str(sv), c); len(r) >= 2 {
				spawn, target, route = str(sv), c, r
				break
			}
		}
		if spawn != "" {
			break
		}
	}
	if spawn == "" {
		t.Skip("no multi-road spawn/target pair")
	}

	// 按 2h/段出发，进度 1.5 段（第一段末尾）。
	legMs := int64(2 * 3600000)
	departure := now.Add(-90 * time.Minute).UnixMilli()
	p := obj(progress[Island1])
	setRaidHordes(p, []Horde{{
		ID: "horde-pace", Kind: "loot", Spawn: spawn, Target: target, TargetKind: "other",
		HordeLevel: 1, DepartureAt: departure,
		ArrivalAt: departure + int64(len(route))*legMs, LegMs: legMs,
	}})
	if err := writeMap(filepath.Join(g.SavesDir, "islands_progress.json"), progress); err != nil {
		t.Fatal(err)
	}

	read := func() map[string]any {
		for _, v := range arr(g.IslandFor(Island1)["hordes"]) {
			if str(obj(v)["objectId"]) == "horde-pace" {
				return obj(v)
			}
		}
		t.Fatal("horde-pace missing")
		return nil
	}

	before := read()
	if loc := str(before["locationId"]); loc != spawn {
		t.Fatalf("改配置前 locationId=%q want spawn %q", loc, spawn)
	}
	wantLeg := departure + 1*legMs // 第一段终点

	// 把配置改成 8h/段，并重建 Store 让数据缓存失效。
	g2 := MustNew(g.DataDir, g.SavesDir)
	g2.WithClock(func() time.Time { return now })
	cfg := readMap(filepath.Join(g.DataDir, "islands_config.json"))
	cfg["roadHours"] = 8.0
	if err := writeMap(filepath.Join(g.DataDir, "islands_config.json"), cfg); err != nil {
		t.Fatal(err)
	}

	after := obj(nil)
	for _, v := range arr(g2.IslandFor(Island1)["hordes"]) {
		if str(obj(v)["objectId"]) == "horde-pace" {
			after = obj(v)
		}
	}
	if len(after) == 0 {
		t.Fatal("horde-pace missing after config change")
	}
	if loc := str(after["locationId"]); loc != spawn {
		t.Fatalf("改配置后 locationId=%q want 仍是 %q（不能跳段）", loc, spawn)
	}
	if dest := str(after["destinationLocationId"]); dest != route[0] {
		t.Fatalf("改配置后 destination=%q want %q", dest, route[0])
	}
	got, err := time.Parse(time.RFC1123, str(after["arrivalTime"]))
	if err != nil {
		t.Fatalf("arrivalTime=%q not RFC1123: %v", str(after["arrivalTime"]), err)
	}
	if diff := got.Sub(time.UnixMilli(wantLeg)); diff > time.Minute || diff < -time.Minute {
		t.Fatalf("改配置后 arrivalTime=%s want ~%s（ETA 不应跳变）", got, time.UnixMilli(wantLeg))
	}
}

// TestLegacyHordeIsRepacedOnLoad：v1 存档里的在途尸群（没有 legMs）读档时
// 必须换算到当前 roadHours —— 否则改完配置还要等这批尸群按旧节奏走完才生效。
// 换算按“已走完的比例”进行，所以世界位置不变，只有 ETA 变长。
func TestLegacyHordeIsRepacedOnLoad(t *testing.T) {
	g, progress := roadTestStore(t, 4)
	now := time.Date(2030, 7, 8, 9, 0, 0, 0, time.UTC)
	g.WithClock(func() time.Time { return now })

	def := islandDef(t, g)
	spawn, target, route := "", "", []string{}
	for _, sv := range arr(def["spawnLocations"]) {
		for _, c := range otherCamps(def) {
			if r := g.roadPath(Island1, str(sv), c); len(r) >= 2 {
				spawn, target, route = str(sv), c, r
				break
			}
		}
		if spawn != "" {
			break
		}
	}
	if spawn == "" {
		t.Skip("no multi-road spawn/target pair")
	}

	// 旧节奏 2h/段，已走一半行程，且没有 legMs（v1 存档）。
	oldLeg := int64(2 * 3600000)
	oldTotal := int64(len(route)) * oldLeg
	departure := now.UnixMilli() - oldTotal/2
	p := obj(progress[Island1])
	p["schemaVersion"] = 1
	p["raidHordes"] = []any{map[string]any{
		"id": "horde-legacy", "kind": "loot", "targetKind": "other",
		"target": target, "spawn": spawn, "hordeLevel": 1,
		"departureAt": departure, "arrivalAt": departure + oldTotal,
		"rewards": []any{},
	}}
	if err := writeMap(filepath.Join(g.SavesDir, "islands_progress.json"), progress); err != nil {
		t.Fatal(err)
	}

	loaded := g.loadIslandProgress(Island1)
	if got := num(loaded["schemaVersion"]); got != saveSchemaVersion {
		t.Fatalf("schemaVersion=%d want %d", got, saveSchemaVersion)
	}
	hordes := raidHordes(loaded)
	if len(hordes) != 1 {
		t.Fatalf("hordes=%d want 1", len(hordes))
	}
	h := hordes[0]
	wantLeg := int64(4 * 3600000)
	if h.LegMs != wantLeg {
		t.Fatalf("legMs=%d want %d（应换算到 4h/段）", h.LegMs, wantLeg)
	}
	wantTotal := int64(len(route)) * wantLeg
	if total := h.ArrivalAt - h.DepartureAt; total != wantTotal {
		t.Fatalf("行程=%d want %d（%d 段 × 4h）", total, wantTotal, len(route))
	}
	// 剩余时间应为“新总时长的一半”，而不是旧总时长的一半。
	wantRemain := int64(float64(wantTotal) * 0.5)
	gotRemain := h.ArrivalAt - now.UnixMilli()
	if diff := gotRemain - wantRemain; diff < -60000 || diff > 60000 {
		t.Fatalf("剩余=%d want ~%d", gotRemain, wantRemain)
	}
}

// TestArrivedHordeIsNotRepaced：已抵达的尸群不能改时间，
// 否则客户端袭击倒计时（arrivalAt + raidHours）会跳变。
func TestArrivedHordeIsNotRepaced(t *testing.T) {
	g, progress := roadTestStore(t, 4)
	now := time.Date(2030, 7, 8, 9, 0, 0, 0, time.UTC)
	g.WithClock(func() time.Time { return now })

	def := islandDef(t, g)
	ownCamp := str(def["campLocation"])
	departure := now.Add(-6 * time.Hour).UnixMilli()
	arrival := now.Add(-2 * time.Hour).UnixMilli()
	p := obj(progress[Island1])
	p["schemaVersion"] = 1
	p["raidHordes"] = []any{map[string]any{
		"id": "horde-arrived", "kind": "survivor", "targetKind": "player",
		"target": ownCamp, "spawn": str(arr(def["spawnLocations"])[0]), "hordeLevel": 3,
		"departureAt": departure, "arrivalAt": arrival, "rewards": []any{},
	}}
	if err := writeMap(filepath.Join(g.SavesDir, "islands_progress.json"), progress); err != nil {
		t.Fatal(err)
	}

	hordes := raidHordes(g.loadIslandProgress(Island1))
	if len(hordes) != 1 {
		t.Fatalf("hordes=%d want 1", len(hordes))
	}
	if hordes[0].ArrivalAt != arrival || hordes[0].DepartureAt != departure {
		t.Fatalf("已抵达尸群被改写: dep=%d arr=%d want dep=%d arr=%d",
			hordes[0].DepartureAt, hordes[0].ArrivalAt, departure, arrival)
	}
}
