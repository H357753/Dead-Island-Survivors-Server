// 本文件覆盖教程岛的预置摆件（IslandConfig.StarterTraps → camp_items.json）。
//
// 事故：H02「建造自动炮塔」关开局本该有两台自动炮塔，实际营地是空的。
// 根因是预置摆件被当成了客户端职责——客户端反编译源码里
// IslandConfig.StarterTraps 只有字段声明，**没有任何消费点**；
// 场景炮塔只来自 GS_TrapPlacing.PlacePlayerSavedBuildable 读
// PlayerProfile.Camp 的 campItems，也就是服务端下发什么，玩家就看到什么。
package game

import (
	"os"
	"path/filepath"
	"strconv"
	"testing"
)

// tutorialCampLayout 是教程岛摆件在存档里的键：**战斗场景 GUID**，
// 不是 campLocation。客户端按 LevelInstance.GetCurrentLevelGUID() 查摆件，
// 教程 7 场战斗共用场景 c95d38a3…
const tutorialCampLayout = "c95d38a3584b7da428ed7d3d7d439b98"

// posKey 把 placement 的坐标压成 "XxY" 字符串，便于做集合判定。
func posKey(placement map[string]any) string {
	return strconv.Itoa(num(placement["positionX"])) + "x" + strconv.Itoa(num(placement["positionY"]))
}

// TestTutorialStarterTrapsPrefilled 锁定预置件：进教程岛后营地必须有
// 两台自动炮塔，坐标与资产 StarterTraps 一致（25/46、22/40）。
func TestTutorialStarterTrapsPrefilled(t *testing.T) {
	g := tutorialStore(t, 0)
	// JoinIsland 需要 previous != configID 才会走预置分支；
	// tutorialStore 已经把当前岛写成教程岛，这里先切走再切回来。
	if err := g.SetCurrentIsland("88c1a83888ff9044cb35e481ae014b37"); err != nil {
		t.Fatal(err)
	}
	if err := g.JoinIsland(TutorialIsland); err != nil {
		t.Fatal(err)
	}

	list := arr(g.save("camp_items.json")[tutorialCampLayout])
	turrets := 0
	positions := map[string]bool{}
	for _, v := range list {
		e := obj(v)
		if str(e["configId"]) != TurretGUID || str(e["island"]) != TutorialIsland {
			continue
		}
		turrets++
		p := obj(e["placement"])
		positions[posKey(p)] = true
		// 预置件不能占玩家的金属账：教程岛 metalAmount 会减掉 metalPaid 合计。
		if got := num(e["metalPaid"]); got != 0 {
			t.Fatalf("预置炮塔 metalPaid=%d，应记 0（不能扣玩家金属）", got)
		}
	}
	if turrets != 2 {
		t.Fatalf("教程岛预置自动炮塔=%d 台，want 2", turrets)
	}
	for _, want := range []string{"25x46", "22x40"} {
		if !positions[want] {
			t.Fatalf("缺少资产里的预置位 %s，实际位置=%v", want, positions)
		}
	}
}

// TestTutorialStarterTrapsIdempotent 锁定幂等：重复进入教程岛不能重复追加。
//
// 客户端每次启动都会 createJoin 同一座岛，若这里不幂等，营地会被塞满炮塔，
// 而且每一台都会在 UI 上占一个槽位。
func TestTutorialStarterTrapsIdempotent(t *testing.T) {
	g := tutorialStore(t, 0)
	if err := g.SetCurrentIsland("88c1a83888ff9044cb35e481ae014b37"); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 3; i++ {
		if err := g.JoinIsland(TutorialIsland); err != nil {
			t.Fatal(err)
		}
	}
	// 直接调幂等入口也要稳定（面板/测试可能绕过 JoinIsland）。
	g.ensureTutorialStarterTraps()

	list := arr(g.save("camp_items.json")[tutorialCampLayout])
	positions := map[string]int{}
	for _, v := range list {
		e := obj(v)
		if str(e["configId"]) != TurretGUID || str(e["island"]) != TutorialIsland {
			continue
		}
		p := obj(e["placement"])
		positions[posKey(p)]++
	}
	if len(positions) != 2 {
		t.Fatalf("预置位数量=%d，want 2（重复进入不能追加）", len(positions))
	}
	for k, n := range positions {
		if n != 1 {
			t.Fatalf("预置位 %s 出现 %d 次，want 1", k, n)
		}
	}
}

// TestTutorialStarterTrapsOnFreshAccount 锁定全新账号路径。
//
// 这是最容易被漏掉的一条：全新账号的 current_island 本来就读成教程岛
// （CurrentIsland 空值回落），所以客户端 createJoin 时 previous == configID，
// 走不进"真正换岛"分支。预置逻辑必须挂在分支外，否则新玩家永远看不到炮塔。
func TestTutorialStarterTrapsOnFreshAccount(t *testing.T) {
	g, dir := tutorialStoreAt(t, 0)
	// 删掉 current_island.json，模拟从未进过岛的账号。
	if err := os.Remove(filepath.Join(dir, "current_island.json")); err != nil {
		t.Fatal(err)
	}
	// 第一次 createJoin 就是教程岛（与客户端 IslandTutorialManager.Initialize 一致）。
	if err := g.JoinIsland(TutorialIsland); err != nil {
		t.Fatal(err)
	}
	turrets := 0
	for _, v := range arr(g.save("camp_items.json")[tutorialCampLayout]) {
		e := obj(v)
		if str(e["configId"]) == TurretGUID && str(e["island"]) == TutorialIsland {
			turrets++
		}
	}
	if turrets != 2 {
		t.Fatalf("全新账号进教程岛后预置炮塔=%d 台，want 2（H02 开局缺件就是这个 bug）", turrets)
	}
}

// TestTutorialStarterTrapsKeepsPlayerBuilds 锁定"不覆盖玩家自建摆件"：
// 玩家在预置位手动放过东西时，服务端不能往上叠。
func TestTutorialStarterTrapsKeepsPlayerBuilds(t *testing.T) {
	g, dir := tutorialStoreAt(t, 0)
	// 玩家已经在 25x46 放了一台路障，占住了其中一个预置位。
	if err := writeMap(filepath.Join(dir, "camp_items.json"), map[string]any{
		tutorialCampLayout: []any{
			map[string]any{
				"itemId": "player-barricade", "configId": BarricadeGUID, "level": 1,
				"boostLevel": 0, "metalPaid": 200, "campLayoutId": tutorialCampLayout,
				"island":    TutorialIsland,
				"placement": map[string]any{"positionX": 25, "positionY": 46, "itemDirection": 0},
			},
		},
	}); err != nil {
		t.Fatal(err)
	}

	g.ensureTutorialStarterTraps()

	list := arr(g.save("camp_items.json")[tutorialCampLayout])
	if len(list) != 2 {
		t.Fatalf("摆件数=%d，want 2（玩家占住 25x46，只该补 22x40）", len(list))
	}
	// 玩家那台路障必须原样保留（含 metalPaid）。
	found := false
	for _, v := range list {
		e := obj(v)
		if str(e["itemId"]) != "player-barricade" {
			continue
		}
		found = true
		if got := num(e["metalPaid"]); got != 200 {
			t.Fatalf("玩家路障 metalPaid=%d，want 200（不能被预置逻辑改写）", got)
		}
	}
	if !found {
		t.Fatal("玩家自建的摆件被预置逻辑删掉了")
	}
}

// TestTutorialStarterTrapsNotOnOtherIslands 锁定作用域：预置只属于教程岛。
func TestTutorialStarterTrapsNotOnOtherIslands(t *testing.T) {
	g, dir := tutorialStoreAt(t, 0)
	const island2 = "88c1a83888ff9044cb35e481ae014b37"
	if err := g.JoinIsland(island2); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dir, "camp_items.json")); err != nil {
		return // 没写过文件就等于没预置，符合预期
	}
	for layout, list := range g.save("camp_items.json") {
		for _, v := range arr(list) {
			if str(obj(v)["island"]) == island2 {
				t.Fatalf("Island_2 收到了预置摆件（layout=%s）", layout)
			}
		}
	}
}
