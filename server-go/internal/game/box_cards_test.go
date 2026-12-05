// 本文件锁定宝箱卡牌的岛屿过滤规则（回归测试，随 go test 常跑）：
//   - 任何岛、任何箱都不得开出 unlock > 当前岛 的卡；
//   - 每次开箱的发卡数必须等于该等级 totalCards（候选为空要降档，不能吞卡）；
//   - 岛屿索引要夹进 card_unlocks 的合法区间（Island_11 变体的 11/12 → 10）；
//   - card_unlocks 必须覆盖全部卡池卡。
//
// 更重的逐岛逐箱统计见 box_cards_audit_test.go（BOX_AUDIT=1 才跑）。
package game

import (
	"math/rand"
	"os"
	"path/filepath"
	"testing"
)

// boxTestRoot 返回工作区的 server 数据目录；数据不在时跳过（与 golden 测试一致）。
func boxTestRoot(t *testing.T) string {
	t.Helper()
	root := "../../../server"
	if _, err := os.Stat(root); err != nil {
		t.Skip("workspace server data not available")
	}
	return root
}

// hasFixedRewards 报告该箱是否配置了固定奖励（ItemPoolOverwrites）。
// 带固定奖励的箱子走 rollBoxRewards 的固定分支，不做随机抽卡，
// 因此下面所有“抽卡规则”测试都必须跳过它——那是礼包/教程箱，不是随机箱。
func hasFixedRewards(raw map[string]any) bool {
	return len(arr(obj(raw)["fixedRewards"])) > 0
}

// cardUnlockTable 把 card_unlocks.json 读成 GUID → 解锁序号。
func cardUnlockTable(t *testing.T, g *Store) map[string]int {
	t.Helper()
	out := map[string]int{}
	for guid, v := range obj(obj(g.data("card_unlocks.json"))["cards"]) {
		out[guid] = num(v)
	}
	if len(out) == 0 {
		t.Fatal("card_unlocks.json 为空")
	}
	return out
}

// TestBoxRewardsMatchUnlockTable 逐岛逐箱抽 20 次：不许越界，且必须发满 totalCards。
func TestBoxRewardsMatchUnlockTable(t *testing.T) {
	g := MustNew(boxTestRoot(t), t.TempDir())
	rng := rand.New(rand.NewSource(7))
	g.WithRand(rng.Intn, rng.Float64)

	unlocks := cardUnlockTable(t, g)
	boxes := obj(g.data("box_data.json")["boxes"])
	maxIsland := 0
	for _, v := range g.islandDefs() {
		if n := num(obj(v)["index"]); n > maxIsland {
			maxIsland = n
		}
	}

	for idx := 0; idx <= maxIsland; idx++ {
		limit := g.clampIslandIndex(idx)
		for cid, raw := range boxes {
			if hasFixedRewards(obj(raw)) {
				continue // 固定奖励箱不抽卡，见 hasFixedRewards
			}
			levels := arr(obj(raw)["levels"])
			if len(levels) == 0 {
				continue
			}
			lv := idx
			if lv >= len(levels) {
				lv = len(levels) - 1
			}
			want := num(obj(levels[lv])["totalCards"])
			for run := 0; run < 20; run++ {
				got := 0
				for _, rw := range g.rollBoxRewards(cid, lv, idx) {
					if rw.Cards <= 0 {
						continue
					}
					u, ok := unlocks[rw.GUID]
					if !ok {
						t.Fatalf("岛%d 箱%s 抽到未登记卡 %s", idx, cid, rw.GUID)
					}
					if u > limit {
						t.Fatalf("岛%d 箱%s 抽到越界卡 %s unlock=%d > %d", idx, cid, rw.GUID, u, limit)
					}
					got += rw.Cards
				}
				if got != want {
					t.Fatalf("岛%d 箱%s lv%d 发卡 %d，应发 %d", idx, cid, lv, got, want)
				}
			}
		}
	}
}

// TestBoxEmptyRarityPoolFallsBack：教程岛没有稀有 3 卡，必出传说箱必须降档发 1 张，
// 而不是整箱 0 卡（这是 2026-10-25 修掉的吞卡 bug）。
func TestBoxEmptyRarityPoolFallsBack(t *testing.T) {
	g := MustNew(boxTestRoot(t), t.TempDir())
	g.WithRand(func(int) int { return 0 }, func() float64 { return 0.99 })

	const legendary = "7d5053099044bb841b3b1ebae8b1b071" // GachaBox_Shop_Legendary（rarity3 pct=1）
	rewards := g.rollBoxRewards(legendary, 0, 0)
	total := 0
	for _, rw := range rewards {
		if rw.Cards > 0 {
			total += rw.Cards
		}
	}
	if total != 1 {
		t.Fatalf("教程岛传说箱发卡 %d 张，应发 1 张（候选为空时要降档）", total)
	}
}

// TestBoxIslandIndexClampedToCardRange：两个 Island_11 变体在 islands.json 里是 11/12，
// 但客户端群岛与 ItemPools 只到 10，箱子索引必须夹到上界。
func TestBoxIslandIndexClampedToCardRange(t *testing.T) {
	g := MustNew(boxTestRoot(t), t.TempDir())
	max := g.maxCardUnlock()
	if max < 0 {
		t.Skip("card_unlocks 为空，跳过钳制检查")
	}
	saves := t.TempDir()
	raw := []byte(`{"configId":"6042acd19f74b8b46b4ee9535c77247c"}`) // Island_11 变体（index=11）
	if err := os.WriteFile(filepath.Join(saves, "current_island.json"), raw, 0o644); err != nil {
		t.Fatal(err)
	}
	g = MustNew(boxTestRoot(t), saves)
	if got := g.boxIslandIndex(); got != max {
		t.Fatalf("Island_11 的箱子索引=%d，应夹到 %d", got, max)
	}
}

// TestCardUnlocksCoversEveryPoolCard：卡池里的每张卡都必须有解锁记录，
// 否则它会被 isAllowedCard 永久过滤（数据坏了要在这里就炸）。
func TestCardUnlocksCoversEveryPoolCard(t *testing.T) {
	g := MustNew(boxTestRoot(t), t.TempDir())
	cards := obj(obj(g.data("card_unlocks.json"))["cards"])
	if len(cards) == 0 {
		t.Fatal("card_unlocks.json 为空")
	}
	missing := []string{}
	for _, list := range obj(g.data("box_data.json")["pools"]) {
		for _, e := range arr(list) {
			pair := arr(e)
			if len(pair) < 2 {
				continue
			}
			guid := str(pair[1])
			if _, ok := cards[guid]; !ok {
				missing = append(missing, guid)
			}
		}
	}
	if len(missing) > 0 {
		t.Fatalf("%d 张卡池卡没有解锁记录：%v", len(missing), missing)
	}
}

// TestBoxFixedRewardsEmitted 锁定固定奖励箱（ItemPoolOverwrites → box_data.fixedRewards）：
// 这些箱子必须把配置里的每一条固定奖励原样发出（含卡），
// 不能只发资源、也不能被稀有度过滤掉。教程箱 H02 给喷火器就靠这条。
func TestBoxFixedRewardsEmitted(t *testing.T) {
	g := MustNew(boxTestRoot(t), t.TempDir())
	g.WithRand(func(int) int { return 0 }, func() float64 { return 0.99 })
	g.cardUnlocks()

	checked := 0
	for cid, raw := range obj(g.data("box_data.json")["boxes"]) {
		box := obj(raw)
		fixed := arr(box["fixedRewards"])
		if len(fixed) == 0 {
			continue
		}
		checked++
		want := map[string]int{}
		cards := map[string]int{}
		for _, fv := range fixed {
			f := obj(fv)
			guid := str(f["guid"])
			if n := num(f["numCards"]); n > 0 {
				cards[guid] += n
			} else {
				want[guid] += num(f["amount"])
			}
		}
		got := map[string]int{}
		gotCards := map[string]int{}
		for _, rw := range g.rollBoxRewards(cid, 0, 0) {
			if rw.Cards > 0 {
				gotCards[rw.GUID] += rw.Cards
			} else {
				got[rw.GUID] += rw.Amount
			}
		}
		for guid, n := range want {
			if got[guid] != n {
				t.Fatalf("%s 固定奖励 %s 发出 %d，应为 %d", cid, guid, got[guid], n)
			}
		}
		for guid, n := range cards {
			if gotCards[guid] != n {
				t.Fatalf("%s 固定卡 %s 发出 %d 张，应为 %d", cid, guid, gotCards[guid], n)
			}
		}
	}
	if checked == 0 {
		t.Fatal("没有任何箱子带 fixedRewards，数据没导出")
	}
	t.Logf("固定奖励箱 %d 个，全部按配置发出", checked)
}

// TestBoxResourceAmountsInRange 校验每个箱子每一档的资源发放在配置区间内，
// 且卡牌总张数等于 totalCards。黄金/宝石/钢材都走这条路径，钱不对先看这里。
func TestBoxResourceAmountsInRange(t *testing.T) {
	g := MustNew(boxTestRoot(t), t.TempDir())
	rng := rand.New(rand.NewSource(2026))
	g.WithRand(rng.Intn, rng.Float64)
	g.cardUnlocks()

	boxes := obj(g.data("box_data.json")["boxes"])
	for cid, raw := range boxes {
		if hasFixedRewards(obj(raw)) {
			continue // 固定奖励箱不发随机资源，见 hasFixedRewards
		}
		levels := arr(obj(raw)["levels"])
		for li := range levels {
			lv := obj(levels[li])
			wantCards := num(lv["totalCards"])
			ranges := map[string][2]int{}
			for _, rv := range arr(lv["resources"]) {
				r := obj(rv)
				ranges[str(r["guid"])] = [2]int{num(r["min"]), num(r["max"])}
			}
			for run := 0; run < 40; run++ {
				cards := 0
				got := map[string]int{}
				for _, rw := range g.rollBoxRewards(cid, li, 10) {
					if rw.Cards > 0 {
						cards += rw.Cards
						continue
					}
					got[rw.GUID] += rw.Amount
				}
				if cards != wantCards {
					t.Fatalf("%s L%d 发卡 %d，应为 %d", cid, li, cards, wantCards)
				}
				for guid, rg := range ranges {
					if a := got[guid]; a < rg[0] || a > rg[1] {
						t.Fatalf("%s L%d 资源 %s=%d 不在 [%d,%d]", cid, li, guid, a, rg[0], rg[1])
					}
				}
			}
		}
	}
}

// TestBoxCardTypesCapped 校验“一箱不要太多卡种”：
// 不同卡种数 ≤ max(NumSlots, 非空稀有度组数上限)，且同箱内不重复同一种卡。
func TestBoxCardTypesCapped(t *testing.T) {
	g := MustNew(boxTestRoot(t), t.TempDir())
	rng := rand.New(rand.NewSource(11))
	g.WithRand(rng.Intn, rng.Float64)
	g.cardUnlocks()

	boxes := obj(g.data("box_data.json")["boxes"])
	for cid, raw := range boxes {
		box := obj(raw)
		if hasFixedRewards(box) {
			continue // 固定奖励箱不抽卡，见 hasFixedRewards
		}
		slots := num(box["slots"])
		if slots <= 0 {
			slots = defaultBoxSlots
		}
		levels := arr(box["levels"])
		for li := range levels {
			// 稀有度最多 3 种 + 普通 1 种，这是“不可合并”的下限。
			limit := slots
			if limit < 4 {
				limit = 4
			}
			for run := 0; run < 20; run++ {
				seen := map[string]bool{}
				for _, rw := range g.rollBoxRewards(cid, li, 10) {
					if rw.Cards <= 0 {
						continue
					}
					if rw.Cards < 1 {
						t.Fatalf("%s L%d 出现 0 张的卡堆", cid, li)
					}
					if seen[rw.GUID] {
						t.Fatalf("%s L%d 同箱重复卡 %s", cid, li, rw.GUID)
					}
					seen[rw.GUID] = true
				}
				if n := len(seen); n > limit {
					t.Fatalf("%s L%d 开出 %d 种卡，上限 %d（slots=%d）", cid, li, n, limit, slots)
				}
			}
		}
	}
}

// TestBonusBoxCardTypes 锁定手提箱（slots=2）的卡种数：Island_1 一箱 8 张，
// 常态是“稀有+普通”2 种，出史诗时 3 种；改造前是 8 种。
func TestBonusBoxCardTypes(t *testing.T) {
	g := MustNew(boxTestRoot(t), t.TempDir())
	rng := rand.New(rand.NewSource(5))
	g.WithRand(rng.Intn, rng.Float64)

	total, types, coins := 0, 0, 0
	const runs = 300
	for i := 0; i < runs; i++ {
		n, c, coin := 0, 0, 0
		for _, rw := range g.rollBoxRewards(bonusBoxConfigID, 1, 1) {
			if rw.Cards > 0 {
				n += rw.Cards
				c++
			}
			if rw.GUID == CoinGUID {
				coin += rw.Amount
			}
		}
		if n != 8 {
			t.Fatalf("手提箱 L1 发卡 %d 张，应为 8", n)
		}
		if c < 1 || c > 3 {
			t.Fatalf("手提箱 L1 卡种 %d，应在 1..3（稀有+史诗+普通）", c)
		}
		if coin < 100 || coin > 125 {
			t.Fatalf("手提箱 L1 金币 %d 不在 100~125", coin)
		}
		total += n
		types += c
		coins += coin
	}
	avg := float64(types) / float64(runs)
	if avg > 2.6 {
		t.Fatalf("手提箱平均卡种 %.2f，应 ≤2.6", avg)
	}
	t.Logf("手提箱 L1：%d 次，平均卡种 %.2f，平均金币 %.1f", runs, avg, float64(coins)/float64(runs))
}
