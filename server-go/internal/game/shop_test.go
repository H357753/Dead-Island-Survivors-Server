package game

import (
	"os"
	"path/filepath"
	"testing"

	"di7d/server/internal/gamedata"
)

// 本文件覆盖商店的商品查找、礼包扣费/发放与失败回滚。
// 数据取自真实 server/ 目录，断言尽量从数据推导，避免把价格写死在测试里。

func shopTestStore(t *testing.T) *Store {
	t.Helper()
	root := "../../../server"
	if _, err := os.Stat(root); err != nil {
		t.Skip("workspace server data not available")
	}
	return MustNew(root, goldenSaves(t))
}

func TestShopFindByProduct(t *testing.T) {
	shop := &gamedata.Shop{
		Offers:   []gamedata.ShopItem{{GUID: "offer-guid", ProductID: "offer-product"}},
		Products: []gamedata.ShopItem{{GUID: "product-guid", ProductID: "product-product"}},
	}
	cases := []struct{ key, want string }{
		{"product-product", "product-guid"},
		{"offer-product", "offer-guid"},
		{"product-guid", "product-guid"}, // 也允许直接按 guid 查
		{"offer-guid", "offer-guid"},
	}
	for _, c := range cases {
		it, ok := shop.FindByProduct(c.key)
		if !ok || it.GUID != c.want {
			t.Fatalf("按 %q 查找得到 %v，期望 guid=%s", c.key, it, c.want)
		}
	}
	if it, ok := shop.FindByProduct("not-exist"); ok {
		t.Fatalf("不存在的商品应查不到，得到 %v", it)
	}
	if _, ok := shop.FindByProduct(""); ok {
		t.Fatal("空 productId 不应命中任何商品")
	}
}

// TestPurchaseBundleGrantsCoins 用一个“宝石换金币”的真实礼包走完整流程：
// 扣宝石 → 发金币 → 返回刷新后的档案。
func TestPurchaseBundleGrantsCoins(t *testing.T) {
	g := shopTestStore(t)
	const product = "com.dsfishlabs.di7d.offers.cash.xs"

	it, ok := g.Data.Shop.FindByProduct(product)
	if !ok {
		t.Skipf("商品 %s 不在当前数据里", product)
	}
	price := it.PriceGems
	wantCoins := 0
	for _, grant := range it.Grants {
		wantCoins += grant.Coins
	}
	if price <= 0 || wantCoins <= 0 {
		t.Skipf("商品 %s 不再是纯金币礼包（price=%d coins=%d）", product, price, wantCoins)
	}

	before := g.profileInventory()
	startGems := num(before.itemMap(GemsGUID)["amount"])
	startCoins := num(before.itemMap(CoinGUID)["amount"])
	if startGems < price {
		t.Fatalf("夹具宝石不足：%d < %d", startGems, price)
	}

	resp := g.PurchaseBundle(product)
	if errCode := str(resp["error"]); errCode != "" {
		t.Fatalf("购买失败: %s", errCode)
	}

	// 银行余额：宝石扣掉售价，金币加上礼包数量。
	after := g.profileInventory()
	if got, want := num(after.itemMap(GemsGUID)["amount"]), startGems-price; got != want {
		t.Fatalf("宝石 %d want %d", got, want)
	}
	if got, want := num(after.itemMap(CoinGUID)["amount"]), startCoins+wantCoins; got != want {
		t.Fatalf("金币 %d want %d", got, want)
	}

	// rewardItems 要能让客户端直接刷新货币。
	rewards := arr(obj(resp["itemRewardResponse"])["rewardItems"])
	found := false
	for _, rv := range rewards {
		e := obj(rv)
		if str(e["itemConfigId"]) == CoinGUID && num(e["amount"]) == wantCoins {
			found = true
		}
	}
	if !found {
		t.Fatalf("rewardItems 缺少 %d 金币: %v", wantCoins, rewards)
	}

	// 响应里的档案应与交易后的状态一致。
	prof := obj(resp["playerProfileResponse"])
	if len(prof) == 0 {
		t.Fatal("缺少 playerProfileResponse")
	}
	if got, want := num(invItemFromProfile(prof, CoinGUID)["amount"]), startCoins+wantCoins; got != want {
		t.Fatalf("响应档案金币 %d want %d", got, want)
	}
}

// TestPurchaseBundleRejectsInsufficientGems 确认余额不足时直接返回错误且不写存档。
func TestPurchaseBundleRejectsInsufficientGems(t *testing.T) {
	g := shopTestStore(t)
	const product = "com.dsfishlabs.di7d.offers.cash.xs"
	it, ok := g.Data.Shop.FindByProduct(product)
	if !ok || it.PriceGems <= 1 {
		t.Skip("商品不存在或价格过低")
	}
	// 把宝石压到 1，低于售价。
	if err := writeMap(filepath.Join(g.SavesDir, "shop_bank.json"), map[string]any{"gems": 1, "coins": 0}); err != nil {
		t.Fatal(err)
	}

	resp := g.PurchaseBundle(product)
	if got := str(resp["error"]); got != "affordable" {
		t.Fatalf("error=%q want affordable", got)
	}
	bank := g.save("shop_bank.json")
	if got := num(bank["gems"]); got != 1 {
		t.Fatalf("失败后宝石被改动: %d", got)
	}
	if got := num(bank["coins"]); got != 0 {
		t.Fatalf("失败后金币被改动: %d", got)
	}
}

// invItemFromProfile 在档案响应的 inventoryItems 里找条目（仅测试断言用）。
func invItemFromProfile(prof map[string]any, guid string) map[string]any {
	for _, v := range arr(prof["inventoryItems"]) {
		if e := obj(v); str(e["configId"]) == guid {
			return e
		}
	}
	return map[string]any{}
}
