package game

import (
	"path/filepath"
	"testing"
)

// 本文件覆盖营地陷阱的放置价：必须按资产逐件定价，不能落到硬编码兜底。
//
// 事故：摆放“抓住并粉碎”(Trap_Pendulum，西语 Péndulo mortífero)只扣了 500 钢材，
// 因为它不在 PlaceTrap 的硬编码表里，走了默认 500；资产真值是 1400。

// pendulumGUID 是 Trap_Pendulum（中文名“抓住并粉碎”）的 configId。
const pendulumGUID = "dda1b3d9109741b4cbc76bbb6c7cf0f6"

// TestTrapBuildCostsMatchData 逐座陷阱核对：服务端取价 == trap_build_costs.json。
func TestTrapBuildCostsMatchData(t *testing.T) {
	g := shopTestStore(t)
	traps := obj(g.data("trap_build_costs.json")["traps"])
	if len(traps) == 0 {
		t.Skip("server/trap_build_costs.json 不存在")
	}
	for guid, v := range traps {
		want := num(obj(v)["metal"])
		if want <= 0 {
			t.Fatalf("%s 的价格缺失: %v", guid, v)
		}
		if got := g.trapBuildCost(guid); got != want {
			t.Errorf("%s(%s): got %d want %d", str(obj(v)["name"]), guid, got, want)
		}
	}
	if got := g.trapBuildCost(pendulumGUID); got != 1400 {
		t.Fatalf("摆锤放置价 %d want 1400", got)
	}
}

// placeTestStore 把当前岛钢材设成指定值，返回可直接放置的 Store。
func placeTestStore(t *testing.T, metal int) *Store {
	t.Helper()
	g := shopTestStore(t)
	if err := writeMap(filepath.Join(g.SavesDir, "islands_progress.json"), map[string]any{
		Island1: map[string]any{"metal": metal, "survivors": 3, "coins": 0},
	}); err != nil {
		t.Fatal(err)
	}
	return g
}

// TestPlaceTrapChargesDataCost 摆锤按 1400 扣钢材，并把 1400 记进 metalPaid（卖回按它退款）。
func TestPlaceTrapChargesDataCost(t *testing.T) {
	g := placeTestStore(t, 5000)
	const layout = "layout-test"

	resp := g.PlaceTrap(layout, pendulumGUID, map[string]any{"positionX": 1, "positionY": 2, "itemDirection": 0}, 0)
	if e := str(resp["error"]); e != "" {
		t.Fatalf("放置失败: %s", e)
	}
	if got := num(obj(g.save("islands_progress.json")[Island1])["metal"]); got != 3600 {
		t.Fatalf("钢材 %d want 3600（5000-1400）", got)
	}
	placed := arr(g.save("camp_items.json")[layout])
	if len(placed) != 1 {
		t.Fatalf("未写入布局: %v", placed)
	}
	if got := num(obj(placed[0])["metalPaid"]); got != 1400 {
		t.Fatalf("metalPaid %d want 1400", got)
	}
}

// TestPlaceTrapRejectsWhenMetalShort 钢材不足且没给宝石上限时直接报错，不落盘。
func TestPlaceTrapRejectsWhenMetalShort(t *testing.T) {
	g := placeTestStore(t, 100)
	const layout = "layout-short"

	resp := g.PlaceTrap(layout, pendulumGUID, map[string]any{"positionX": 0, "positionY": 0, "itemDirection": 0}, 0)
	if got := str(resp["error"]); got != "affordable" {
		t.Fatalf("error=%q want affordable", got)
	}
	if got := num(obj(g.save("islands_progress.json")[Island1])["metal"]); got != 100 {
		t.Fatalf("失败后钢材被改动: %d", got)
	}
	if len(arr(g.save("camp_items.json")[layout])) != 0 {
		t.Fatal("失败后仍写入了布局")
	}
}
