package game

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
)

// 本文件锁住商店的写盘行为，分三层：
//
//	TestShopLedgerSnapshot   —— 每种商品形态各取一条代表，逐字节对比落盘结果
//	TestShopPurchaseGuards   —— 代表商品的成功/重复/余额不足分支与记账键
//	TestShopPurchaseFailureWritesNothing —— 失败时银行、限购、箱子、工人一个都不能动
//
// 样本只含 error / rewardItems / 落盘文件，不含档案与时间，因此可以在改实现
// 前后原样对比：扣费算错、计数记错、发放顺序变了都会红。
//
// 改实现不允许重录样本。只有 shop_data.json 或协议本身变了，才用
// UPDATE_GOLDEN=1 go test ./internal/game/ -run ShopLedger 重录，并在提交说明里写清原因。
//
// 场景：
//
//	rich   —— 宝石与金币充足，买一次（成功路径 + 实发奖励）
//	repeat —— 同余额连买两次（重复购买/限购分支）
//	broke  —— 双零余额（两种货币的余额不足分支）
const (
	shopLedgerRichGems  = 100000
	shopLedgerRichCoins = 100000
)

type shopLedgerCase struct {
	Product  string         `json:"product"`
	Shape    string         `json:"shape"`
	Scenario string         `json:"scenario"`
	Calls    int            `json:"calls"`
	Errors   []string       `json:"errors"`
	Rewards  [][]any        `json:"rewards"`
	Files    map[string]any `json:"files"`
}

type shopLedgerProduct struct {
	ID    string
	Shape string
	Entry map[string]any
}

// shopLedgerCatalog 按 offers → products 的固定顺序列出商品及其形态。
//
// 用原始表枚举而不是强类型表：这份样本要在模型迁移前后都能跑，
// 商品顺序与 productId/guid 兜底规则本身也是被锁定的行为。
func shopLedgerCatalog(g *Store) []shopLedgerProduct {
	shop := g.data("shop_data.json")
	seen := map[string]bool{}
	out := []shopLedgerProduct{}
	for _, pack := range []string{"offers", "products"} {
		for _, v := range arr(shop[pack]) {
			e := obj(v)
			id := str(e["productId"])
			if id == "" {
				id = str(e["guid"])
			}
			if id == "" || seen[id] {
				continue
			}
			seen[id] = true
			out = append(out, shopLedgerProduct{ID: id, Shape: shopEntryShape(e), Entry: e})
		}
	}
	return out
}

// shopEntryShape 把商品归成"行为等价"的形态：同形态的商品差别只在数字，
// 价格与发放走同一段代码，所以每种形态留一条代表即可覆盖分支。
//
// 卡牌必须按稀有度分开：稀有度决定单价与发放张数。
func shopEntryShape(e map[string]any) string {
	kinds := []string{}
	rarity := 0
	for _, gv := range arr(e["grants"]) {
		g := obj(gv)
		switch {
		case str(g["shopCard"]) != "":
			kinds = append(kinds, "card")
			rarity = num(g["rarity"])
		case str(g["box"]) != "":
			kinds = append(kinds, "box")
		case num(g["worker"]) > 0:
			kinds = append(kinds, "worker")
		case num(g["metal"]) != 0:
			kinds = append(kinds, "metal")
		case num(g["gems"]) != 0:
			kinds = append(kinds, "gems")
		case num(g["coins"]) != 0:
			kinds = append(kinds, "coins")
		case str(g["item"]) != "":
			kinds = append(kinds, "item")
		}
	}
	sort.Strings(kinds)
	return fmt.Sprintf("cat%d|r%d|n%d|gems%d|lim%d|daily%d|%s",
		num(e["category"]), rarity, len(arr(e["grants"])),
		flag(num(e["priceGems"]) > 0), flag(num(e["purchaseLimit"]) > 0),
		flag(num(e["dailyPurchaseLimit"]) > 0), strings.Join(kinds, "+"))
}

func flag(b bool) int {
	if b {
		return 1
	}
	return 0
}

// shopLedgerStore 建一个只带指定余额的存档目录。
func shopLedgerStore(t *testing.T, proto *Store, gems, coins int) (*Store, string) {
	t.Helper()
	saves := t.TempDir()
	raw, err := json.Marshal(map[string]any{
		"gems": gems, "coins": coins, "items": map[string]any{},
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(saves, "shop_bank.json"), raw, 0o644); err != nil {
		t.Fatal(err)
	}
	// 复用已加载的只读数据，避免每个用例重解析一遍 server/ 全表。
	return &Store{DataDir: proto.DataDir, SavesDir: saves, Data: proto.Data, AccountID: LocalAccountID}, saves
}

// shopLedgerSnapshot 把存档目录里的全部文件读成 JSON。
//
// 营业日键跨天会变，不属于商店行为，统一替换成占位符。
func shopLedgerSnapshot(t *testing.T, saves string) map[string]any {
	t.Helper()
	files := map[string]any{}
	entries, err := os.ReadDir(saves)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		raw, err := os.ReadFile(filepath.Join(saves, e.Name()))
		if err != nil {
			t.Fatal(err)
		}
		var v any
		if err := json.Unmarshal(raw, &v); err != nil {
			t.Fatalf("%s 不是合法 JSON: %v", e.Name(), err)
		}
		files[e.Name()] = v
	}
	for _, name := range []string{"shop_daily.json", "bonus_box.json"} {
		m, ok := files[name].(map[string]any)
		if !ok {
			continue
		}
		if _, ok := m["day"]; ok {
			m["day"] = "«day»"
		}
		if _, ok := m["openedDay"]; ok {
			m["openedDay"] = "«day»"
		}
	}
	return files
}

// shopLedgerRun 在一个独立存档目录里按次数重复购买，返回逐次结果与最终落盘。
func shopLedgerRun(t *testing.T, proto *Store, p shopLedgerProduct, gems, coins, calls int) shopLedgerCase {
	t.Helper()
	g, saves := shopLedgerStore(t, proto, gems, coins)
	c := shopLedgerCase{Product: p.ID, Shape: p.Shape, Calls: calls, Errors: []string{}, Rewards: [][]any{}}
	for i := 0; i < calls; i++ {
		res := g.PurchaseBundle(p.ID)
		c.Errors = append(c.Errors, str(res["error"]))
		c.Rewards = append(c.Rewards, arr(obj(res["itemRewardResponse"])["rewardItems"]))
	}
	c.Files = shopLedgerSnapshot(t, saves)
	return c
}

// TestShopLedgerSnapshot 是分形态的账本快照。
func TestShopLedgerSnapshot(t *testing.T) {
	proto := shopLedgerProto(t)
	cases := []shopLedgerCase{}
	shapes := map[string]bool{}
	for _, p := range shopLedgerCatalog(proto) {
		if shapes[p.Shape] {
			continue
		}
		shapes[p.Shape] = true
		for _, sc := range []struct {
			name  string
			gems  int
			coins int
			calls int
		}{
			{"rich", shopLedgerRichGems, shopLedgerRichCoins, 1},
			{"repeat", shopLedgerRichGems, shopLedgerRichCoins, 2},
			{"broke", 0, 0, 1},
		} {
			c := shopLedgerRun(t, proto, p, sc.gems, sc.coins, sc.calls)
			c.Scenario = sc.name
			cases = append(cases, c)
		}
	}
	sort.SliceStable(cases, func(i, j int) bool {
		if cases[i].Product != cases[j].Product {
			return cases[i].Product < cases[j].Product
		}
		return cases[i].Scenario < cases[j].Scenario
	})
	goldenCompare(t, "shop_ledger", cases)
}

// TestShopPurchaseGuards 断言每个形态代表的三条分支结果与记账键。
func TestShopPurchaseGuards(t *testing.T) {
	proto := shopLedgerProto(t)
	shapes := map[string]bool{}
	for _, p := range shopLedgerCatalog(proto) {
		if shapes[p.Shape] {
			continue
		}
		shapes[p.Shape] = true

		g, _ := shopLedgerStore(t, proto, shopLedgerRichGems, shopLedgerRichCoins)
		res := g.PurchaseBundle(p.ID)
		if e := str(res["error"]); e != "" {
			t.Fatalf("%s 余额充足却失败: %s", p.ID, e)
		}
		// 客户端靠 rewardItems 刷新界面；条数必须与发货清单一一对应。
		if rewards := arr(obj(res["itemRewardResponse"])["rewardItems"]); len(rewards) != len(arr(p.Entry["grants"])) {
			t.Fatalf("%s rewardItems %d 条，grants %d 条", p.ID, len(rewards), len(arr(p.Entry["grants"])))
		}

		daily := g.save("shop_daily.json")
		purchases := g.save("shop_purchases.json")
		limit := num(p.Entry["purchaseLimit"])
		if limit > 0 && num(purchases[str(p.Entry["guid"])]) != 1 {
			t.Fatalf("%s 限购计数没有记为 1", p.ID)
		}
		cardID := shopLedgerCardOf(p.Entry)
		if cardID != "" && num(obj(daily["cards"])[cardID]) != 1 {
			t.Fatalf("%s 卡牌当日计数没有记为 1", p.ID)
		}
		if num(p.Entry["dailyPurchaseLimit"]) > 0 && num(obj(daily["freeBoxes"])[str(p.Entry["guid"])]) != 1 {
			t.Fatalf("%s 每日限领计数没有记为 1", p.ID)
		}

		// 第二次购买：限购/日限必须被挡，其余商品允许再买。
		wantSecond := ""
		switch {
		case limit > 0:
			wantSecond = "purchaseLimit"
		case cardID != "" || num(p.Entry["dailyPurchaseLimit"]) > 0:
			wantSecond = "alreadyPurchased"
		}
		if got := str(g.PurchaseBundle(p.ID)["error"]); got != wantSecond {
			t.Fatalf("%s 第二次购买 error=%q want %q", p.ID, got, wantSecond)
		}
	}
}

// TestShopPurchaseFailureWritesNothing 余额不足时不允许留下任何副作用。
//
// 已踩过的坑：旧实现在发放循环里就地写 workers.json / boxes.json，
// 一旦后面的卡牌费用不足，工人上限已经涨了、钱却没扣。
func TestShopPurchaseFailureWritesNothing(t *testing.T) {
	proto := shopLedgerProto(t)
	for _, p := range shopLedgerCatalog(proto) {
		if num(p.Entry["priceGems"]) <= 0 || shopLedgerCardOf(p.Entry) != "" {
			continue
		}
		g, saves := shopLedgerStore(t, proto, 0, 0)
		if got := str(g.PurchaseBundle(p.ID)["error"]); got != "affordable" {
			t.Fatalf("%s 零余额应返回 affordable，实际 %q", p.ID, got)
		}
		bank := g.save("shop_bank.json")
		if num(bank["gems"]) != 0 || num(bank["coins"]) != 0 {
			t.Fatalf("%s 失败后银行被改动: %v", p.ID, bank)
		}
		for _, name := range []string{"shop_purchases.json", "workers.json", "boxes.json"} {
			if _, err := os.Stat(filepath.Join(saves, name)); err == nil {
				t.Fatalf("%s 失败后仍写出了 %s", p.ID, name)
			}
		}
	}
}

// shopLedgerCardOf 取商品发放的卡牌 ID。
func shopLedgerCardOf(e map[string]any) string {
	for _, gv := range arr(e["grants"]) {
		if id := str(obj(gv)["shopCard"]); id != "" {
			return id
		}
	}
	return ""
}

func shopLedgerProto(t *testing.T) *Store {
	t.Helper()
	root := "../../../server"
	if _, err := os.Stat(root); err != nil {
		t.Skip("workspace server data not available")
	}
	return MustNew(root, t.TempDir())
}
