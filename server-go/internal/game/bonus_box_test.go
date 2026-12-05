// 本文件锁定“丧尸手提箱”（openBonusBox）的结算契约：
//   - 击杀未攒满 BonusBoxMaxAmount（200）不许开；
//   - 开箱必须真的抽出 GachaBox_Zombie 的内容（rewardItems 非空），
//     并按当前岛索引取等级（level 1 = Island_1：8 张卡 + 100~125 金币 + 3 宝石）；
//   - 开完清零击杀进度、当天次数 +1；
//   - 每日上限 = 资产 NumBonusBoxesPerDay（5），每次都要重新攒满击杀。
//
// 背景：2026-10-25 之前这里只回“档案 + 空奖励”，客户端 OpenBoxScreen 收到 0 条奖励
// （日志 `Invalid RewardPage 0 . Max reward list contains 0 items`），
// 玩家的击杀进度却已经被清零。
package game

import (
	"math/rand"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// island1ConfigID 是岛屿 1 的 configId（index=1，箱子等级取 1）。
const island1ConfigID = "32d076732bc8f2a4ea70fffb3bb9b936"

// bonusBoxStore 造一份隔离存档：当前岛 = Island_1，bonus_box.json 由调用方给定。
func bonusBoxStore(t *testing.T, bonus map[string]any, now time.Time) (*Store, string) {
	t.Helper()
	dir := t.TempDir()
	writeDailySave(t, dir, "current_island.json", map[string]any{"configId": island1ConfigID})
	if bonus != nil {
		writeDailySave(t, dir, "bonus_box.json", bonus)
	}
	g := MustNew(boxTestRoot(t), dir).WithClock(func() time.Time { return now })
	rng := rand.New(rand.NewSource(11))
	return g.WithRand(rng.Intn, rng.Float64), dir
}

func TestOpenBonusBoxGrantsZombieBoxRewards(t *testing.T) {
	now := time.Date(2026, 10, 25, 4, 0, 0, 0, time.UTC) // 北京 12:00
	g, dir := bonusBoxStore(t, map[string]any{
		"kills": 260, "openedDay": shopDayKey(now), "openedToday": 0, "lastOpened": 0,
	}, now)

	// 期望值直接取资产：GachaBox_Zombie 的 level 1（当前岛索引 = 1）。
	box := obj(obj(g.data("box_data.json")["boxes"])[bonusBoxConfigID])
	if len(box) == 0 {
		t.Fatalf("box_data.json 里没有 %s（GachaBox_Zombie）", bonusBoxConfigID)
	}
	levels := arr(box["levels"])
	if len(levels) < 2 {
		t.Fatalf("GachaBox_Zombie 只有 %d 个等级，取不到 level 1", len(levels))
	}
	lv := obj(levels[1])
	wantCards := num(lv["totalCards"])

	resp := g.OpenBonusBox()
	if e := str(resp["error"]); e != "" {
		t.Fatalf("开箱失败: %s", e)
	}

	items := arr(obj(resp["itemRewardResponse"])["rewardItems"])
	if len(items) == 0 {
		t.Fatal("rewardItems 为空：客户端会报 Invalid RewardPage 0（手提箱无物品）")
	}
	coins, gems, cards := 0, 0, 0
	for _, raw := range items {
		e := obj(raw)
		switch str(e["itemConfigId"]) {
		case CoinGUID:
			coins += num(e["amount"])
		case GemsGUID:
			gems += num(e["amount"])
		default:
			cards += num(e["numCards"])
		}
	}
	if cards != wantCards {
		t.Fatalf("发卡 %d 张，应为 level 1 的 totalCards=%d", cards, wantCards)
	}
	if gems <= 0 {
		t.Fatal("手提箱没有宝石")
	}
	minCoins, maxCoins := 0, 0
	for _, raw := range arr(lv["resources"]) {
		if r := obj(raw); str(r["guid"]) == CoinGUID {
			minCoins, maxCoins = num(r["min"]), num(r["max"])
		}
	}
	if minCoins == 0 {
		t.Fatal("GachaBox_Zombie level 1 没有金币配置")
	}
	if coins < minCoins || coins > maxCoins {
		t.Fatalf("金币 %d 不在 level 1 区间 [%d,%d]", coins, minCoins, maxCoins)
	}

	// 银行必须同步收到资源。
	bank := g.save("shop_bank.json")
	if got := num(bank["coins"]); got != coins {
		t.Fatalf("shop_bank.coins=%d，本次奖励 %d", got, coins)
	}
	if got := num(bank["gems"]); got != gems {
		t.Fatalf("shop_bank.gems=%d，本次奖励 %d", got, gems)
	}

	// 状态：清零击杀、当天次数 +1、lastOpened 落在本次请求的时钟上。
	bonus := g.bonusState()
	if got := num(bonus["kills"]); got != 0 {
		t.Fatalf("kills=%d，开箱后应清零", got)
	}
	if got := num(bonus["openedToday"]); got != 1 {
		t.Fatalf("openedToday=%d，开一次后应为 1", got)
	}
	if got := int64(num(bonus["lastOpened"])); got != now.UnixMilli() {
		t.Fatalf("lastOpened=%d，应为 %d", got, now.UnixMilli())
	}

	// 档案侧：背包非空、bonusBoxState 同步（客户端按它算冷却）。
	prof := obj(resp["playerProfileResponse"])
	if len(arr(prof["inventoryItems"])) == 0 {
		t.Fatal("playerProfileResponse.inventoryItems 为空")
	}
	if got := num(obj(prof["bonusBoxState"])["numTimesOpened"]); got != 1 {
		t.Fatalf("档案 bonusBoxState.numTimesOpened=%d，应为 1", got)
	}
	if _, err := os.Stat(filepath.Join(dir, "boxes.json")); err == nil {
		t.Fatal("手提箱不应生成箱子实例（它当场结算）")
	}
}

func TestOpenBonusBoxRequiresKillProgress(t *testing.T) {
	now := time.Date(2026, 10, 25, 4, 0, 0, 0, time.UTC)
	need := num(readMap(filepath.Join(boxTestRoot(t), "islands_config.json"))["bonusBoxMaxAmount"])
	if need <= 0 {
		t.Fatal("islands_config.json 缺 bonusBoxMaxAmount")
	}
	g, dir := bonusBoxStore(t, map[string]any{
		"kills": need - 1, "openedDay": shopDayKey(now), "openedToday": 0,
	}, now)

	if got := str(g.OpenBonusBox()["error"]); got != "bonusNotFulfilled" {
		t.Fatalf("error=%q，击杀不足应为 bonusNotFulfilled", got)
	}
	bonus := g.bonusState()
	if got := num(bonus["kills"]); got != need-1 {
		t.Fatalf("kills=%d，被拒时不应改动", got)
	}
	if got := num(bonus["openedToday"]); got != 0 {
		t.Fatalf("openedToday=%d，被拒时不应计数", got)
	}
	if _, err := os.Stat(filepath.Join(dir, "shop_bank.json")); err == nil {
		t.Fatal("被拒时不应发放任何奖励")
	}
}

func TestOpenBonusBoxRejectsAtDailyLimit(t *testing.T) {
	now := time.Date(2026, 10, 25, 4, 0, 0, 0, time.UTC)
	g, _ := bonusBoxStore(t, map[string]any{
		"kills": 300, "openedDay": shopDayKey(now), "openedToday": 5,
	}, now)

	if got := str(g.OpenBonusBox()["error"]); got != "bonusAlreadyOpened" {
		t.Fatalf("error=%q，当天已开满应为 bonusAlreadyOpened", got)
	}
	if got := num(g.bonusState()["kills"]); got != 300 {
		t.Fatalf("kills=%d，被拒时不应清零", got)
	}
}

// TestOpenBonusBoxFivePerDay 锁定资产 NumBonusBoxesPerDay=5：
// 同一天可开 5 次，每次都要重新攒满 200 击杀；第 6 次即使击杀满也拒绝。
func TestOpenBonusBoxFivePerDay(t *testing.T) {
	now := time.Date(2026, 10, 25, 4, 0, 0, 0, time.UTC)
	g, _ := bonusBoxStore(t, map[string]any{
		"kills": 0, "openedDay": shopDayKey(now), "openedToday": 0,
	}, now)

	limit := g.bonusBoxOpensPerDay()
	if limit != 5 {
		t.Fatalf("bonusBoxOpensPerDay=%d，资产 NumBonusBoxesPerDay 应为 5", limit)
	}
	need := g.bonusBoxMaxKills()
	for i := 1; i <= limit; i++ {
		b := g.bonusState()
		b["kills"] = need
		if err := g.writeSave("bonus_box.json", b); err != nil {
			t.Fatal(err)
		}
		if e := str(g.OpenBonusBox()["error"]); e != "" {
			t.Fatalf("第 %d 次开箱失败: %s", i, e)
		}
		if got := num(g.bonusState()["openedToday"]); got != i {
			t.Fatalf("第 %d 次后 openedToday=%d，应为 %d", i, got, i)
		}
		if got := num(g.bonusState()["kills"]); got != 0 {
			t.Fatalf("第 %d 次后 kills=%d，应清零", i, got)
		}
	}

	b := g.bonusState()
	b["kills"] = need
	if err := g.writeSave("bonus_box.json", b); err != nil {
		t.Fatal(err)
	}
	if got := str(g.OpenBonusBox()["error"]); got != "bonusAlreadyOpened" {
		t.Fatalf("error=%q，超过每日上限应为 bonusAlreadyOpened", got)
	}
}
