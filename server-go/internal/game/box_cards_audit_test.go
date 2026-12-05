// 本文件是宝箱卡牌审计工具（默认跳过，避免拖慢 go test）。
//
// 用法：
//
//	BOX_AUDIT=1 go test ./internal/game -run TestBoxCardsAudit -v
//	BOX_AUDIT=1 BOX_AUDIT_RUNS=500 go test ./internal/game -run TestBoxCardsAudit -v
//
// 它做四件事：
//  1. 索引台账：card_unlocks 的解锁序号上界 vs islands.json 的岛数量，标出越界岛；
//  2. 数据完整性：池内卡是否都登记了解锁岛、有解锁岛的卡是否都进得了箱池；
//  3. 结构空档：某岛某稀有度的候选集为空（必出箱会 0 卡）；
//  4. 多次开箱：逐岛逐箱跑 N 次真实抽取，校验越界卡、未登记卡、非本箱卡、
//     总卡数是否等于 totalCards、资源是否落在 min~max。
//
// 抽取走的是生产代码 rollBoxRewards，不是复刻实现；候选集与稀有度归属由
// box_data.pools 独立复算，用来交叉验证。
package game

import (
	"fmt"
	"math/rand"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"testing"
)

func TestBoxCardsAudit(t *testing.T) {
	if os.Getenv("BOX_AUDIT") == "" {
		t.Skip("审计工具：设 BOX_AUDIT=1 运行（BOX_AUDIT_RUNS 可调次数，默认 200）")
	}
	runs := 200
	if v := os.Getenv("BOX_AUDIT_RUNS"); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n > 0 {
			runs = n
		}
	}

	g := MustNew("../../../server", t.TempDir())
	// 固定种子：同一份数据每次跑出的报告完全一致，便于对比。
	g.WithRand(rand.New(rand.NewSource(20261025)).Intn, rand.New(rand.NewSource(20261025)).Float64)

	unlocks := map[string]int{}
	for guid, v := range obj(obj(g.data("card_unlocks.json"))["cards"]) {
		unlocks[guid] = num(v)
	}
	boxData := g.data("box_data.json")
	boxes := obj(boxData["boxes"])
	poolList := obj(boxData["pools"])
	defs := g.islandDefs()

	// 岛屿索引台账：按 index、guid 排序，保证报告可复现。
	type islandRow struct {
		idx        int
		name, guid string
	}
	rows := make([]islandRow, 0, len(defs))
	for guid, v := range defs {
		def := obj(v)
		rows = append(rows, islandRow{num(def["index"]), fmt.Sprintf("%v", def["name"]), str(guid)})
	}
	sort.Slice(rows, func(i, j int) bool {
		if rows[i].idx != rows[j].idx {
			return rows[i].idx < rows[j].idx
		}
		return rows[i].guid < rows[j].guid
	})
	names := map[int]string{}
	maxIdx := -1
	for _, r := range rows {
		part := fmt.Sprintf("%s(%s)", r.name, r.guid[:6])
		if prev, ok := names[r.idx]; ok {
			names[r.idx] = prev + " / " + part
		} else {
			names[r.idx] = part
		}
		if r.idx > maxIdx {
			maxIdx = r.idx
		}
	}
	maxUnlock := -1
	for _, u := range unlocks {
		if u > maxUnlock {
			maxUnlock = u
		}
	}

	// 卡池 → 稀有度归属 + 候选集（独立复算，用来交叉验证生产代码）。
	poolByRarity := map[int][]string{}
	rarityOf := map[string]int{}
	inAnyPool := map[string]bool{}
	poolKeys := make([]string, 0, len(poolList))
	for key := range poolList {
		poolKeys = append(poolKeys, key)
	}
	sort.Strings(poolKeys)
	for _, key := range poolKeys {
		parts := strings.Split(key, ":")
		if len(parts) != 2 {
			continue
		}
		rar, _ := strconv.Atoi(parts[1])
		for _, e := range arr(poolList[key]) {
			pair := arr(e)
			if len(pair) < 2 {
				continue
			}
			guid := str(pair[1])
			if guid == "" {
				continue
			}
			poolByRarity[rar] = append(poolByRarity[rar], guid)
			rarityOf[guid] = rar
			inAnyPool[guid] = true
		}
	}
	cands := func(rar, idx int) []string {
		out := []string{}
		for _, guid := range poolByRarity[rar] {
			if u, ok := unlocks[guid]; ok && u <= idx {
				out = append(out, guid)
			}
		}
		return out
	}

	// 可读名字：卡池条目自带 name；池外的卡从商店/礼包的 `_from` 反查。
	nameOf := map[string]string{}
	for _, key := range poolKeys {
		for _, e := range arr(poolList[key]) {
			pair := arr(e)
			if len(pair) >= 2 && str(pair[0]) != "" {
				nameOf[str(pair[1])] = str(pair[0])
			}
		}
	}
	shop := g.data("shop_data.json")
	for _, pack := range []string{"offers", "products"} {
		for _, v := range arr(shop[pack]) {
			e := obj(v)
			label := str(e["name"])
			if title := str(e["title"]); title != "" {
				label += "/" + title
			}
			for _, gv := range arr(e["grants"]) {
				gg := obj(gv)
				for _, key := range []string{"item", "shopCard"} {
					id := str(gg[key])
					if id == "" {
						continue
					}
					if _, ok := nameOf[id]; ok {
						continue
					}
					if from := str(gg["_from"]); from != "" {
						nameOf[id] = from
					} else {
						nameOf[id] = label
					}
				}
			}
		}
	}
	labelOf := func(guid string) string {
		if n := nameOf[guid]; n != "" {
			return n
		}
		return guid
	}

	var b strings.Builder
	say := func(format string, args ...any) {
		fmt.Fprintf(&b, format+"\n", args...)
	}

	say("=== 宝箱卡牌审计（runs=%d）===", runs)
	say("数据：islands.json %d 条（index 0..%d）｜card_unlocks %d 张（unlock 0..%d）｜箱子 %d 种",
		len(defs), maxIdx, len(unlocks), maxUnlock, len(boxes))
	say("")

	// ---- 1. 索引台账 ------------------------------------------------------
	say("[1] 岛屿索引台账")
	idxKeys := make([]int, 0, len(names))
	for idx := range names {
		idxKeys = append(idxKeys, idx)
	}
	sort.Ints(idxKeys)
	for _, idx := range idxKeys {
		flag := ""
		if idx > maxUnlock {
			flag = "  ← 超出卡牌解锁表上界（客户端群岛里没有这座岛）"
		}
		say("   index %2d = %s%s", idx, names[idx], flag)
	}
	say("")

	// ---- 2. 数据完整性 ----------------------------------------------------
	say("[2] 数据完整性")
	poolNotRegistered := make([]string, 0)
	for guid := range inAnyPool {
		if _, ok := unlocks[guid]; !ok {
			poolNotRegistered = append(poolNotRegistered, guid)
		}
	}
	sort.Strings(poolNotRegistered)
	if len(poolNotRegistered) == 0 {
		say("   池内卡 → 解锁表：%d/%d 全覆盖", len(inAnyPool), len(inAnyPool))
	}
	for _, guid := range poolNotRegistered {
		say("   池内卡未登记解锁岛：%s", guid)
	}
	neverDroppable := make([]string, 0)
	for guid, u := range unlocks {
		if u <= maxUnlock && !inAnyPool[guid] {
			neverDroppable = append(neverDroppable, guid)
		}
	}
	sort.Strings(neverDroppable)
	say("   有解锁岛但不在任何卡池：%d 张（商店/礼包专属卡就不会进箱子，需人工确认）", len(neverDroppable))
	for _, guid := range neverDroppable {
		say("     %-42s unlock=%d  (%s)", labelOf(guid), unlocks[guid], guid)
	}
	say("")

	// ---- 3. 结构空档 ------------------------------------------------------
	say("[3] 结构空档（某岛某稀有度候选为空；rollBoxRewards 会逐级降档，不再少发）")
	// 岛 → 稀有度 → 受影响箱型（必出箱单独标出）。
	type gap struct {
		boxes     []string
		guarantee bool
	}
	emptyByIsland := map[int]map[int]*gap{}
	boxIDs := make([]string, 0, len(boxes))
	for cid := range boxes {
		boxIDs = append(boxIDs, cid)
	}
	sort.Strings(boxIDs)
	for idx := 0; idx <= maxIdx; idx++ {
		for _, cid := range boxIDs {
			box := obj(boxes[cid])
			levels := arr(box["levels"])
			if len(levels) == 0 {
				continue
			}
			lv := idx
			if lv >= len(levels) {
				lv = len(levels) - 1
			}
			for _, rv := range arr(obj(levels[lv])["rarities"]) {
				r := obj(rv)
				pct, _ := r["pct"].(float64)
				if pct <= 0 {
					continue
				}
				rar := num(r["rarity"])
				if len(cands(rar, idx)) > 0 {
					continue
				}
				if emptyByIsland[idx] == nil {
					emptyByIsland[idx] = map[int]*gap{}
				}
				gp := emptyByIsland[idx][rar]
				if gp == nil {
					gp = &gap{}
					emptyByIsland[idx][rar] = gp
				}
				gp.boxes = append(gp.boxes, str(box["name"]))
				if pct >= 1 {
					gp.guarantee = true
				}
			}
		}
	}
	emptyKeys := make([]int, 0, len(emptyByIsland))
	for idx := range emptyByIsland {
		emptyKeys = append(emptyKeys, idx)
	}
	sort.Ints(emptyKeys)
	if len(emptyKeys) == 0 {
		say("   无")
	}
	for _, idx := range emptyKeys {
		rars := make([]int, 0, len(emptyByIsland[idx]))
		for rar := range emptyByIsland[idx] {
			rars = append(rars, rar)
		}
		sort.Ints(rars)
		for _, rar := range rars {
			gp := emptyByIsland[idx][rar]
			tag := "概率触发：触发时按低一档补"
			if gp.guarantee {
				tag = "必出箱：整箱降档发放"
			}
			shown := gp.boxes
			extra := ""
			if len(shown) > 6 {
				shown = shown[:6]
				extra = fmt.Sprintf(" 等 %d 个箱型", len(gp.boxes))
			}
			say("   岛%d rarity%d 候选=0：%s；%s%s", idx, rar, strings.Join(shown, ", "), tag, extra)
		}
	}
	say("")

	// ---- 4. 多次开箱 ------------------------------------------------------
	say("[4] 多次开箱（每岛每箱 %d 次）", runs)
	say("   岛  开箱数   发卡/应发        越界 未登记 非本箱 重复 卡数不符 资源越界 空箱 卡种(均/最大) 覆盖(实见/可得)")
	type stat struct {
		opens, cards, want               int
		leak, unknown, foreign, mismatch int
		dup, badRes, empty               int
		typesSum, typesMax               int
		seen, reachable                  map[string]bool
	}
	stats := map[int]*stat{}
	for idx := 0; idx <= maxIdx; idx++ {
		st := &stat{seen: map[string]bool{}, reachable: map[string]bool{}}
		stats[idx] = st
		for _, cid := range boxIDs {
			box := obj(boxes[cid])
			levels := arr(box["levels"])
			if len(levels) == 0 {
				continue
			}
			lvIdx := idx
			if lvIdx >= len(levels) {
				lvIdx = len(levels) - 1
			}
			lv := obj(levels[lvIdx])
			want := num(lv["totalCards"])

			// 该箱在该岛的可出集合：配置里最高稀有度以下全部算上（rollBoxRewards 在
			// 某档候选为空时会逐级降档，末尾还用 pool(0) 填满剩余张数）。
			allowed := map[string]bool{}
			addPool := func(rar int) {
				for _, guid := range cands(rar, idx) {
					allowed[guid] = true
					st.reachable[guid] = true
				}
			}
			maxRar := 0
			for _, rv := range arr(lv["rarities"]) {
				if r := num(obj(rv)["rarity"]); r > maxRar {
					maxRar = r
				}
			}
			for rar := 0; rar <= maxRar; rar++ {
				addPool(rar)
			}
			resRange := map[string][2]int{}
			for _, rv := range arr(lv["resources"]) {
				r := obj(rv)
				resRange[str(r["guid"])] = [2]int{num(r["min"]), num(r["max"])}
			}

			for run := 0; run < runs; run++ {
				st.opens++
				st.want += want
				got := 0
				drawn := map[string]bool{}
				for _, rw := range g.rollBoxRewards(cid, lvIdx, idx) {
					if rw.Cards > 0 {
						u, ok := unlocks[rw.GUID]
						switch {
						case !ok:
							st.unknown++
						case u > idx:
							st.leak++
						}
						if !allowed[rw.GUID] {
							st.foreign++
						}
						if drawn[rw.GUID] {
							st.dup++
						}
						drawn[rw.GUID] = true
						got += rw.Cards
						st.seen[rw.GUID] = true
					}
					if rw.Amount > 0 {
						lo, ok := resRange[rw.GUID]
						if !ok || rw.Amount < lo[0] || rw.Amount > lo[1] {
							st.badRes++
						}
					}
				}
				if n := len(drawn); n > 0 {
					st.typesSum += n
					if n > st.typesMax {
						st.typesMax = n
					}
				}
				st.cards += got
				if got != want {
					st.mismatch++
				}
				if got == 0 && want > 0 {
					st.empty++
				}
			}
		}
	}

	leakTotal, unknownTotal, foreignTotal, mismatchTotal, badResTotal, emptyTotal, dupTotal := 0, 0, 0, 0, 0, 0, 0
	for _, idx := range idxKeys {
		st := stats[idx]
		missing := make([]string, 0)
		for guid := range st.reachable {
			if !st.seen[guid] {
				missing = append(missing, guid)
			}
		}
		sort.Strings(missing)
		avgTypes := 0.0
		if st.opens > 0 {
			avgTypes = float64(st.typesSum) / float64(st.opens)
		}
		say("   %2d  %7d  %8d/%-8d  %4d %5d %5d %4d %7d %7d %4d   %4.1f/%-3d  %d/%d",
			idx, st.opens, st.cards, st.want, st.leak, st.unknown, st.foreign, st.dup,
			st.mismatch, st.badRes, st.empty, avgTypes, st.typesMax, len(st.seen), len(st.reachable))
		if len(missing) > 0 {
			show, extra := missing, ""
			if len(show) > 5 {
				show = show[:5]
				extra = fmt.Sprintf(" 等 %d 张", len(missing))
			}
			label := make([]string, 0, len(show))
			for _, guid := range show {
				label = append(label, fmt.Sprintf("%s(r%d)", labelOf(guid), rarityOf[guid]))
			}
			say("        未出现：%s%s", strings.Join(label, ", "), extra)
		}
		leakTotal += st.leak
		unknownTotal += st.unknown
		foreignTotal += st.foreign
		mismatchTotal += st.mismatch
		badResTotal += st.badRes
		emptyTotal += st.empty
		dupTotal += st.dup
	}
	say("")

	// ---- 5. 结论 ----------------------------------------------------------
	say("[5] 结论")
	say("   越界卡=%d 未登记卡=%d 非本箱卡=%d 重复条目=%d 卡数不符=%d 资源越界=%d 空箱=%d",
		leakTotal, unknownTotal, foreignTotal, dupTotal, mismatchTotal, badResTotal, emptyTotal)
	if mismatchTotal > 0 {
		say("   ↑ 卡数不符 = 实际发卡数 != totalCards（box.go 候选为空时 remaining -= count 吞卡）")
	}

	report := b.String()
	t.Logf("\n%s", report)

	out := filepath.Join("..", "..", "..", ".dsh_verify", "box_audit_report.txt")
	if err := os.MkdirAll(filepath.Dir(out), 0o755); err == nil {
		_ = os.WriteFile(out, []byte(report), 0o644)
	}

	// 默认严格：发现越界/未登记/卡数不符即失败。只想看报告时设 BOX_AUDIT_STRICT=0。
	if os.Getenv("BOX_AUDIT_STRICT") != "0" && (leakTotal > 0 || unknownTotal > 0 || mismatchTotal > 0) {
		t.Errorf("审计未通过：越界=%d 未登记=%d 卡数不符=%d", leakTotal, unknownTotal, mismatchTotal)
	}
}
