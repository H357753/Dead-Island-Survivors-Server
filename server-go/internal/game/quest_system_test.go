// 本文件覆盖任务体系这次改动锁定的契约：
//   - 营地尸群奖励按档位取 CampMission 列（Easy/Hard/Boss 三档分层）；
//   - 侧任务胜利只结算 objectId 命中的那一条；
//   - 无人防守的袭击除减员外还掠夺金属。
//
// 数据一律取 workspace 的 server/*.json，不硬编码奖励数值。
package game

import (
	"path/filepath"
	"strconv"
	"testing"
	"time"
)

// TestCampMissionRewardsFollowTier 锁住“收益由档位决定”：
// 同一座岛的 Easy / Hard / Boss 三档必须取到不同的列。
func TestCampMissionRewardsFollowTier(t *testing.T) {
	g, _ := worldTestStore(t, Island1, map[string]any{"survivors": 0}, time.Now())
	def := islandDef(t, g)

	easy := survivorsInRewards(g.campMissionRewards(def, 0))
	hard := survivorsInRewards(g.campMissionRewards(def, 2))
	boss := survivorsInRewards(g.campMissionRewards(def, 3))
	if easy != 0 || hard <= 0 || boss <= hard {
		t.Fatalf("档位奖励没有分层: easy=%d hard=%d boss=%d", easy, hard, boss)
	}
	if len(g.campMissionRewards(def, 3)) == 0 {
		t.Fatal("Boss 档奖励为空，CampMission 表没取到 boss 列")
	}
}

// TestEventBossConfigPrefersBossTier 锁住事件尸群的 Boss 模块来源：
// 数据里有 Easy/Hard 任务也带 bossConfigGuid，不能拿它们渲染事件 Boss。
func TestEventBossConfigPrefersBossTier(t *testing.T) {
	def := map[string]any{"stages": []any{map[string]any{"camps": []any{
		map[string]any{"tier": 0, "bossConfigGuid": "easy-module"},
		map[string]any{"tier": 2, "bossConfigGuid": "hard-module"},
		map[string]any{"tier": 3, "bossConfigGuid": "boss-module"},
	}}}}
	stage := obj(arr(def["stages"])[0])
	if got := eventBossConfig(def, stage); got != "boss-module" {
		t.Fatalf("应取 Boss 档模块，实际 %q", got)
	}
}

// TestSideMissionWinClearsOnlyTarget 是“一次胜利结算全部侧任务”的回归。
//
// 旧实现里的 `horde != "side-tutorial-gas-1"` 让任何带该 id 的请求把整个
// sideMissions 清空、逐条发奖并入冷却；现在只认 objectId 命中的那一条。
func TestSideMissionWinClearsOnlyTarget(t *testing.T) {
	now := time.Date(2030, 1, 1, 12, 0, 0, 0, time.UTC)
	g, progress := raidTestStore(t, map[string]any{Island1: map[string]any{"survivors": 0, "metal": 0}})
	g.WithClock(func() time.Time { return now })
	def := islandDef(t, g)
	stage := currentStage(def, obj(progress[Island1]))

	byLoc := map[string]map[string]any{}
	for _, v := range arr(stage["sides"]) {
		s := obj(v)
		if _, ok := byLoc[str(s["locationId"])]; !ok {
			byLoc[str(s["locationId"])] = s
		}
	}
	if len(byLoc) < 2 {
		t.Skip("当前阶段侧任务地点不足两个")
	}
	entries := []any{}
	slots := []int{}
	for _, s := range byLoc {
		slot := sideMissionSlot(def, str(s["locationId"]))
		entries = append(entries, g.sideMissionEntry(def, slot, s, now))
		slots = append(slots, slot)
	}
	p := obj(progress[Island1])
	p["sideMissions"] = entries
	p["sideCooldowns"] = []any{}
	p["sideCleared"] = []any{}
	if err := writeMap(filepath.Join(g.SavesDir, "islands_progress.json"), progress); err != nil {
		t.Fatal(err)
	}

	target := "side-i" + strconv.Itoa(slots[0])
	g.WinHorde(target, 0)

	// 结算路径末尾会调 Island()，processSideMissions 可能把空地点补满，
	// 所以按 objectId 判断“哪条被清掉”，不看条数。
	after := islandProgress(t, g.SavesDir, Island1)
	ids := sideMissionIDs(after)
	if ids[target] {
		t.Fatalf("命中的侧任务没有被清掉: %v", ids)
	}
	other := "side-i" + strconv.Itoa(slots[1])
	if !ids[other] {
		t.Fatalf("没被命中的侧任务也被清掉了: %v", ids)
	}
	if n := len(arr(after["sideCooldowns"])); n != 1 {
		t.Fatalf("只应给命中地点加冷却，实际 %d 条", n)
	}
	if n := len(arr(after["sideCleared"])); n != 1 {
		t.Fatalf("sideCleared 只应记一条，实际 %d 条", n)
	}
}

// sideMissionIDs 把存档里的侧任务列表转成 objectId 集合。
func sideMissionIDs(p map[string]any) map[string]bool {
	out := map[string]bool{}
	for _, v := range arr(p["sideMissions"]) {
		out["side-i"+strconv.Itoa(num(obj(v)["slot"]))] = true
	}
	return out
}

// TestSideMissionTutorialIDDoesNotClearAll 锁住那个死特例已经删掉：
// 不存在的 id 不应动到任何侧任务。
func TestSideMissionTutorialIDDoesNotClearAll(t *testing.T) {
	now := time.Date(2030, 1, 1, 12, 0, 0, 0, time.UTC)
	g, progress := raidTestStore(t, map[string]any{Island1: map[string]any{"survivors": 0, "metal": 0}})
	g.WithClock(func() time.Time { return now })
	def := islandDef(t, g)
	stage := currentStage(def, obj(progress[Island1]))
	side := sideConfigFor(stage, str(obj(arr(stage["sides"])[0])["locationId"]), "")
	slot := sideMissionSlot(def, str(side["locationId"]))
	entry := g.sideMissionEntry(def, slot, side, now)

	p := obj(progress[Island1])
	p["sideMissions"] = []any{entry}
	if err := writeMap(filepath.Join(g.SavesDir, "islands_progress.json"), progress); err != nil {
		t.Fatal(err)
	}

	g.WinHorde("side-tutorial-gas-1", 0)

	after := islandProgress(t, g.SavesDir, Island1)
	if !sideMissionIDs(after)["side-i"+strconv.Itoa(slot)] {
		t.Fatal("未知 id 把原侧任务清掉了")
	}
	if n := len(arr(after["sideCooldowns"])); n != 0 {
		t.Fatalf("未知 id 不应产生冷却，实际 %d 条", n)
	}
	if n := len(arr(after["sideCleared"])); n != 0 {
		t.Fatalf("未知 id 不应写 sideCleared，实际 %d 条", n)
	}
}

// TestSideMissionRespawnKeepsLocationSlot 锁住 objectId 的稳定性：
// 冷却结束重生时槽位必须回到地点下标，否则客户端会把同一个侧任务当新对象重建。
func TestSideMissionRespawnKeepsLocationSlot(t *testing.T) {
	now := time.Date(2030, 1, 1, 12, 0, 0, 0, time.UTC)
	g, _ := worldTestStore(t, Island1, map[string]any{"survivors": 0, "metal": 0}, now)
	def := islandDef(t, g)
	p := map[string]any{"survivors": 0}
	stage := currentStage(def, p)

	side := obj(arr(stage["sides"])[0])
	loc := str(side["locationId"])
	want := sideMissionSlot(def, loc)
	if want <= 0 {
		t.Skip("首条侧任务的地点下标就是 0，测不出槽位漂移")
	}
	p["sideMissions"] = []any{}
	p["sideCooldowns"] = []any{map[string]any{
		"slot": 0, "locationId": loc, "missionGuid": str(side["guid"]),
		"availableAt": now.Add(-time.Hour).UnixMilli(),
	}}

	g.processSideMissions(Island1, def, stage, p, now)

	for _, v := range arr(p["sideMissions"]) {
		e := obj(v)
		if str(e["locationId"]) == loc && num(e["slot"]) != want {
			t.Fatalf("重生后槽位漂移: got=%d want=%d", num(e["slot"]), want)
		}
	}
}

// TestRaidHordeExpiresAtUsesRaidHours 锁住袭击窗口的单位。
//
// 曾经的 bug：`raidHordeOut` 收到的是小时数却被当成毫秒直接相加，
// expiresAt 只比抵达时间晚 48 毫秒，客户端倒计时一开局就归零。
func TestRaidHordeExpiresAtUsesRaidHours(t *testing.T) {
	now := time.Date(2030, 1, 1, 0, 0, 0, 0, time.UTC)
	g, _ := worldTestStore(t, Island1, map[string]any{"survivors": 0}, now)
	arrival := now.Add(-time.Hour).UnixMilli()
	h := Horde{
		ID: "h-exp", Kind: "loot", Spawn: "spawn", Target: "target", TargetKind: "player",
		HordeLevel: 1, DepartureAt: now.Add(-5 * time.Hour).UnixMilli(), ArrivalAt: arrival,
	}
	v := g.newIslandView(Island1)
	out := v.raidHordeOut(h, 48)
	if got, want := str(out["expiresAt"]), fmtGMT(arrival+48*3600000); got != want {
		t.Fatalf("袭击窗口单位错误: got=%q want=%q", got, want)
	}
}

// TestCampHordeGivesBasicBox 锁住原版的第二条奖励支路：
// 任务布尔 boxReward 命中时，除奖励表外还要多补 1 个箱子，银箱/金箱随机。
// 这里固定 randN=0，断言落在银箱（BasicBox）分支。
func TestCampHordeGivesBasicBox(t *testing.T) {
	now := time.Date(2030, 1, 1, 12, 0, 0, 0, time.UTC)
	g, _ := worldTestStore(t, Island1, map[string]any{"survivors": 0, "metal": 0}, now)
	g.WithRand(func(int) int { return 0 }, func() float64 { return 0 })
	def := islandDef(t, g)
	p := map[string]any{"survivors": 0, "metal": 0}

	h, ok := g.newRaidHorde(Island1, def, p, now, "loot", "", false)
	if !ok {
		t.Fatal("loot 尸群生成失败")
	}
	boxes := 0
	for _, r := range h.Rewards {
		if r.GUID == BasicBoxGUID {
			boxes += r.Amount
		}
	}
	if boxes != 1 {
		t.Fatalf("营地尸群应额外带 1 个 BasicBox，实际 %d", boxes)
	}
}

// TestBoxRewardLevelFromTable 锁住奖励项的 level 落到箱子实例上：
// 传奇箱按岛给等级（Island_1 = 1），不能再一律按岛索引定档。
func TestBoxRewardLevelFromTable(t *testing.T) {
	now := time.Date(2030, 1, 1, 12, 0, 0, 0, time.UTC)
	g, _ := worldTestStore(t, Island1, map[string]any{"survivors": 0}, now)
	def := islandDef(t, g)

	var want *Reward
	for _, r := range g.campMissionRewards(def, 3) {
		if g.Data.Boxes != nil && g.Data.Boxes.Boxes[r.GUID] != nil && r.Level > 0 {
			want = &r
			break
		}
	}
	if want == nil {
		t.Skip("Boss 档没有带等级字段的箱子")
	}
	g.grantRewards([]Reward{*want})

	inst := arr(g.save("boxes.json")["instances"])
	if len(inst) == 0 {
		t.Fatal("没有生成箱子实例")
	}
	last := obj(inst[len(inst)-1])
	if num(last["level"]) != want.Level {
		t.Fatalf("箱子档位应取奖励表 level: got=%d want=%d", num(last["level"]), want.Level)
	}
	if num(last["islandIndex"]) != g.boxIslandIndex() {
		t.Fatalf("卡池索引应仍是当前岛: got=%d want=%d", num(last["islandIndex"]), g.boxIslandIndex())
	}
}

// TestRaidLootsMetal 锁住掠夺支路：袭击结算按 raidFactors 扣岛屿金属。
func TestRaidLootsMetal(t *testing.T) {
	fixed := time.Date(2030, 1, 2, 3, 0, 0, 0, time.UTC)
	g, progress := raidTestStore(t, map[string]any{Island1: map[string]any{
		"metal": 1000, "survivors": 2, "survivorsPeak": 2,
	}})
	g.WithClock(func() time.Time { return fixed })
	writeSurvivorStock(t, g, 2)

	p := obj(progress[Island1])
	p["raidHordes"] = []any{raidHorde(t, g, fixed, "survivor", []any{
		map[string]any{"guid": SurvivorsGUID, "amount": 1},
	})}
	if err := writeMap(filepath.Join(g.SavesDir, "islands_progress.json"), progress); err != nil {
		t.Fatal(err)
	}

	g.Island()

	after := islandProgress(t, g.SavesDir, Island1)
	if got := num(after["metal"]); got >= 1000 {
		t.Fatalf("袭击没有掠夺金属: metal=%d", got)
	}
	if got := num(after["survivors"]); got != 1 {
		t.Fatalf("幸存者减员错误: survivors=%d", got)
	}
}

// TestSideMissionCooldownUsesIslandData 是「岛屿敌人不再刷新」的回归。
//
// 冷却必须取 IslandConfig.SideMissionRespawnTimeInMinutes（发行版 240 分钟）。
// 早期实现写死 24h + 0~12h：岛上一共只有两三个侧任务地点，两处一清空，
// 全岛侧任务会空一整天，客户端看着就是敌人再也不刷新。
func TestSideMissionCooldownUsesIslandData(t *testing.T) {
	now := time.Date(2030, 1, 1, 12, 0, 0, 0, time.UTC)
	g, _ := worldTestStore(t, Island1, map[string]any{"survivors": 0, "metal": 0}, now)
	def := islandDef(t, g)
	if got, want := g.sideMissionRespawnDelay(def), 240*time.Minute; got != want {
		t.Fatalf("冷却应为 %v（数据字段），实际 %v", want, got)
	}

	p := map[string]any{"survivors": 0, "metal": 0}
	stage := currentStage(def, p)
	side := obj(arr(stage["sides"])[0])
	slot := sideMissionSlot(def, str(side["locationId"]))
	p["sideMissions"] = []any{map[string]any{
		"slot": slot, "locationId": str(side["locationId"]),
		"missionGuid": str(side["guid"]), "mode": num(side["mode"]), "tier": num(side["tier"]),
		"rewards": []any{}, "spawnedAt": now.UnixMilli(),
		"expiresAt": now.Add(time.Hour).UnixMilli(),
	}}
	g.saveIslandProgress(Island1, p)

	g.WinHorde("side-i"+strconv.Itoa(slot), 0)
	after := islandProgress(t, g.SavesDir, Island1)
	cooldowns := arr(after["sideCooldowns"])
	if len(cooldowns) != 1 {
		t.Fatalf("应写入 1 条冷却，实际 %d", len(cooldowns))
	}
	cd := obj(cooldowns[0])
	if got := int64(num(cd["availableAt"])); got != now.Add(240*time.Minute).UnixMilli() {
		t.Fatalf("冷却到期时间应为 4 小时后，实际 %s", time.UnixMilli(got))
	}

	// 4 小时后这个世界推进应该把该地点补回来，而不是继续空着。
	g.processSideMissions(Island1, def, stage, after, now.Add(241*time.Minute))
	if n := len(arr(after["sideMissions"])); n == 0 {
		t.Fatal("冷却结束后侧任务没有补刷")
	}
}
