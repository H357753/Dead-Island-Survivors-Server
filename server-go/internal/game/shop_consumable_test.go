package game

import (
	"os"
	"path/filepath"
	"testing"
)

// 消耗品购买是唯一一条"扣货币 + 加数量"的路径，golden 覆盖不到，单独锁住。
func TestPurchaseConsumable(t *testing.T) {
	root := "../../../server"
	if _, err := os.Stat(filepath.Join(root, "consumables_data.json")); err != nil {
		t.Skip("workspace server data not available")
	}
	saves := t.TempDir()
	if err := writeMap(filepath.Join(saves, "shop_bank.json"), map[string]any{
		"coins": 1000.0, "gems": 50.0,
		"items": map[string]any{
			GrenadeGUID: map[string]any{"amount": 3.0, "cards": 0.0, "level": 1.0},
			CoinGUID:    map[string]any{"amount": 1000.0},
			GemsGUID:    map[string]any{"amount": 50.0},
		},
	}); err != nil {
		t.Fatal(err)
	}
	g := MustNew(root, saves)

	// 金币购买：金币减少、数量 +1
	if resp := g.PurchaseConsumable(GrenadeGUID, 1, false); resp["error"] != nil {
		t.Fatalf("金币购买失败：%v", resp["error"])
	}
	bank := g.save("shop_bank.json")
	if coins := num(bank["coins"]); coins >= 1000 {
		t.Fatalf("金币没有扣除，仍为 %d", coins)
	}
	if amount := num(obj(obj(bank["items"])[GrenadeGUID])["amount"]); amount != 4 {
		t.Fatalf("手雷数量 %d，期望 4", amount)
	}

	// 宝石立即完成：宝石减少
	gemsBefore := num(bank["gems"])
	if resp := g.PurchaseConsumable(GrenadeGUID, 1, true); resp["error"] != nil {
		t.Fatalf("宝石购买失败：%v", resp["error"])
	}
	bank = g.save("shop_bank.json")
	if gems := num(bank["gems"]); gems >= gemsBefore {
		t.Fatalf("宝石没有扣除：%d -> %d", gemsBefore, gems)
	}

	// 余额不足：拒绝且不写档
	if err := writeMap(filepath.Join(saves, "shop_bank.json"), map[string]any{
		"coins": 0.0, "gems": 0.0,
		"items": map[string]any{
			GrenadeGUID: map[string]any{"amount": 1.0, "cards": 0.0, "level": 1.0},
			CoinGUID:    map[string]any{"amount": 0.0},
			GemsGUID:    map[string]any{"amount": 0.0},
		},
	}); err != nil {
		t.Fatal(err)
	}
	if resp := g.PurchaseConsumable(GrenadeGUID, 5, false); resp["error"] != "affordable" {
		t.Fatalf("余额不足应返回 affordable，实际 %v", resp["error"])
	}
	if amount := num(obj(obj(g.save("shop_bank.json")["items"])[GrenadeGUID])["amount"]); amount != 1 {
		t.Fatalf("余额不足时数量被改动：%d", amount)
	}

	// 未知物品
	if resp := g.PurchaseConsumable("no-such-guid", 1, false); resp["error"] != "unknown" {
		t.Fatalf("未知物品应返回 unknown，实际 %v", resp["error"])
	}
}
