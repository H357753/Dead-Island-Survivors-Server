package game

import (
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

// 本文件锁住事件栏（islandEvents）的三条不变量：
//  1. 账本按 id 去重、按时间倒序、按上限截断（超出丢最旧的）；
//  2. 渲染出的对象必须带正确的 $type 与子类字段，废弃类型/空 raidResults 不下发；
//  3. 分页只服务当前岛，page 从 1 开始、空页返回 []。

// islandEventIDs 按顺序取出账本里的 id，便于断言。
func islandEventIDs(p map[string]any) []string {
	out := []string{}
	for _, v := range islandEventLog(p) {
		out = append(out, str(obj(v)["id"]))
	}
	return out
}

// countIslandEvents 统计某类事件的条数。
func countIslandEvents(p map[string]any, typ int) int {
	n := 0
	for _, v := range islandEventLog(p) {
		if num(obj(v)["type"]) == typ {
			n++
		}
	}
	return n
}

// findIslandEvent 按 id 找账本条目（找不到返回空 map）。
func findIslandEvent(p map[string]any, id string) map[string]any {
	for _, v := range islandEventLog(p) {
		if str(obj(v)["id"]) == id {
			return obj(v)
		}
	}
	return map[string]any{}
}

// TestIslandEventLedgerDedupes 验证同 id 只记一条（轮询重复上报不会堆叠）。
func TestIslandEventLedgerDedupes(t *testing.T) {
	g, _ := raidTestStore(t, nil)
	p := map[string]any{}
	ev := map[string]any{"id": "evt-a", "type": eventZombiesApproaching, "timeStamp": int64(1000)}
	if !g.appendIslandEvent(p, ev) {
		t.Fatal("首次追加应返回 true")
	}
	if g.appendIslandEvent(p, ev) {
		t.Fatal("重复 id 应返回 false")
	}
	if got := islandEventIDs(p); len(got) != 1 || got[0] != "evt-a" {
		t.Fatalf("账本=%v want [evt-a]", got)
	}
}

// TestIslandEventLedgerTrimsOldest 验证超上限时丢最旧的，且保持时间倒序。
func TestIslandEventLedgerTrimsOldest(t *testing.T) {
	g, _ := raidTestStore(t, nil)
	limit := g.eventLogLimit()
	if limit <= 0 || limit > 1000 {
		t.Fatalf("eventLogLimit=%d 不合理", limit)
	}
	p := map[string]any{}
	base := int64(1_700_000_000_000)
	for i := 0; i < limit+5; i++ {
		g.appendIslandEvent(p, map[string]any{
			"id": "evt-" + strconv.Itoa(i), "type": eventZombiesApproaching,
			"timeStamp": base + int64(i)*1000,
		})
	}
	if n := len(islandEventLog(p)); n != limit {
		t.Fatalf("账本长度=%d want %d", n, limit)
	}
	if hasIslandEvent(islandEventLog(p), "evt-0") {
		t.Fatal("最旧的事件应被截掉")
	}
	// 落盘是追加顺序，展示顺序由 islandEventLogSorted 负责（最新在前）。
	sorted := islandEventLogSorted(p)
	if first := str(obj(sorted[0])["id"]); first != "evt-"+strconv.Itoa(limit+4) {
		t.Fatalf("展示首条=%s want 最新一条", first)
	}
	if ts0 := int64(num(obj(sorted[0])["timeStamp"])); ts0 != base+int64(limit+4)*1000 {
		t.Fatalf("展示首条时间戳=%d want %d", ts0, base+int64(limit+4)*1000)
	}
	if last := str(obj(sorted[len(sorted)-1])["id"]); last != "evt-5" {
		t.Fatalf("展示末条=%s want evt-5（保留下来的最旧一条）", last)
	}
}

// TestIslandEventLedgerSkipsObsolete 验证客户端会丢弃的历史类型不记账。
func TestIslandEventLedgerSkipsObsolete(t *testing.T) {
	g, _ := raidTestStore(t, nil)
	p := map[string]any{}
	for _, typ := range []int{0, 3, 4, 6, 7, 8, 11} {
		if g.appendIslandEvent(p, map[string]any{
			"id": "evt-old-" + strconv.Itoa(typ), "type": typ, "timeStamp": int64(1000),
		}) {
			t.Fatalf("废弃类型 %d 不应记账", typ)
		}
	}
	if got := islandEventLog(p); len(got) != 0 {
		t.Fatalf("账本=%v want 空", got)
	}
}

// TestIslandEventViewTypes 验证每种类型渲染出的 $type 与关键字段。
func TestIslandEventViewTypes(t *testing.T) {
	cases := []struct {
		name string
		ev   map[string]any
		want string
		key  string
	}{
		{"approach", map[string]any{"id": "e1", "type": eventZombiesApproaching, "timeStamp": int64(1000),
			"hordeId": "h1", "mutationType": 2, "locationId": "loc", "playerProfileId": localPlayerID},
			"Fishlabs.MetaGame.HordeRelatedIslandEvent, Assembly-CSharp", "hordeMutationType"},
		{"raid", map[string]any{"id": "e2", "type": eventRaid, "timeStamp": int64(1000),
			"hordeId": "h1", "mutationType": 1, "locationId": "loc",
			"raidResults": []any{map[string]any{"configId": SurvivorsGUID, "amount": 1}}},
			"Fishlabs.MetaGame.PlayerCampRaidEvent, Assembly-CSharp", "raidResults"},
		{"battle", map[string]any{"id": "e3", "type": eventBattle, "timeStamp": int64(1000),
			"hordeId": "h1", "battleResult": 1, "locationId": "loc"},
			"Fishlabs.MetaGame.IslandBattleEvent, Assembly-CSharp", "battleResult"},
		{"survivors", map[string]any{"id": "e4", "type": eventSurvivorAmountChanged, "timeStamp": int64(1000),
			"amountChange": -2},
			"Fishlabs.MetaGame.PlayerRelatedIslandEvent, Assembly-CSharp", "amountChange"},
		{"join", map[string]any{"id": "e5", "type": eventJoin, "timeStamp": int64(1000)},
			"Fishlabs.MetaGame.PlayerRelatedIslandEvent, Assembly-CSharp", "playerProfileId"},
	}
	for _, c := range cases {
		got := islandEventView(Island1, c.ev, localPlayerID)
		if got == nil {
			t.Fatalf("%s: 渲染为 nil", c.name)
		}
		if got["$type"] != c.want {
			t.Fatalf("%s: $type=%v want %s", c.name, got["$type"], c.want)
		}
		if _, ok := got[c.key]; !ok {
			t.Fatalf("%s: 缺字段 %s: %v", c.name, c.key, got)
		}
		if got["islandId"] != islandIDFor(Island1) {
			t.Fatalf("%s: islandId=%v want %s", c.name, got["islandId"], islandIDFor(Island1))
		}
		// 必须是 RFC1123 GMT：客户端 HttpDateTimeConvertor 是全局 DateTime 转换器，
		// 只认这个格式；ISO 会被解析成 DateTime.MinValue，事件被整条丢弃。
		ts, _ := got["timeStamp"].(string)
		if !strings.HasSuffix(ts, " GMT") {
			t.Fatalf("%s: timeStamp=%q 应以 GMT 结尾", c.name, ts)
		}
		if _, err := time.Parse(time.RFC1123, ts); err != nil {
			t.Fatalf("%s: timeStamp=%q 不是 RFC1123: %v", c.name, ts, err)
		}
	}

	// Raid 没有 raidResults：客户端会整条丢弃，这里也不下发。
	if got := islandEventView(Island1, map[string]any{
		"id": "e6", "type": eventRaid, "timeStamp": int64(1000), "raidResults": []any{},
	}, localPlayerID); got != nil {
		t.Fatalf("空 raidResults 应返回 nil，得到 %v", got)
	}
	// 时间戳缺失/为 0：客户端 IsValidAndRelevant 会丢，渲染阶段就拒绝。
	if got := islandEventView(Island1, map[string]any{"id": "e7", "type": eventJoin}, localPlayerID); got != nil {
		t.Fatalf("缺时间戳应返回 nil，得到 %v", got)
	}
	// 9/10 没有归属：客户端会渲染成 "{0}"，宁可不发。
	if got := islandEventView(Island1, map[string]any{
		"id": "e8", "type": eventZombiesApproaching, "timeStamp": int64(1000), "hordeId": "h1",
	}, localPlayerID); got != nil {
		t.Fatalf("无归属的 approach 应返回 nil，得到 %v", got)
	}
}

// TestIslandEventsPage 验证倒序分页、越界空页与岛隔离。
func TestIslandEventsPage(t *testing.T) {
	base := int64(1_700_000_000_000)
	log := []any{}
	for i := 0; i < 25; i++ {
		log = append(log, map[string]any{
			"id": "evt-" + strconv.Itoa(i), "type": eventSurvivorAmountChanged,
			"timeStamp": base + int64(i)*1000, "amountChange": 1,
		})
	}
	g, _ := raidTestStore(t, map[string]any{Island1: map[string]any{"eventLog": log}})

	page1 := g.IslandEventsPage(islandIDFor(Island1), 10, 1)
	if len(page1) != 10 {
		t.Fatalf("page1=%d want 10", len(page1))
	}
	if obj(page1[0])["objectId"] != "evt-24" {
		t.Fatalf("page1[0]=%v want evt-24（最新）", obj(page1[0])["objectId"])
	}
	page3 := g.IslandEventsPage(islandIDFor(Island1), 10, 3)
	if len(page3) != 5 {
		t.Fatalf("page3=%d want 5", len(page3))
	}
	if obj(page3[4])["objectId"] != "evt-0" {
		t.Fatalf("page3 末条=%v want evt-0（最旧）", obj(page3[4])["objectId"])
	}
	if got := g.IslandEventsPage(islandIDFor(Island1), 10, 4); len(got) != 0 {
		t.Fatalf("越界页=%v want []", got)
	}
	if got := g.IslandEventsPage("island-000000000000", 10, 1); len(got) != 0 {
		t.Fatalf("别岛=%v want []", got)
	}
	// 裸 configId 也认；count<=0 回落 10 条。
	if got := g.IslandEventsPage(Island1, 0, 1); len(got) != 10 {
		t.Fatalf("裸 configId/默认 count=%d want 10", len(got))
	}
}

// TestSeedEventLogMigratesV2 验证 v2 存档升级：raidEvents 迁进账本、
// 现存尸群补 9/10、旧键删除、版本号盖到当前版本。
func TestSeedEventLogMigratesV2(t *testing.T) {
	now := time.Date(2030, 1, 2, 3, 0, 0, 0, time.UTC)
	g, _ := raidTestStore(t, map[string]any{Island1: map[string]any{"schemaVersion": 2}})
	camp := str(islandDef(t, g)["campLocation"])
	progress := map[string]any{Island1: map[string]any{
		"schemaVersion": 2, "survivors": 4, "metal": 100,
		"raidHordes": []any{
			map[string]any{
				"id": "h-moving", "kind": "loot", "targetKind": "player",
				"spawn": "spawn-a", "target": camp, "missionConfigId": "",
				"hordeLevel": 1, "mutationType": 0, "hordeSeed": 1,
				"departureAt": now.Add(-2 * time.Hour).UnixMilli(),
				"arrivalAt":   now.Add(2 * time.Hour).UnixMilli(),
				"legMs":       int64(4 * 3600000), "rewards": []any{},
			},
			map[string]any{
				"id": "h-arrived", "kind": "survivor", "targetKind": "player",
				"spawn": "spawn-b", "target": camp, "missionConfigId": "",
				"hordeLevel": 2, "mutationType": 1, "hordeSeed": 2,
				"departureAt": now.Add(-8 * time.Hour).UnixMilli(),
				"arrivalAt":   now.Add(-4 * time.Hour).UnixMilli(),
				"legMs":       int64(4 * 3600000), "rewards": []any{},
			},
		},
		"raidEvents": []any{map[string]any{
			"id": "evt-h-arrived-raid-result", "timeStamp": now.Add(-3 * time.Hour).UnixMilli(),
			"locationId": camp, "hordeId": "h-arrived", "mutationType": 1, "survivors": 2,
		}},
	}}
	if err := writeMap(filepath.Join(g.SavesDir, "islands_progress.json"), progress); err != nil {
		t.Fatal(err)
	}
	g.WithClock(func() time.Time { return now })

	p := g.loadIslandProgress(Island1)
	if num(p["schemaVersion"]) != saveSchemaVersion {
		t.Fatalf("schemaVersion=%v want %d", p["schemaVersion"], saveSchemaVersion)
	}
	if _, ok := p["raidEvents"]; ok {
		t.Fatal("raidEvents 键应被迁移掉")
	}
	if n := countIslandEvents(p, eventRaid); n != 1 {
		t.Fatalf("Raid 事件=%d want 1", n)
	}
	if ev := findIslandEvent(p, "evt-h-moving-approach"); len(ev) == 0 {
		t.Fatal("在途尸群应补一条 approach")
	} else if str(ev["playerProfileId"]) != localPlayerID {
		t.Fatalf("approach 归属=%v want %s", ev["playerProfileId"], localPlayerID)
	}
	if ev := findIslandEvent(p, "evt-h-arrived-raid"); len(ev) == 0 {
		t.Fatal("已抵达尸群应补一条 StartRaiding")
	}
	results := arr(findIslandEvent(p, "evt-h-arrived-raid-result")["raidResults"])
	if len(results) != 1 || num(obj(results[0])["amount"]) != 2 {
		t.Fatalf("迁移后的 raidResults=%v want 1 条 amount=2", results)
	}
	// 迁移结果要落盘，而不是只存在内存里。
	saved := obj(g.save("islands_progress.json")[Island1])
	if n := countIslandEvents(saved, eventStartRaiding); n != 1 {
		t.Fatalf("落盘后 StartRaiding=%d want 1", n)
	}
}

// TestCampOwner 验证营地归属：玩家营地=本机、好友营地=好友 id、AI 营地=空。
func TestCampOwner(t *testing.T) {
	g, _ := raidTestStore(t, nil)
	def := islandDef(t, g)
	camp := str(def["campLocation"])
	p := map[string]any{"friendCamps": []any{
		map[string]any{"locationId": "friend-loc", "playerProfileId": "2002"},
	}}
	if got := campOwner(p, def, camp, localPlayerID); got != localPlayerID {
		t.Fatalf("玩家营地归属=%q want %s", got, localPlayerID)
	}
	if got := campOwner(p, def, "friend-loc", localPlayerID); got != "2002" {
		t.Fatalf("好友营地归属=%q want 2002", got)
	}
	if got := campOwner(p, def, "ai-camp", localPlayerID); got != "" {
		t.Fatalf("AI 营地归属=%q want 空", got)
	}
}

// TestMigrateEventOwnersDropsOwnerless 验证 v4 迁移：无主营地的 9/10 事件被删，
// 有主的按尸群当前目标改写归属。
func TestMigrateEventOwnersDropsOwnerless(t *testing.T) {
	g, _ := raidTestStore(t, nil)
	def := islandDef(t, g)
	camp := str(def["campLocation"])
	p := map[string]any{
		"raidHordes": []any{
			map[string]any{"id": "h-mine", "kind": "loot", "targetKind": "player", "spawn": "s1", "target": camp,
				"departureAt": 1, "arrivalAt": 2, "legMs": 1, "rewards": []any{}},
			map[string]any{"id": "h-ai", "kind": "loot", "targetKind": "other", "spawn": "s2", "target": "ai-camp",
				"departureAt": 1, "arrivalAt": 2, "legMs": 1, "rewards": []any{}},
		},
		"eventLog": []any{
			map[string]any{"id": "evt-h-mine-approach", "type": eventZombiesApproaching,
				"timeStamp": int64(1000), "hordeId": "h-mine", "playerProfileId": "9999"},
			map[string]any{"id": "evt-h-ai-approach", "type": eventZombiesApproaching,
				"timeStamp": int64(1000), "hordeId": "h-ai", "playerProfileId": localPlayerID},
			map[string]any{"id": "evt-gone-approach", "type": eventZombiesApproaching,
				"timeStamp": int64(900), "hordeId": "h-gone", "playerProfileId": localPlayerID},
			map[string]any{"id": "evt-gone-orphan", "type": eventZombiesApproaching,
				"timeStamp": int64(800), "hordeId": "h-gone2"},
		},
	}
	if !g.migrateEventOwners(Island1, p) {
		t.Fatal("有改动时应返回 true")
	}
	if ev := findIslandEvent(p, "evt-h-ai-approach"); len(ev) != 0 {
		t.Fatalf("无主营地的事件应删除: %v", ev)
	}
	if ev := findIslandEvent(p, "evt-h-mine-approach"); str(ev["playerProfileId"]) != localPlayerID {
		t.Fatalf("归属应改成 %s，得到 %v", localPlayerID, ev["playerProfileId"])
	}
	if ev := findIslandEvent(p, "evt-gone-approach"); len(ev) == 0 {
		t.Fatal("尸群已消失的历史事件应保留")
	}
	if ev := findIslandEvent(p, "evt-gone-orphan"); len(ev) != 0 {
		t.Fatalf("无归属的历史事件应删除（客户端显示 \"{0}\"）: %v", ev)
	}
}

// TestWinHordeRecordsBattleAndSurvivorEvents 验证胜利写 type 1（胜）与 type 17（+N）。
func TestWinHordeRecordsBattleAndSurvivorEvents(t *testing.T) {
	now := time.Date(2030, 1, 2, 3, 0, 0, 0, time.UTC)
	g, _ := raidTestStore(t, map[string]any{Island1: map[string]any{
		"metal": 100, "survivors": 2, "survivorsPeak": 2,
		"raidHordes": []any{map[string]any{
			"id": "horde-win", "kind": "survivor", "targetKind": "player",
			"spawn": "spawn-a", "target": "camp-a", "missionConfigId": "",
			"hordeLevel": 2, "mutationType": 1, "hordeSeed": 3,
			"departureAt": now.Add(-2 * time.Hour).UnixMilli(),
			"arrivalAt":   now.Add(1 * time.Hour).UnixMilli(),
			"legMs":       int64(4 * 3600000),
			"rewards":     []any{map[string]any{"guid": SurvivorsGUID, "amount": 1, "cards": 0}},
		}},
	}})
	g.WithClock(func() time.Time { return now })

	g.WinHorde("horde-win", 12)

	p := obj(g.save("islands_progress.json")[Island1])
	battle := findIslandEvent(p, "evt-horde-win-battle-win")
	if len(battle) == 0 {
		t.Fatalf("胜利未记 Battle 事件: %v", islandEventIDs(p))
	}
	if num(battle["battleResult"]) != 0 {
		t.Fatalf("battleResult=%v want 0（Player_Won）", battle["battleResult"])
	}
	chg := findIslandEvent(p, "evt-horde-win-survivors")
	if len(chg) == 0 || num(chg["amountChange"]) != 1 {
		t.Fatalf("救人未记 SurvivorAmountChanged(+1): %v", chg)
	}
}

// TestLoseHordeRecordsBattleEvent 验证失败写 type 1（battleResult=1）。
func TestLoseHordeRecordsBattleEvent(t *testing.T) {
	now := time.Date(2030, 1, 2, 3, 0, 0, 0, time.UTC)
	g, _ := raidTestStore(t, map[string]any{Island1: map[string]any{
		"metal": 100, "survivors": 3,
		"raidHordes": []any{map[string]any{
			"id": "horde-lose", "kind": "survivor", "targetKind": "player",
			"spawn": "spawn-a", "target": "camp-a", "missionConfigId": "",
			"hordeLevel": 2, "mutationType": 1, "hordeSeed": 3,
			"departureAt": now.Add(-2 * time.Hour).UnixMilli(),
			"arrivalAt":   now.Add(1 * time.Hour).UnixMilli(),
			"legMs":       int64(4 * 3600000),
			"rewards":     []any{map[string]any{"guid": MetalGUID, "amount": 50, "cards": 0}},
		}},
	}})
	g.WithClock(func() time.Time { return now })

	g.LoseHorde("horde-lose", 0)

	p := obj(g.save("islands_progress.json")[Island1])
	battle := findIslandEvent(p, "evt-horde-lose-battle-lose")
	if len(battle) == 0 {
		t.Fatalf("败北未记 Battle 事件: %v", islandEventIDs(p))
	}
	if num(battle["battleResult"]) != 1 {
		t.Fatalf("battleResult=%v want 1（Player_Lost）", battle["battleResult"])
	}
}

// TestJoinIslandRecordsEvent 验证只有真正换岛才记 Join，重复进入同一座岛不刷屏。
func TestJoinIslandRecordsEvent(t *testing.T) {
	g, _ := raidTestStore(t, nil)
	target := "88c1a83888ff9044cb35e481ae014b37" // 教程岛之后的第一座岛
	if !g.HasIsland(target) {
		t.Skip("目标岛不在当前数据里")
	}
	if err := g.JoinIsland(target); err != nil {
		t.Fatal(err)
	}
	p := obj(g.save("islands_progress.json")[target])
	if n := countIslandEvents(p, eventJoin); n != 1 {
		t.Fatalf("换岛 Join 事件=%d want 1", n)
	}
	// 客户端每次启动都会 createJoin 当前岛：不应再记一条。
	if err := g.JoinIsland(target); err != nil {
		t.Fatal(err)
	}
	p = obj(g.save("islands_progress.json")[target])
	if n := countIslandEvents(p, eventJoin); n != 1 {
		t.Fatalf("重复进入同一座岛后 Join 事件=%d want 1", n)
	}
}
