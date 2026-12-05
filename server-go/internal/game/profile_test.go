package game

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strconv"
	"testing"
	"time"
)

func TestRoadPath(t *testing.T) {
	root := "../../../server"
	if _, err := os.Stat(root); err != nil {
		t.Skip("workspace server data not available")
	}
	g := MustNew(root, root+"/saves")
	path := g.roadPath(Island1, "cb7a2e3b-891f-431b-8c5a-2439700b6f54", "d416aa17-b8be-4187-bbb0-305a7d80b31d")
	if len(path) < 2 || path[len(path)-1] != "d416aa17-b8be-4187-bbb0-305a7d80b31d" {
		t.Fatalf("roadPath=%v", path)
	}
}

func TestProfileSmoke(t *testing.T) {
	root := "../../../server"
	if _, err := os.Stat(root); err != nil {
		t.Skip("workspace server data not available")
	}
	g := MustNew(root, root+"/saves")
	p := g.Profile()
	if p["id"] != "1001" {
		t.Fatalf("id=%v", p["id"])
	}
	inv, _ := p["inventoryItems"].([]any)
	if len(inv) < 5 {
		t.Fatalf("inventory=%d", len(inv))
	}
	if p["worker"] == nil || p["islandStates"] == nil {
		t.Fatal("missing worker/islandStates")
	}
}

// TestProcessRaidAttacksSettles 验证过期袭击会被结算：
// 扣幸存者（Boss 2、其余 1）、删除尸群、下发 PlayerCampRaidEvent。
// 发行版 RaidProtectionInHours = 0，因此不会开启保护期（原版行为）。
func TestProcessRaidAttacksSettles(t *testing.T) {
	root := "../../../server"
	if _, err := os.Stat(root); err != nil {
		t.Skip("workspace server data not available")
	}
	tmp := t.TempDir()
	g := MustNew(root, tmp)

	def := obj(g.islandDefs()[Island1])
	ownCamp := g.IslandDef(Island1).CampLocation
	now := time.Now().UTC()
	expired := now.Add(-49 * time.Hour).UnixMilli()

	progress := map[string]any{
		Island1: map[string]any{
			"survivors": 10,
			"raidHordes": []any{
				map[string]any{"id": "h-boss", "kind": "survivor", "targetKind": "player", "target": ownCamp, "arrivalAt": expired, "hordeLevel": 4},
				map[string]any{"id": "h-norm", "kind": "survivor", "targetKind": "player", "target": ownCamp, "arrivalAt": expired, "hordeLevel": 3},
			},
		},
	}
	if err := writeMap(filepath.Join(tmp, "islands_progress.json"), progress); err != nil {
		t.Fatal(err)
	}

	g.processRaidAttacks(Island1, def, obj(progress[Island1]), now)

	reloaded := g.save("islands_progress.json")
	p := obj(reloaded[Island1])
	if sv := num(p["survivors"]); sv != 7 {
		t.Fatalf("survivors=%d want 7 (boss -2, normal -1)", sv)
	}
	if hordes := arr(p["raidHordes"]); len(hordes) != 0 {
		t.Fatalf("horde count=%d want 0 (both settled, no protection window)", len(hordes))
	}
	if ms := int64(num(p["raidBlockedUntil"])); ms != 0 {
		t.Fatalf("raidBlockedUntil=%d want unset (RaidProtectionInHours=0)", ms)
	}
	if n := countIslandEvents(p, eventRaid); n != 2 {
		t.Fatalf("Raid 事件=%d want 2", n)
	}
}

// TestProcessRaidAttacksNoSettle 验证袭击窗口未到时，轮询不会结算。
func TestProcessRaidAttacksNoSettle(t *testing.T) {
	root := "../../../server"
	if _, err := os.Stat(root); err != nil {
		t.Skip("workspace server data not available")
	}
	tmp := t.TempDir()
	g := MustNew(root, tmp)

	def := obj(g.islandDefs()[Island1])
	ownCamp := g.IslandDef(Island1).CampLocation
	now := time.Now().UTC()
	// 一小时前抵达，仍远在 48h 袭击窗口内。
	recent := now.Add(-1 * time.Hour).UnixMilli()

	progress := map[string]any{
		Island1: map[string]any{
			"survivors": 10,
			"raidHordes": []any{
				map[string]any{"id": "h-live", "kind": "survivor", "targetKind": "player", "target": ownCamp, "arrivalAt": recent, "hordeLevel": 3},
			},
		},
	}
	if err := writeMap(filepath.Join(tmp, "islands_progress.json"), progress); err != nil {
		t.Fatal(err)
	}

	g.processRaidAttacks(Island1, def, obj(progress[Island1]), now)

	reloaded := g.save("islands_progress.json")
	p := obj(reloaded[Island1])
	if sv := num(p["survivors"]); sv != 10 {
		t.Fatalf("survivors=%d want 10 (no settle)", sv)
	}
	if len(arr(p["raidHordes"])) != 1 {
		t.Fatalf("horde count=%d want 1 (not settled)", len(arr(p["raidHordes"])))
	}
	if int64(num(p["raidBlockedUntil"])) > now.UnixMilli() {
		t.Fatal("raidBlockedUntil must stay unset while the window is active")
	}
}

// raidTestStore 用真实数据目录 + 独立临时存档目录构造 Store，
// 并把给定的岛屿进度写入存档。
func raidTestStore(t *testing.T, progress map[string]any) (*Store, map[string]any) {
	t.Helper()
	root := "../../../server"
	if _, err := os.Stat(root); err != nil {
		t.Skip("workspace server data not available")
	}
	tmp := t.TempDir()
	g := MustNew(root, tmp)
	if progress == nil {
		progress = map[string]any{}
	}
	if _, ok := progress[Island1]; !ok {
		progress[Island1] = map[string]any{}
	}
	if err := writeMap(filepath.Join(tmp, "islands_progress.json"), progress); err != nil {
		t.Fatal(err)
	}
	if err := writeMap(filepath.Join(tmp, "current_island.json"), map[string]any{"configId": Island1}); err != nil {
		t.Fatal(err)
	}
	return g, progress
}

func islandDef(t *testing.T, g *Store) map[string]any {
	t.Helper()
	def := obj(g.islandDefs()[Island1])
	if len(def) == 0 {
		t.Fatal("island definition missing")
	}
	return def
}

// otherCamps 返回 allCamps 中除玩家营地以外的地点
// （岛屿数据里 allCamps[0] 就是玩家营地）。
func otherCamps(def map[string]any) []string {
	out := []string{}
	for _, v := range arr(def["allCamps"]) {
		loc := str(v)
		if loc != "" && loc != str(def["campLocation"]) {
			out = append(out, loc)
		}
	}
	return out
}

// TestRaidSettleFloorAtZero：幸存者数量不会扣成负数，被结算的尸群一定被删除。
func TestRaidSettleFloorAtZero(t *testing.T) {
	g, progress := raidTestStore(t, map[string]any{Island1: map[string]any{
		"survivors": 1,
	}})
	def := islandDef(t, g)
	ownCamp := str(def["campLocation"])
	now := time.Now().UTC()
	expired := now.Add(-50 * time.Hour).UnixMilli()

	p := obj(progress[Island1])
	p["raidHordes"] = []any{
		map[string]any{"id": "h-boss", "kind": "survivor", "targetKind": "player", "target": ownCamp, "arrivalAt": expired, "hordeLevel": 4},
	}
	g.processRaidAttacks(Island1, def, p, now)

	reloaded := obj(g.save("islands_progress.json")[Island1])
	if sv := num(reloaded["survivors"]); sv != 0 {
		t.Fatalf("survivors=%d want 0 (boss -2 floored)", sv)
	}
	for _, v := range arr(reloaded["raidHordes"]) {
		if str(obj(v)["id"]) == "h-boss" {
			t.Fatal("settled boss horde must be deleted")
		}
	}
}

// TestRaidSettleWindowBoundary：恰好到达 arrivalAt + raidHours 才结算，
// 提前一秒都不算。
func TestRaidSettleWindowBoundary(t *testing.T) {
	g, progress := raidTestStore(t, map[string]any{Island1: map[string]any{"survivors": 5}})
	def := islandDef(t, g)
	ownCamp := str(def["campLocation"])
	now := time.Now().UTC()
	window := time.Duration(g.campRaidWindowMs()) * time.Millisecond

	// 距截止还有 1 秒：不结算。
	p := obj(progress[Island1])
	p["raidHordes"] = []any{map[string]any{"id": "h1", "kind": "survivor", "targetKind": "player", "target": ownCamp, "arrivalAt": now.Add(-window + time.Second).UnixMilli(), "hordeLevel": 3}}
	g.processRaidAttacks(Island1, def, p, now)
	if sv := num(obj(g.save("islands_progress.json")[Island1])["survivors"]); sv != 5 {
		t.Fatalf("survivors=%d want 5 before deadline", sv)
	}

	// 正好到点：结算。
	p = obj(g.save("islands_progress.json")[Island1])
	p["raidHordes"] = []any{map[string]any{"id": "h2", "kind": "survivor", "targetKind": "player", "target": ownCamp, "arrivalAt": now.Add(-window).UnixMilli(), "hordeLevel": 3}}
	g.processRaidAttacks(Island1, def, p, now)
	if sv := num(obj(g.save("islands_progress.json")[Island1])["survivors"]); sv != 4 {
		t.Fatalf("survivors=%d want 4 at deadline", sv)
	}
}

// TestProtectionCapKeepsSingleLoot：保护期内全岛只保留 1 股 loot，
// 且不允许任何尸群以玩家营地为目标。
func TestProtectionCapKeepsSingleLoot(t *testing.T) {
	g, progress, now := storeWithProtection(t, 12)
	def := islandDef(t, g)
	ownCamp := str(def["campLocation"])
	others := otherCamps(def)
	otherA, otherB := others[0], others[1]
	future := now.Add(3 * time.Hour).UnixMilli()

	p := obj(progress[Island1])
	p["raidBlockedUntil"] = now.Add(6 * time.Hour).UnixMilli()
	p["raidHordes"] = []any{
		map[string]any{"id": "l1", "kind": "loot", "targetKind": "other", "target": otherA, "arrivalAt": future, "hordeLevel": 1},
		map[string]any{"id": "s1", "kind": "survivor", "targetKind": "other", "target": otherB, "arrivalAt": future, "hordeLevel": 3},
		map[string]any{"id": "s2", "kind": "survivor", "targetKind": "player", "target": ownCamp, "arrivalAt": future, "hordeLevel": 4},
	}
	g.processRaidAttacks(Island1, def, p, now)

	reloaded := obj(g.save("islands_progress.json")[Island1])
	list := arr(reloaded["raidHordes"])
	if len(list) != 1 {
		t.Fatalf("protected horde count=%d want 1", len(list))
	}
	if k := str(obj(list[0])["kind"]); k != "loot" {
		t.Fatalf("protected horde kind=%s want loot", k)
	}
	if tg := str(obj(list[0])["target"]); tg == ownCamp {
		t.Fatal("protected horde must not target the player camp")
	}
	if st := g.raidHordeCountStatus(def, reloaded, now); st != raidCountLegal {
		t.Fatalf("count status=%v want legal", st)
	}
}

// TestProtectionCapReplacesNonLoot：只剩一股 survivor 时会被 loot 取代，
// 而不是并存（并存会破坏“保护期：1 股”）。
func TestProtectionCapReplacesNonLoot(t *testing.T) {
	g, progress, now := storeWithProtection(t, 12)
	def := islandDef(t, g)
	other := otherCamps(def)[0]

	p := obj(progress[Island1])
	p["raidBlockedUntil"] = now.Add(6 * time.Hour).UnixMilli()
	p["raidHordes"] = []any{
		map[string]any{"id": "s1", "kind": "survivor", "targetKind": "other", "target": other, "arrivalAt": now.Add(3 * time.Hour).UnixMilli(), "hordeLevel": 3},
	}
	g.processRaidAttacks(Island1, def, p, now)

	reloaded := obj(g.save("islands_progress.json")[Island1])
	list := arr(reloaded["raidHordes"])
	if len(list) != 1 {
		t.Fatalf("horde count=%d want 1 (survivor replaced, not appended)", len(list))
	}
	if k := str(obj(list[0])["kind"]); k != "loot" {
		t.Fatalf("kind=%s want loot", k)
	}
}

// TestEnsureRepairsAfterProtectionExpires：保护期结束后，
// 数量必须回到 [maximum-2, maximum]。
func TestEnsureRepairsAfterProtectionExpires(t *testing.T) {
	g, progress, now := storeWithProtection(t, 12)
	def := islandDef(t, g)
	other := otherCamps(def)[0]

	p := obj(progress[Island1])
	p["raidBlockedUntil"] = now.Add(-1 * time.Minute).UnixMilli()
	p["raidHordes"] = []any{
		map[string]any{"id": "l1", "kind": "loot", "targetKind": "other", "target": other, "arrivalAt": now.Add(3 * time.Hour).UnixMilli(), "hordeLevel": 1},
	}
	_ = writeMap(filepath.Join(g.SavesDir, "islands_progress.json"), progress)

	g.EnsureRaidHordeCount()

	reloaded := obj(g.save("islands_progress.json")[Island1])
	minimum, maximum := raidHordeBounds(def)
	n := len(arr(reloaded["raidHordes"]))
	if n < minimum || n > maximum {
		t.Fatalf("horde count=%d want within [%d,%d]", n, minimum, maximum)
	}
	if st := g.raidHordeCountStatus(def, reloaded, now); st != raidCountLegal {
		t.Fatalf("count status=%v want legal", st)
	}
}

// TestEnsureDoesNotSpawnWhenLegal：数量已合法时，轮询不得新增尸群。
func TestEnsureDoesNotSpawnWhenLegal(t *testing.T) {
	g, progress := raidTestStore(t, map[string]any{Island1: map[string]any{"survivors": 4}})
	def := islandDef(t, g)
	others := otherCamps(def)
	now := time.Now().UTC()
	future := now.Add(3 * time.Hour).UnixMilli()

	p := obj(progress[Island1])
	p["raidHordes"] = []any{
		map[string]any{"id": "l1", "kind": "loot", "targetKind": "other", "target": others[0], "arrivalAt": future, "hordeLevel": 1},
		map[string]any{"id": "l2", "kind": "loot", "targetKind": "other", "target": others[1], "arrivalAt": future, "hordeLevel": 1},
		map[string]any{"id": "s1", "kind": "survivor", "targetKind": "player", "target": str(def["campLocation"]), "arrivalAt": future, "hordeLevel": 3},
	}
	_ = writeMap(filepath.Join(g.SavesDir, "islands_progress.json"), progress)

	g.EnsureRaidHordeCount()

	reloaded := obj(g.save("islands_progress.json")[Island1])
	got := []string{}
	for _, v := range arr(reloaded["raidHordes"]) {
		got = append(got, str(obj(v)["id"]))
	}
	want := []string{"l1", "l2", "s1"}
	if len(got) != len(want) {
		t.Fatalf("hordes=%v want %v (no spawn while legal)", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("hordes=%v want %v", got, want)
		}
	}
}

// TestEnsureRepairsMissingSurvivorHorde：数量合法但全是 loot 时，
// 进岛检查必须补出一股 survivor——种类缺位同样算非法
// （见 docs/架构与玩法/尸群刷新逻辑.md §7.4，合法组合要求 loot 与 survivor 各至少 1 股）。
func TestEnsureRepairsMissingSurvivorHorde(t *testing.T) {
	g, progress := raidTestStore(t, map[string]any{Island1: map[string]any{"survivors": 4}})
	def := islandDef(t, g)
	others := otherCamps(def)
	// 必须注入白天时钟：夜间免袭击窗口（islands_config.nightRaidStartHour..EndHour
	// = 23..8）里 newRaidHorde 一律拒绝发起，补位必然失败。
	// 不注入时这条用例在 23:00–08:00 之间跑会稳定失败，与代码正确性无关。
	now := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	g.WithClock(func() time.Time { return now })
	future := now.Add(3 * time.Hour).UnixMilli()

	p := obj(progress[Island1])
	p["raidHordes"] = []any{
		map[string]any{"id": "l1", "kind": "loot", "targetKind": "other", "target": others[0], "arrivalAt": future, "hordeLevel": 1},
		map[string]any{"id": "l2", "kind": "loot", "targetKind": "other", "target": others[1], "arrivalAt": future, "hordeLevel": 1},
	}
	_ = writeMap(filepath.Join(g.SavesDir, "islands_progress.json"), progress)

	g.EnsureRaidHordeCount()

	reloaded := obj(g.save("islands_progress.json")[Island1])
	gotLoot, gotSurvivor := 0, 0
	for _, v := range arr(reloaded["raidHordes"]) {
		switch str(obj(v)["kind"]) {
		case "loot":
			gotLoot++
		case "survivor":
			gotSurvivor++
		}
	}
	if gotSurvivor == 0 {
		t.Fatalf("no survivor horde after repair: loot=%d survivor=%d", gotLoot, gotSurvivor)
	}
	if gotLoot == 0 {
		t.Fatalf("no loot horde after repair: loot=%d survivor=%d", gotLoot, gotSurvivor)
	}
}

// TestWinHordeDuringProtectionKeepsContract：保护期内打赢一场袭击，
// 不能因此刷出针对玩家营地的尸群，也不能让数量超过 1 股。
func TestWinHordeDuringProtectionKeepsContract(t *testing.T) {
	g, progress, now := storeWithProtection(t, 12)
	def := islandDef(t, g)
	other := otherCamps(def)[0]

	p := obj(progress[Island1])
	p["raidBlockedUntil"] = now.Add(6 * time.Hour).UnixMilli()
	p["raidHordes"] = []any{
		map[string]any{"id": "l1", "kind": "loot", "targetKind": "other", "target": other, "arrivalAt": now.Add(-1 * time.Hour).UnixMilli(), "hordeLevel": 1},
	}
	_ = writeMap(filepath.Join(g.SavesDir, "islands_progress.json"), progress)

	g.WinHorde("l1", 0)

	reloaded := obj(g.save("islands_progress.json")[Island1])
	list := arr(reloaded["raidHordes"])
	if len(list) != 1 {
		t.Fatalf("horde count=%d want 1 after a victory during protection", len(list))
	}
	e := obj(list[0])
	if k := str(e["kind"]); k != "loot" {
		t.Fatalf("kind=%s want loot", k)
	}
	if tg := str(e["target"]); tg == str(def["campLocation"]) {
		t.Fatal("refilled horde must not target the protected player camp")
	}
}

// TestRaidHordeCountStatus 覆盖数量合法性的分类判定本身。
func TestRaidHordeCountStatus(t *testing.T) {
	g, progress, now := storeWithProtection(t, 12)
	def := islandDef(t, g)
	other := otherCamps(def)[0]
	maximum := campHordeMaximum(def)
	minimum, got := raidHordeBounds(def)
	if got != maximum || minimum != maximum-2 {
		t.Fatalf("bounds=[%d,%d] maximum=%d", minimum, got, maximum)
	}
	future := now.Add(time.Hour).UnixMilli()

	p := obj(progress[Island1])
	p["raidHordes"] = []any{}
	if st := g.raidHordeCountStatus(def, p, now); st != raidCountTooFew {
		t.Fatalf("empty count status=%v want too few", st)
	}
	p["raidHordes"] = make([]any, 0, maximum+1)
	for i := 0; i <= maximum; i++ {
		p["raidHordes"] = append(arr(p["raidHordes"]), map[string]any{"id": "h" + strconv.Itoa(i), "kind": "loot", "targetKind": "other", "target": other, "arrivalAt": future})
	}
	if st := g.raidHordeCountStatus(def, p, now); st != raidCountTooMany {
		t.Fatalf("over-cap status=%v want too many", st)
	}
	p["raidHordes"] = []any{map[string]any{"id": "l", "kind": "loot", "targetKind": "other", "target": other, "arrivalAt": future}}
	p["raidBlockedUntil"] = now.Add(time.Hour).UnixMilli()
	if st := g.raidHordeCountStatus(def, p, now); st != raidCountLegal {
		t.Fatalf("protected single loot status=%v want legal", st)
	}
	p["raidHordes"] = append(arr(p["raidHordes"]), map[string]any{"id": "s", "kind": "survivor", "targetKind": "player", "target": str(def["campLocation"]), "arrivalAt": future})
	if st := g.raidHordeCountStatus(def, p, now); st != raidCountProtectedIllegal {
		t.Fatalf("protected two-horde status=%v want illegal", st)
	}
}

// TestRaidSurvivorLossFollowsData：损失由数据表驱动——
// 1~3 级杀 1 人，4 级（Boss）杀 2 人。
func TestRaidSurvivorLossFollowsData(t *testing.T) {
	g, _ := raidTestStore(t, nil)
	cases := []struct {
		horde map[string]any
		want  int
	}{
		{map[string]any{"hordeLevel": 1}, 1},
		{map[string]any{"hordeLevel": 2}, 1},
		{map[string]any{"hordeLevel": 3}, 1},
		{map[string]any{"hordeLevel": 4}, 2},
		{map[string]any{"hordeLevel": 3, "mutationType": 3}, 2},
		{map[string]any{"kind": "boss"}, 2},
		{map[string]any{}, 1},
	}
	for _, c := range cases {
		if got := g.raidSurvivorLoss(hordeFromMap(c.horde)); got != c.want {
			t.Fatalf("horde=%v loss=%d want %d", c.horde, got, c.want)
		}
	}
}

// TestRaidEventMatchesOriginalProtocol：结算后必须下发原版 PlayerCampRaidEvent
// （type=2），带上 hordeId、hordeMutationType，以及以 Currency_Survivors
// 的 configId 表示的幸存者损失。
func TestRaidEventMatchesOriginalProtocol(t *testing.T) {
	g, progress := raidTestStore(t, map[string]any{Island1: map[string]any{"survivors": 5}})
	def := islandDef(t, g)
	ownCamp := str(def["campLocation"])
	now := time.Now().UTC()

	p := obj(progress[Island1])
	p["raidHordes"] = []any{
		map[string]any{"id": "horde-x", "kind": "survivor", "targetKind": "player", "target": ownCamp,
			"arrivalAt": now.Add(-60 * time.Hour).UnixMilli(), "departureAt": now.Add(-70 * time.Hour).UnixMilli(),
			"hordeLevel": 3, "missionConfigId": "", "rewards": []any{}},
	}
	_ = writeMap(filepath.Join(g.SavesDir, "islands_progress.json"), progress)

	state := g.IslandFor(Island1)

	var raid map[string]any
	for _, v := range arr(state["islandEvents"]) {
		e := obj(v)
		if num(e["type"]) == 2 {
			raid = e
			break
		}
	}
	if raid == nil {
		t.Fatal("no Raid event (type 2) in islandEvents")
	}
	if typ := str(raid["$type"]); typ != "Fishlabs.MetaGame.PlayerCampRaidEvent, Assembly-CSharp" {
		t.Fatalf("$type=%q", typ)
	}
	if hid := str(raid["hordeId"]); hid != "horde-x" {
		t.Fatalf("hordeId=%q want horde-x", hid)
	}
	if mt := num(raid["hordeMutationType"]); mt != 2 {
		t.Fatalf("hordeMutationType=%d want 2 (Hard/elite survivor horde)", mt)
	}
	if loc := str(raid["locationId"]); loc != ownCamp {
		t.Fatalf("locationId=%q want own camp", loc)
	}
	results := arr(raid["raidResults"])
	if len(results) != 1 {
		t.Fatalf("raidResults=%v want one survivor entry", results)
	}
	if id := str(obj(results[0])["configId"]); id != SurvivorsGUID {
		t.Fatalf("raidResults configId=%q want %q", id, SurvivorsGUID)
	}
	if amount := num(obj(results[0])["amount"]); amount != 1 {
		t.Fatalf("raidResults amount=%d want 1", amount)
	}
	if sv := num(obj(g.save("islands_progress.json")[Island1])["survivors"]); sv != 4 {
		t.Fatalf("survivors=%d want 4", sv)
	}
}

// TestIslandForArrivalTimeIsPerRoad：客户端按 "arrivalTime - now" 在一条路上插值，
// 所以移动中的尸群必须下发“下一站”的到达时间，并逐节点推进，
// 而不是最终营地到达时间。
func TestIslandForArrivalTimeIsPerRoad(t *testing.T) {
	g, progress := raidTestStore(t, map[string]any{Island1: map[string]any{"survivors": 4}})
	def := islandDef(t, g)

	// 找一对至少需要两条路的出生点/目标组合。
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

	now := time.Now().UTC()
	// 段长从配置取，不写死 2h：roadHours 是可调参数（当前 4h/段）。
	legMs := g.roadSegment().Milliseconds()
	// 已走 0.75 段：仍在第一段上；已走 1.75 段：进入第二段。
	elapsed1 := time.Duration(legMs*3/4) * time.Millisecond
	elapsed2 := time.Duration(legMs*7/4) * time.Millisecond
	horde := map[string]any{
		"id": "horde-move", "kind": "loot", "targetKind": "other", "target": target, "spawn": spawn,
		"departureAt": now.Add(-elapsed1).UnixMilli(),
		"arrivalAt":   now.Add(-elapsed1 + time.Duration(len(route))*time.Duration(legMs)*time.Millisecond).UnixMilli(),
		"legMs":       legMs,
		"hordeLevel":  1, "missionConfigId": "", "rewards": []any{},
	}
	p := obj(progress[Island1])
	p["raidHordes"] = []any{horde}
	_ = writeMap(filepath.Join(g.SavesDir, "islands_progress.json"), progress)

	read := func() map[string]any {
		state := g.IslandFor(Island1)
		for _, v := range arr(state["hordes"]) {
			if str(obj(v)["objectId"]) == "horde-move" {
				return obj(v)
			}
		}
		t.Fatal("horde-move missing from island state")
		return nil
	}

	// 第一段路已过 3/4：仍在第一段上。
	h := read()
	if loc := str(h["locationId"]); loc != spawn {
		t.Fatalf("leg0 locationId=%q want spawn %q", loc, spawn)
	}
	if dest := str(h["destinationLocationId"]); dest != route[0] {
		t.Fatalf("leg0 destination=%q want %q", dest, route[0])
	}
	if len(arr(h["pathToPlayerCamp"])) != len(route)-1 {
		t.Fatalf("leg0 path=%v want %d nodes", h["pathToPlayerCamp"], len(route)-1)
	}

	// 已过 7/4 段：进入第二段路，当前节点前进一个。
	p = obj(progress[Island1])
	horde = obj(arr(p["raidHordes"])[0])
	horde["departureAt"] = now.Add(-elapsed2).UnixMilli()
	_ = writeMap(filepath.Join(g.SavesDir, "islands_progress.json"), progress)
	h = read()
	if loc := str(h["locationId"]); loc != route[0] {
		t.Fatalf("leg1 locationId=%q want %q", loc, route[0])
	}
	if dest := str(h["destinationLocationId"]); dest != route[1] {
		t.Fatalf("leg1 destination=%q want %q", dest, route[1])
	}
	// arrivalTime 必须是当前路段的终点，即出发时间 + 2 段路。
	wantLeg := time.UnixMilli(now.Add(-elapsed2).UnixMilli() + 2*legMs)
	if got, err := time.Parse(time.RFC1123, str(h["arrivalTime"])); err == nil {
		if diff := got.Sub(wantLeg); diff > time.Minute || diff < -time.Minute {
			t.Fatalf("leg1 arrivalTime=%s want ~%s", got, wantLeg)
		}
	} else {
		t.Fatalf("arrivalTime=%q not RFC1123: %v", str(h["arrivalTime"]), err)
	}
}

// TestCampProtectionFollowsOriginalData：发行版 RaidProtectionInHours = 0，
// 因此袭击后不再给营地加保护。
func TestCampProtectionFollowsOriginalData(t *testing.T) {
	g, _ := raidTestStore(t, nil)
	if ms := g.campProtectionMs(); ms != 0 {
		t.Fatalf("campProtectionMs=%d want 0 (RaidProtectionInHours=0)", ms)
	}
	// 已存在的时间戳在到期前仍然有效，但新的结算不能再创建保护。
	def := islandDef(t, g)
	now := time.Now().UTC()
	p := map[string]any{"survivors": 3, "raidHordes": []any{
		map[string]any{"id": "h-over", "kind": "survivor", "targetKind": "player", "target": str(def["campLocation"]),
			"arrivalAt": now.Add(-60 * time.Hour).UnixMilli(), "hordeLevel": 3},
	}}
	g.processRaidAttacks(Island1, def, p, now)
	if ms := int64(num(p["raidBlockedUntil"])); ms != 0 {
		t.Fatalf("raidBlockedUntil=%d want cleared", ms)
	}
	if sv := num(p["survivors"]); sv != 2 {
		t.Fatalf("survivors=%d want 2", sv)
	}
}

// storeWithProtection 复制一份数据目录并把 RaidProtectionInHours 改成指定值，
// 这样即使发行版是 0，也能覆盖到保护期分支。
// 返回的 progress 已预置 4 名幸存者并写入存档。
//
// 时钟固定到 2030-01-02 12:00（gameZone）：newRaidHorde 有夜间免袭击（23:00~08:00），
// 用真实时钟会让这批用例在夜里整片失败（补员/替换都生成不出尸群）。
// 返回的时间必须给用例当 now 用，混用真实时间会让 ±N 小时的时间戳对不上。
func storeWithProtection(t *testing.T, hours float64) (*Store, map[string]any, time.Time) {
	t.Helper()
	root := "../../../server"
	if _, err := os.Stat(root); err != nil {
		t.Skip("workspace server data not available")
	}
	dataDir := t.TempDir()
	// 全局参数在 islands_config.json（拆分后），逐岛定义原样拷贝。
	b, err := os.ReadFile(filepath.Join(root, "islands_config.json"))
	if err != nil {
		t.Fatal(err)
	}
	var data map[string]any
	if err := json.Unmarshal(b, &data); err != nil {
		t.Fatal(err)
	}
	data["raidProtectionHours"] = hours
	out, err := json.Marshal(data)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dataDir, "islands_config.json"), out, 0o644); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"islands.json", "island_roads.json", "horde_templates.json"} {
		src, err := os.ReadFile(filepath.Join(root, name))
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dataDir, name), src, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	saves := t.TempDir()
	progress := map[string]any{Island1: map[string]any{"survivors": 4}}
	if err := writeMap(filepath.Join(saves, "islands_progress.json"), progress); err != nil {
		t.Fatal(err)
	}
	if err := writeMap(filepath.Join(saves, "current_island.json"), map[string]any{"configId": Island1}); err != nil {
		t.Fatal(err)
	}
	fixed := time.Date(2030, 1, 2, 12, 0, 0, 0, gameZone)
	g := MustNew(dataDir, saves)
	g.WithClock(func() time.Time { return fixed })
	return g, progress, fixed
}

// TestSettleOpensProtectionWhenConfigured：RaidProtectionInHours > 0 时，
// 结算会开启保护窗口，并按保护期约定只留 1 股 loot。
func TestSettleOpensProtectionWhenConfigured(t *testing.T) {
	g, _, now := storeWithProtection(t, 2)
	def := obj(g.islandDefs()[Island1])
	ownCamp := str(def["campLocation"])

	p := map[string]any{"survivors": 3, "raidHordes": []any{
		map[string]any{"id": "h-over", "kind": "survivor", "targetKind": "player", "target": ownCamp,
			"arrivalAt": now.Add(-60 * time.Hour).UnixMilli(), "hordeLevel": 3},
	}}
	g.processRaidAttacks(Island1, def, p, now)

	until := int64(num(p["raidBlockedUntil"]))
	want := now.Add(2 * time.Hour).UnixMilli()
	if until < want-60000 || until > want+60000 {
		t.Fatalf("raidBlockedUntil=%d want ~%d (+2h)", until, want)
	}
	list := arr(p["raidHordes"])
	if len(list) != 1 || str(obj(list[0])["kind"]) != "loot" {
		t.Fatalf("protected hordes=%v want exactly one loot", list)
	}
}

// TestNewRaidHordeNeverStacksSpawnPoints：原版
// SpawnOnlyOneMovingHordePerSpawnPoint = 1，同一个出生点同时只能有一支
// 移动中的尸群。补位时若所有出生点都被占用，宁可不生成，也不能叠在一起。
func TestNewRaidHordeNeverStacksSpawnPoints(t *testing.T) {
	g, progress := raidTestStore(t, map[string]any{Island1: map[string]any{"survivors": 2}})
	def := islandDef(t, g)
	now := time.Now().UTC()
	future := now.Add(3 * time.Hour).UnixMilli()
	others := otherCamps(def)

	spawns := []string{}
	for _, v := range arr(def["spawnLocations"]) {
		spawns = append(spawns, str(v))
	}
	if len(spawns) < 2 {
		t.Skip("island needs at least 2 spawn points")
	}

	p := obj(progress[Island1])
	moving := func(spawn string) map[string]any {
		return map[string]any{
			"id": "h-" + spawn, "kind": "loot", "spawn": spawn, "target": others[0],
			"targetKind": "other", "arrivalAt": future,
		}
	}

	// 占掉除最后一个以外的所有出生点。
	list := []any{}
	for _, sp := range spawns[:len(spawns)-1] {
		list = append(list, moving(sp))
	}
	p["raidHordes"] = list

	for i := 0; i < 50; i++ {
		h, ok := g.newRaidHorde(Island1, def, p, now, "loot", "", false)
		if !ok {
			continue
		}
		if h.Spawn != spawns[len(spawns)-1] {
			t.Fatalf("spawn=%s want only the free one %s", h.Spawn, spawns[len(spawns)-1])
		}
	}

	// 全部占用：必须放弃生成，而不是复用出生点。
	list = []any{}
	for _, sp := range spawns {
		list = append(list, moving(sp))
	}
	p["raidHordes"] = list
	for i := 0; i < 20; i++ {
		if h, ok := g.newRaidHorde(Island1, def, p, now, "loot", "", false); ok {
			t.Fatalf("spawned on occupied point %s; want refusal", h.Spawn)
		}
	}
}

// TestNewRaidHordeSpreadsTargets：已有尸群正在打的营地不再重复派兵，
// 避免两股尸群同路同目标、图标重叠。
func TestNewRaidHordeSpreadsTargets(t *testing.T) {
	g, progress := raidTestStore(t, map[string]any{Island1: map[string]any{"survivors": 2}})
	def := islandDef(t, g)
	now := time.Now().UTC()
	others := otherCamps(def)
	if len(others) < 2 {
		t.Skip("island needs at least 2 other camps")
	}

	p := obj(progress[Island1])
	p["raidHordes"] = []any{map[string]any{
		"id": "h-busy", "kind": "survivor", "spawn": str(arr(def["spawnLocations"])[0]),
		"target": others[0], "targetKind": "other", "arrivalAt": now.Add(3 * time.Hour).UnixMilli(),
	}}

	for i := 0; i < 50; i++ {
		h, ok := g.newRaidHorde(Island1, def, p, now, "loot", "", false)
		if !ok {
			continue
		}
		if h.Target == others[0] {
			t.Fatalf("target %s already under attack; want another camp", h.Target)
		}
	}
}

// TestNewRaidHordeSharesSpawnWhenIslandTooSmall：出生点比合法下限还少时
// （Island_11 只有 1 个）允许共用，否则数量会一路掉到 1 股。
func TestNewRaidHordeSharesSpawnWhenIslandTooSmall(t *testing.T) {
	g, progress := raidTestStore(t, map[string]any{Island1: map[string]any{"survivors": 2}})
	def := islandDef(t, g)
	// 夜间免袭击（23:00~08:00）会让 newRaidHorde 直接返回 false，
	// 用例在夜里跑就会误报“共享出生点失效” —— 固定到白天。
	now := time.Date(2030, 1, 2, 12, 0, 0, 0, gameZone)
	g.WithClock(func() time.Time { return now })
	spawns := arr(def["spawnLocations"])
	if len(spawns) == 0 {
		t.Skip("no spawn points")
	}

	small := map[string]any{}
	for k, v := range def {
		small[k] = v
	}
	small["spawnLocations"] = []any{spawns[0]}
	small["campHordeMaximumCount"] = 4

	p := obj(progress[Island1])
	p["raidHordes"] = []any{map[string]any{
		"id": "h-only", "kind": "loot", "spawn": str(spawns[0]),
		"target": str(arr(def["allCamps"])[0]), "targetKind": "other",
		"arrivalAt": now.Add(3 * time.Hour).UnixMilli(),
	}}

	ok := false
	for i := 0; i < 20; i++ {
		if _, spawned := g.newRaidHorde(Island1, small, p, now, "loot", "", false); spawned {
			ok = true
			break
		}
	}
	if !ok {
		t.Fatal("expected a shared-spawn fallback while below the legal minimum")
	}
}

// TestWinHordeAccumulatesKills：胜利响应必须把本次 killedZombies 累加进
// bonus_box.json.kills，并出现在返回的 counter.countersAsList 里，
// 客户端 BonusBoxUiElement 读的就是这个值（ZOMBIES_KILLED）。
func TestWinHordeAccumulatesKills(t *testing.T) {
	g, progress := raidTestStore(t, map[string]any{Island1: map[string]any{"survivors": 2}})
	def := islandDef(t, g)
	p := obj(progress[Island1])
	p["raidHordes"] = []any{map[string]any{
		"id": "h1", "kind": "loot", "targetKind": "other",
		"target":    otherCamps(def)[0],
		"spawn":     str(arr(def["spawnLocations"])[0]),
		"arrivalAt": time.Now().Add(2 * time.Hour).UnixMilli(), "hordeLevel": 1,
	}}
	if err := writeMap(filepath.Join(g.SavesDir, "bonus_box.json"), map[string]any{"kills": 100}); err != nil {
		t.Fatal(err)
	}
	_ = writeMap(filepath.Join(g.SavesDir, "islands_progress.json"), progress)

	resp := g.WinHorde("h1", 17)

	if got := num(obj(g.save("bonus_box.json"))["kills"]); got != 117 {
		t.Fatalf("kills=%d want 117", got)
	}
	counters := arr(obj(resp["itemRewardResponse"])["counter"].(map[string]any)["countersAsList"])
	found := false
	for _, cv := range counters {
		c := obj(cv)
		if str(c["type"]) == "ZOMBIES_KILLED" {
			found = true
			if num(c["value"]) != 117 {
				t.Fatalf("counter=%d want 117", num(c["value"]))
			}
		}
	}
	if !found {
		t.Fatal("response counter must contain ZOMBIES_KILLED")
	}
	if got := num(obj(g.Profile()["counters"])["countersAsList"].([]any)[0].(map[string]any)["value"]); got != 117 {
		t.Fatalf("profile counter=%d want 117", got)
	}
}

// TestLoseHordeStillCountsKills：打输也计入击杀（请求体同样带 killedZombies），
// 但不能因此加幸存者/扣错东西。
func TestLoseHordeStillCountsKills(t *testing.T) {
	g, progress := raidTestStore(t, map[string]any{Island1: map[string]any{"survivors": 3}})
	def := islandDef(t, g)
	ownCamp := str(def["campLocation"])
	if err := writeMap(filepath.Join(g.SavesDir, "bonus_box.json"), map[string]any{"kills": 5}); err != nil {
		t.Fatal(err)
	}
	p := obj(progress[Island1])
	p["raidHordes"] = []any{map[string]any{
		"id": "h1", "kind": "survivor", "targetKind": "player", "target": ownCamp,
		"spawn": str(arr(def["spawnLocations"])[0]), "rewards": []any{},
		"arrivalAt": time.Now().Add(-time.Hour).UnixMilli(), "hordeLevel": 3,
	}}
	_ = writeMap(filepath.Join(g.SavesDir, "islands_progress.json"), progress)

	g.LoseHorde("h1", 9)

	if got := num(obj(g.save("bonus_box.json"))["kills"]); got != 14 {
		t.Fatalf("kills=%d want 14", got)
	}
	if got := num(obj(g.save("islands_progress.json")[Island1])["survivors"]); got != 3 {
		t.Fatalf("survivors=%d want 3 (lose must not add survivors)", got)
	}
}
