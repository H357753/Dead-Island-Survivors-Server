// 本文件覆盖“当前岛屿世界”的三件事：尸群目的地可解析（locations 覆盖道路节点）、
// 侧任务的生成与奖励、限时任务（事件尸群）的生命周期与结算。
// 数据一律取 workspace 的 server/*.json，不硬编码奖励数值。
package game

import (
	"math/rand"
	"os"
	"path/filepath"
	"strconv"
	"testing"
	"time"
)

const island2 = "88c1a83888ff9044cb35e481ae014b37"

// worldTestStore 构造只影响指定岛的最小存档，并用固定时钟/随机源。
func worldTestStore(t *testing.T, cfg string, progress map[string]any, now time.Time) (*Store, string) {
	t.Helper()
	root := "../../../server"
	if _, err := os.Stat(filepath.Join(root, "islands.json")); err != nil {
		t.Skip("workspace server data not available")
	}
	dir := t.TempDir()
	writeDailySave(t, dir, "current_island.json", map[string]any{"configId": cfg})
	writeDailySave(t, dir, "islands_progress.json", map[string]any{cfg: progress})
	rng := rand.New(rand.NewSource(7))
	return MustNew(root, dir).WithClock(func() time.Time { return now }).WithRand(rng.Intn, rng.Float64), dir
}

// islandProgress 读回某座岛的进度（IslandFor 会补刷并落盘）。
func islandProgress(t *testing.T, dir, cfg string) map[string]any {
	t.Helper()
	return obj(readMap(filepath.Join(dir, "islands_progress.json"))[cfg])
}

// TestIslandLocationsCoverRoadNodes 是“尸群目的地”的回归：
// 客户端的 destinationLocationId 必须能在 islandState.locations 里解析到，
// 否则 IslandHorde.HasDestination=false，尸群会被钉在节点上、也不画红线。
func TestIslandLocationsCoverRoadNodes(t *testing.T) {
	now := time.Date(2026, 10, 28, 4, 0, 0, 0, time.UTC)
	g, _ := worldTestStore(t, island2, map[string]any{"survivors": 0, "metal": 0}, now)

	def := obj(g.islandDefs()[island2])
	// 找一条至少两段路的路线，让当前目的地是“道路中间节点”而不是营地。
	spawn, target, route := "", "", []string{}
	for _, sv := range arr(def["spawnLocations"]) {
		for _, cv := range arr(def["allCamps"]) {
			if r := g.roadPath(island2, str(sv), str(cv)); len(r) >= 2 {
				spawn, target, route = str(sv), str(cv), r
				break
			}
		}
		if spawn != "" {
			break
		}
	}
	if spawn == "" {
		t.Skip("没有多段路线")
	}
	departure := now.Add(-time.Hour).UnixMilli()
	leg := int64(4 * 3600000)
	p := map[string]any{"survivors": 0, "metal": 0}
	setRaidHordes(p, []Horde{{
		ID: "horde-dest", Kind: "loot", Spawn: spawn, Target: target, TargetKind: "other",
		HordeLevel: 1, DepartureAt: departure,
		ArrivalAt: departure + int64(len(route))*leg, LegMs: leg,
	}})
	if err := writeMap(filepath.Join(g.SavesDir, "islands_progress.json"), map[string]any{island2: p}); err != nil {
		t.Fatal(err)
	}

	out := g.IslandFor(island2)
	locs := map[string]bool{}
	for _, v := range arr(out["locations"]) {
		locs[str(obj(v)["configId"])] = true
	}
	// 全部道路节点都要下发。
	for _, rv := range arr(obj(g.data("island_roads.json")[island2])["roads"]) {
		r := obj(rv)
		for _, node := range []string{str(r["a"]), str(r["b"])} {
			if !locs[node] {
				t.Fatalf("道路节点 %s 不在 locations 里，客户端无法解析尸群目的地", node)
			}
		}
	}
	// 当前在途尸群的下一站必须是已下发的节点。
	found := false
	for _, v := range arr(out["hordes"]) {
		h := obj(v)
		if str(h["objectId"]) != "horde-dest" {
			continue
		}
		found = true
		if dest := str(h["destinationLocationId"]); dest != route[0] {
			t.Fatalf("destinationLocationId=%q want %q", dest, route[0])
		}
		if !locs[str(h["destinationLocationId"])] {
			t.Fatalf("目的地 %q 不在 locations 里", str(h["destinationLocationId"]))
		}
	}
	if !found {
		t.Fatal("horde-dest 未出现在 hordes 里")
	}
}

// TestSideMissionsSeededWithIslandRewards 覆盖“新岛一个侧任务都刷不出来”的老问题：
// 补到 IslandConfig.SideMissionHordeSpawnCount，并按任务类型 × 档位锁定奖励。
func TestSideMissionsSeededWithIslandRewards(t *testing.T) {
	now := time.Date(2026, 10, 28, 4, 0, 0, 0, time.UTC)
	g, dir := worldTestStore(t, Island1, map[string]any{"survivors": 0, "metal": 0}, now)
	def := islandDef(t, g)
	stage := obj(arr(def["stages"])[0])

	g.IslandFor(Island1)
	sides := arr(islandProgress(t, dir, Island1)["sideMissions"])
	if want := sideMissionMax(def); len(sides) != want {
		t.Fatalf("侧任务=%d want %d", len(sides), want)
	}
	locs := map[string]bool{}
	for _, v := range sides {
		e := obj(v)
		loc := str(e["locationId"])
		if locs[loc] {
			t.Fatalf("同一地点刷出两个侧任务: %s", loc)
		}
		locs[loc] = true
		if sideConfigFor(stage, loc, str(e["missionGuid"])) == nil {
			t.Fatalf("侧任务不在当前阶段配置里: %v", e)
		}
		want := g.islandMissionRewards(def, num(e["mode"]), num(e["tier"]))
		if len(want) == 0 {
			t.Fatalf("奖励表取不到奖励: %v", e)
		}
		got := rewardsFromJSON(arr(e["rewards"]))
		if len(got) != len(want) {
			t.Fatalf("奖励条数=%d want %d（%v）", len(got), len(want), e)
		}
		for i := range want {
			if got[i] != want[i] {
				t.Fatalf("奖励[%d]=%v want %v", i, got[i], want[i])
			}
		}
		if int64(num(e["expiresAt"])) <= now.UnixMilli() {
			t.Fatalf("侧任务已过期: %v", e)
		}
	}

	// 幂等：再轮询一次不新增、不换 id（客户端按 objectId 合并）。
	before := map[string]bool{}
	for _, v := range sides {
		before["side-i"+strconv.Itoa(num(obj(v)["slot"]))] = true
	}
	out := g.IslandFor(Island1)
	after := map[string]bool{}
	for _, v := range arr(out["hordes"]) {
		id := str(obj(v)["objectId"])
		if len(id) >= 6 && id[:6] == "side-i" {
			after[id] = true
		}
	}
	if len(after) != len(before) {
		t.Fatalf("二次轮询侧任务数=%d want %d", len(after), len(before))
	}
	for id := range before {
		if !after[id] {
			t.Fatalf("侧任务 %s 在二次轮询后消失", id)
		}
	}
}

// TestSideMissionWinGrantsTableRewards 覆盖侧任务结算：按存档锁定的奖励发放，
// 幸存者任务还要同步“两本账”，并写入冷却。
func TestSideMissionWinGrantsTableRewards(t *testing.T) {
	now := time.Date(2026, 10, 28, 4, 0, 0, 0, time.UTC)
	g, dir := worldTestStore(t, Island1, map[string]any{"survivors": 0, "metal": 0}, now)
	def := islandDef(t, g)
	// 造一条幸存者侧任务（Island_1 阶段 2 才有，直接按配置生成记录）。
	stage := obj(arr(def["stages"])[2])
	var side map[string]any
	for _, v := range arr(stage["sides"]) {
		if num(obj(v)["mode"]) == 3 {
			side = obj(v)
			break
		}
	}
	if side == nil {
		t.Skip("当前数据没有 Survivor 侧任务")
	}
	p := map[string]any{"survivors": 0, "metal": 0}
	p["sideMissions"] = []any{g.sideMissionEntry(def, 0, side, now)}
	p["sideCooldowns"] = []any{}
	if err := writeMap(filepath.Join(g.SavesDir, "islands_progress.json"), map[string]any{Island1: p}); err != nil {
		t.Fatal(err)
	}

	res := g.WinHorde("side-i0", 3)
	rewards := g.islandMissionRewards(def, 3, num(side["tier"]))
	if got := len(arr(obj(res["itemRewardResponse"])["rewardItems"])); got != len(rewards) {
		t.Fatalf("rewardItems=%d want %d", got, len(rewards))
	}
	after := islandProgress(t, dir, Island1)
	// 打掉的地点进入冷却，不能在原地立刻重生（其它空地点允许补位）。
	cleared := str(side["locationId"])
	for _, v := range arr(after["sideMissions"]) {
		if str(obj(v)["locationId"]) == cleared {
			t.Fatalf("打掉的地点 %s 立刻重生了: %v", cleared, obj(v))
		}
	}
	if n := len(arr(after["sideMissions"])); n > sideMissionMax(def) {
		t.Fatalf("侧任务=%d 超过上限 %d", n, sideMissionMax(def))
	}
	cooled := false
	for _, v := range arr(after["sideCooldowns"]) {
		if str(obj(v)["locationId"]) == cleared {
			cooled = true
		}
	}
	if !cooled {
		t.Fatalf("侧任务冷却里没有 %s", cleared)
	}
	// SurvivorMission 的奖励表只有 Coins 1 + 侧任务箱；幸存者按 mode 兜底 +1。
	if got := num(after["survivors"]); got < 1 {
		t.Fatalf("幸存者=%d want >=1（Survivor 侧任务必须救人）", got)
	}
	if got := num(obj(obj(g.save("shop_bank.json")["items"])[SurvivorsGUID])["amount"]); got != num(after["survivors"]) {
		t.Fatalf("库存幸存者=%d 与进度 %d 不相等", got, num(after["survivors"]))
	}
	// 事件栏要留一条战斗胜利。
	found := false
	for _, v := range arr(after["eventLog"]) {
		e := obj(v)
		if str(e["hordeId"]) == "side-i0" && num(e["type"]) == eventBattle && num(e["battleResult"]) == 0 {
			found = true
		}
	}
	if !found {
		t.Fatal("侧任务胜利没有写入 Battle 事件")
	}
}

// TestEventHordeLifecycle 覆盖限时任务：到点刷出 → 停留到期 → 重新计时 → 再刷。
func TestEventHordeLifecycle(t *testing.T) {
	now := time.Date(2026, 10, 28, 4, 0, 0, 0, time.UTC)
	wait := 31 * time.Hour // Island_2: EventHordeSpawnAfterHours=30
	stay := 25 * time.Hour // EventHordeStaysHours=24
	g, dir := worldTestStore(t, island2, map[string]any{
		"survivors": 0, "metal": 0,
		"eventAnchorAt": now.Add(-wait).UnixMilli(),
	}, now)
	def := obj(g.islandDefs()[island2])
	mission := eventMission(obj(arr(def["stages"])[0]))
	if mission == nil {
		t.Skip("当前阶段没有事件任务")
	}

	out := g.IslandFor(island2)
	list := arr(out["eventHordes"])
	if len(list) != 1 {
		t.Fatalf("eventHordes=%d want 1", len(list))
	}
	e := obj(list[0])
	horde := obj(e["islandHordeResponse"])
	if got := str(e["locationId"]); got != str(def["eventLocation"]) {
		t.Fatalf("事件地点=%q want %q", got, str(def["eventLocation"]))
	}
	if got := str(horde["missionConfigId"]); got != str(mission["guid"]) {
		t.Fatalf("missionConfigId=%q want %q", got, str(mission["guid"]))
	}
	want := g.campMissionRewards(def, 3)
	if got := len(arr(horde["rewards"])); got != len(want) {
		t.Fatalf("事件奖励=%d want %d", got, len(want))
	}
	// Boss 渲染：hordeLevel=4 必须有 BossConfig，否则客户端不出模型。
	if got := num(horde["hordeLevel"]); got != 4 {
		t.Fatalf("hordeLevel=%d want 4", got)
	}
	if str(horde["bossHordeModuleGuid"]) == "" {
		t.Fatal("bossHordeModuleGuid 缺失：客户端 IslandHordeView 不会生成 Boss 模型")
	}
	id := str(e["objectId"])

	// 停留期过后：清掉，重新开始计时。
	g.WithClock(func() time.Time { return now.Add(stay) })
	if n := len(arr(g.IslandFor(island2)["eventHordes"])); n != 0 {
		t.Fatalf("停留到期后 eventHordes=%d want 0", n)
	}
	if got := int64(num(islandProgress(t, dir, island2)["eventAnchorAt"])); got != now.Add(stay).UnixMilli() {
		t.Fatalf("到期后 anchor=%d want %d", got, now.Add(stay).UnixMilli())
	}

	// 再等一个完整的等待时长：刷第二只，id 递增。
	next := now.Add(stay).Add(wait).Add(time.Minute)
	g.WithClock(func() time.Time { return next })
	list = arr(g.IslandFor(island2)["eventHordes"])
	if len(list) != 1 {
		t.Fatalf("第二轮 eventHordes=%d want 1", len(list))
	}
	if id2 := str(obj(list[0])["objectId"]); id2 == id {
		t.Fatalf("第二轮 id 未递增: %s", id2)
	}
}

// TestEventHordeWinGrantsOnslaughtRewards 覆盖限时任务结算：发 CampMission boss 档奖励、
// 记击杀进度、清事件并重新计时。
func TestEventHordeWinGrantsOnslaughtRewards(t *testing.T) {
	now := time.Date(2026, 10, 28, 4, 0, 0, 0, time.UTC)
	g, dir := worldTestStore(t, island2, map[string]any{
		"survivors": 0, "metal": 0,
		"eventAnchorAt": now.Add(-31 * time.Hour).UnixMilli(),
	}, now)
	def := obj(g.islandDefs()[island2])
	mission := eventMission(obj(arr(def["stages"])[0]))
	if mission == nil {
		t.Skip("当前阶段没有事件任务")
	}
	list := arr(g.IslandFor(island2)["eventHordes"])
	if len(list) != 1 {
		t.Fatalf("eventHordes=%d want 1", len(list))
	}
	id := str(obj(list[0])["objectId"])

	res := g.WinEventHorde(id, 9)
	rewards := g.campMissionRewards(def, 3)
	if got := len(arr(obj(res["itemRewardResponse"])["rewardItems"])); got != len(rewards) {
		t.Fatalf("rewardItems=%d want %d", got, len(rewards))
	}
	if n := len(arr(obj(res["islandResponse"])["eventHordes"])); n != 0 {
		t.Fatalf("结算后 eventHordes=%d want 0", n)
	}
	if got := num(g.save("bonus_box.json")["kills"]); got != 9 {
		t.Fatalf("击杀进度=%d want 9", got)
	}
	if got := int64(num(islandProgress(t, dir, island2)["eventAnchorAt"])); got != now.UnixMilli() {
		t.Fatalf("结算后 anchor=%d want %d", got, now.UnixMilli())
	}
	// 发奖要真的入账：宝石/金币进银行，箱子生成实例。
	bank := g.save("shop_bank.json")
	for _, r := range rewards {
		switch r.GUID {
		case GemsGUID:
			if got := num(bank["gems"]); got != r.Amount {
				t.Fatalf("宝石=%d want %d", got, r.Amount)
			}
		case CoinGUID:
			if got := num(bank["coins"]); got != r.Amount {
				t.Fatalf("金币=%d want %d", got, r.Amount)
			}
		}
	}
	// 重复结算同一只事件尸群不能二次发奖。
	again := g.WinEventHorde(id, 0)
	if got := len(arr(obj(again["itemRewardResponse"])["rewardItems"])); got != 0 {
		t.Fatalf("重复结算发了 %d 条奖励", got)
	}
}
