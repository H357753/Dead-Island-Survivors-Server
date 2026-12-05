package game

import (
	"path/filepath"
	"sort"
	"testing"
)

// 本文件覆盖卡牌升级（inventory/upgrade/v3 与 upgradeWithGachaCard 共用的 UpgradeItem）。
//
// 两条回归点，都是设备上踩出来的：
//  1. 响应必须带整份 playerProfileResponse；回 `{}` 会让客户端
//     PlayerState.UpdateFrom 的 MergeItemLists(fullSync=true) 把背包/营地/货币清空
//     —— 现象是“升级卡牌后 UI 全部清空、物品收集 0/63”。
//  2. 卡牌与金币只能扣一次：消耗记在 upgrades.json 的 spentCards/spentCoins，
//     buildInventory 已经会减掉，不能再改 shop_bank。

// upgradeFixture 在真实数据里挑一件可升级的卡牌，写入足够材料，
// 返回本次费用与升级前的余额（都从数据/档案推导，不写死数值）。
func upgradeFixture(t *testing.T) (g *Store, configID string, costCards, costCoins, startCards, startCoins int) {
	t.Helper()
	g = shopTestStore(t)

	items := obj(g.data("upgrade_costs.json")["items"])
	keys := make([]string, 0, len(items))
	for guid := range items {
		keys = append(keys, guid)
	}
	sort.Strings(keys)

	for _, guid := range keys {
		levels := arr(obj(items[guid])["levels"])
		// 物品从 1 级开始，客户端 GetUpgradeCost(level) 取 UpgradeCostsPerLevel[level]。
		if len(levels) < 2 {
			continue
		}
		c := obj(levels[1])
		if num(c["cards"]) <= 0 || num(c["coins"]) <= 0 {
			continue
		}
		configID = guid
		costCards, costCoins = num(c["cards"]), num(c["coins"])
		break
	}
	if configID == "" {
		t.Skip("upgrade_costs.json 里没有可直接升级的卡牌")
	}

	startCards = costCards + 3
	if err := writeMap(filepath.Join(g.SavesDir, "shop_bank.json"), map[string]any{
		"gems":  0,
		"coins": 1000,
		"items": map[string]any{
			configID: map[string]any{"amount": 0, "cards": startCards, "level": 1},
		},
	}); err != nil {
		t.Fatal(err)
	}
	// 清掉夹具里既有的升级记录，让起始等级确定为 1、费用索引确定为 levels[1]。
	if err := writeMap(filepath.Join(g.SavesDir, "upgrades.json"), map[string]any{}); err != nil {
		t.Fatal(err)
	}
	// 以档案口径为准（金币含基础值/岛屿/既有升级花费），而不是 bank 原值。
	startCoins = num(g.profileInventory().itemMap(CoinGUID)["amount"])
	return g, configID, costCards, costCoins, startCards, startCoins
}

// TestUpgradeItemReturnsFullProfile 兼顾两条回归：整份档案 + 只扣一次材料。
func TestUpgradeItemReturnsFullProfile(t *testing.T) {
	g, configID, costCards, costCoins, startCards, startCoins := upgradeFixture(t)

	resp := g.UpgradeItem(configID)
	if e := str(resp["error"]); e != "" {
		t.Fatalf("升级失败: %s", e)
	}

	prof := obj(resp["playerProfileResponse"])
	if len(prof) == 0 {
		t.Fatal("playerProfileResponse 是空对象：客户端会把背包/营地/货币全量清空")
	}
	if len(arr(prof["inventoryItems"])) == 0 || prof["worker"] == nil {
		t.Fatalf("playerProfileResponse 不是整份档案（缺 inventoryItems/worker）: %v", prof)
	}

	item := invItemFromProfile(prof, configID)
	if got := num(item["level"]); got != 2 {
		t.Fatalf("等级 %d want 2", got)
	}
	if got, want := num(item["cardsAmount"]), startCards-costCards; got != want {
		t.Fatalf("卡牌 %d want %d（一次升级只能扣一次）", got, want)
	}
	if got, want := num(invItemFromProfile(prof, CoinGUID)["amount"]), startCoins-costCoins; got != want {
		t.Fatalf("金币 %d want %d（一次升级只能扣一次）", got, want)
	}

	// shop_bank 不该再被升级改写（消耗只记 upgrades.json）。
	bank := g.save("shop_bank.json")
	if got, want := num(bank["coins"]), 1000; got != want {
		t.Fatalf("shop_bank.coins=%d want %d：升级写了两本账", got, want)
	}
	if got := num(obj(obj(bank["items"])[configID])["cards"]); got != startCards {
		t.Fatalf("shop_bank 卡牌=%d want %d：升级写了两本账", got, startCards)
	}

	// changedItems 必须能直接刷新客户端里的这一件物品与金币。
	changed := arr(obj(resp["itemTransactionResponse"])["changedItems"])
	var gotItem, gotCoin bool
	for _, cv := range changed {
		e := obj(cv)
		switch str(e["configId"]) {
		case configID:
			gotItem = num(e["level"]) == 2 && num(e["cardsAmount"]) == startCards-costCards
		case CoinGUID:
			gotCoin = num(e["amount"]) == startCoins-costCoins
		}
	}
	if !gotItem || !gotCoin {
		t.Fatalf("changedItems 不完整: %v", changed)
	}
}

// TestUpgradeItemRejectsWithoutCards 确认材料不足时既不升级也不写账。
func TestUpgradeItemRejectsWithoutCards(t *testing.T) {
	g, configID, _, _, _, _ := upgradeFixture(t)
	bank := g.save("shop_bank.json")
	items := obj(bank["items"])
	obj(items[configID])["cards"] = 0
	bank["items"] = items
	if err := writeMap(filepath.Join(g.SavesDir, "shop_bank.json"), bank); err != nil {
		t.Fatal(err)
	}
	before := g.save("upgrades.json")

	resp := g.UpgradeItem(configID)
	if got := str(resp["error"]); got != "affordable" {
		t.Fatalf("error=%q want affordable", got)
	}
	if after := g.save("upgrades.json"); len(after) != len(before) {
		t.Fatalf("失败后仍写了 upgrades.json: %v -> %v", before, after)
	}
}
