package game

import (
	"encoding/json"
	"os"
	"path/filepath"
	"sort"
	"testing"
	"time"
)

// 本文件是 S0 的“黄金样本”回归测试：用固定存档夹具调用 S 层入口，
// 把响应里的易变字段（时间戳/版本号）归一化后与 testdata/golden 对比。
//
// 后续每一步重构都必须保持这些输出不变；若确实要改契约，先改夹具再更新样本：
//
//	UPDATE_GOLDEN=1 go test ./internal/game/ -run Golden

const (
	// 夹具里的尸群使用 2030 年，保证相对"现在"永远是未来，不会触发结算。
	goldenDeparture = int64(1893456000000) // 2030-01-01T00:00:00Z
	goldenSpawn     = "cb7a2e3b-891f-431b-8c5a-2439700b6f54"
	goldenTarget    = "a1628036-07fa-480b-b3eb-e87eb1a432bf"
)

// goldenSaves 构造一套最小但覆盖主要读取路径的存档目录。
func goldenSaves(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	write := func(name string, v any) {
		t.Helper()
		b, err := json.Marshal(v)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, name), b, 0o644); err != nil {
			t.Fatal(err)
		}
	}

	write("playername.json", map[string]any{"name": "Tester"})
	write("current_island.json", map[string]any{"configId": Island1})
	write("friends.json", map[string]any{"ids": []any{"2002"}})
	write("workers.json", map[string]any{"count": 2})
	write("shop_bank.json", map[string]any{
		"gems":  40,
		"coins": 250,
		"items": map[string]any{
			HealthpackGUID: map[string]any{"amount": 3, "cards": 0, "level": 0},
		},
	})
	write("upgrades.json", map[string]any{
		BarricadeGUID: map[string]any{"level": 2, "spentCoins": 50},
	})
	write("achievements_state.json", map[string]any{})
	write("box_state.json", map[string]any{"h02done": true})
	write("hero_setup.json", map[string]any{
		"heroConfigId": HeroGUID, "weaponConfigId": WeaponGUID,
		"consumableConfigIds": []any{},
	})
	write("islands_progress.json", map[string]any{
		Island1: map[string]any{
			"survivors":     3,
			"metal":         120,
			"coins":         0,
			"raidSeq":       7,
			"sideMissions":  []any{},
			"sideCooldowns": []any{},
			"sideCleared":   []any{},
			"friendCamps":   []any{},
			"raidHordes": []any{
				map[string]any{
					"id": "horde-i1-raid-7", "kind": "loot", "targetKind": "other",
					"spawn": goldenSpawn, "target": goldenTarget,
					"missionConfigId": "1553e774599b4494ca5bad09475d5965",
					"hordeLevel":      1, "mutationType": 0, "hordeSeed": 4211,
					"departureAt": goldenDeparture,
					"arrivalAt":   goldenDeparture + 4*3600000,
					"rewards":     []any{},
				},
			},
		},
	})
	return dir
}

// goldenSortedKeys 里的数组按元素 JSON 排序后再比较：
// 这些列表由 map 遍历生成，顺序本身不稳定，也不属于接口契约。
var goldenSortedKeys = map[string]bool{
	"gachaBoxItems":  true,
	"inventoryItems": true,
	"campItems":      true,
	"achievements":   true,
	"changedItems":   true,
	"rewardItems":    true,
	"islandStates":   true,
	// 客户端自己按 TimeStamp 倒序排（IslandState.FilterAndMergeEvents），
	// 同毫秒事件的服务端顺序不属于契约，这里按元素排序后再比。
	"islandEvents":        true,
	"workers":             true,
	"countersAsList":      true,
	"consumableConfigIds": true,
}

// normalizeGolden 把易变字段替换成占位符，保证样本可比较。
func normalizeGolden(v any) any { return normalizeGoldenKey(v, "") }

func normalizeGoldenKey(v any, key string) any {
	switch x := v.(type) {
	case map[string]any:
		out := make(map[string]any, len(x))
		for k, val := range x {
			switch k {
			case "entityVersion", "playerProfileVersion":
				out[k] = "«version»"
				continue
			}
			out[k] = normalizeGoldenKey(val, k)
		}
		return out
	case []any:
		out := make([]any, len(x))
		for i, val := range x {
			out[i] = normalizeGoldenKey(val, "")
		}
		if goldenSortedKeys[key] {
			sort.SliceStable(out, func(i, j int) bool {
				bi, _ := json.Marshal(canonicalJSON(out[i]))
				bj, _ := json.Marshal(canonicalJSON(out[j]))
				return string(bi) < string(bj)
			})
		}
		return out
	case string:
		if looksLikeTimestamp(x) {
			return "«time»"
		}
		return x
	case float64:
		// 毫秒/秒级 epoch 一律归一化，避免时间推进导致样本失效。
		if x > 1e12 {
			return "«epoch-ms»"
		}
		if x > 1e9 {
			return "«epoch-s»"
		}
		return x
	default:
		return v
	}
}

// looksLikeTimestamp 判断字符串是不是 HTTP 日期。
func looksLikeTimestamp(s string) bool {
	if len(s) < 20 {
		return false
	}
	if len(s) >= 3 && s[len(s)-3:] == "GMT" {
		return true
	}
	// RFC3339: 2026-10-24T12:00:00Z
	return s[4] == '-' && s[7] == '-' && (s[10] == 'T' || s[10] == ' ')
}

// goldenCompare 读取/更新 golden 文件并比较。
func goldenCompare(t *testing.T, name string, got any) {
	t.Helper()
	norm := normalizeGolden(got)
	b, err := json.MarshalIndent(norm, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join("testdata", "golden", name+".json")
	if os.Getenv("UPDATE_GOLDEN") == "1" {
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, append(b, '\n'), 0o644); err != nil {
			t.Fatal(err)
		}
		return
	}
	want, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("缺少黄金样本 %s（先执行 UPDATE_GOLDEN=1 go test ./internal/game/ -run Golden）: %v", path, err)
	}
	var wantAny any
	if err := json.Unmarshal(want, &wantAny); err != nil {
		t.Fatalf("黄金样本不是合法 JSON: %v", err)
	}
	gotAny := any(nil)
	if err := json.Unmarshal(b, &gotAny); err != nil {
		t.Fatal(err)
	}
	if !deepEqualJSON(wantAny, gotAny) {
		pretty, _ := json.MarshalIndent(gotAny, "", "  ")
		t.Fatalf("%s 与黄金样本不一致\n--- got ---\n%s", name, pretty)
	}
}

// deepEqualJSON 比较 JSON 值；对象按键排序，数组按顺序。
func deepEqualJSON(a, b any) bool {
	ab, _ := json.Marshal(canonicalJSON(a))
	bb, _ := json.Marshal(canonicalJSON(b))
	return string(ab) == string(bb)
}

// canonicalJSON 递归排序对象键，便于稳定比较。
func canonicalJSON(v any) any {
	switch x := v.(type) {
	case map[string]any:
		keys := make([]string, 0, len(x))
		for k := range x {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		out := make(map[string]any, len(x))
		for _, k := range keys {
			out[k] = canonicalJSON(x[k])
		}
		return out
	case []any:
		out := make([]any, len(x))
		for i, val := range x {
			out[i] = canonicalJSON(val)
		}
		return out
	default:
		return v
	}
}

// TestGoldenProfile 固定玩家档案的输出结构。
func TestGoldenProfile(t *testing.T) {
	root := "../../../server"
	if _, err := os.Stat(root); err != nil {
		t.Skip("workspace server data not available")
	}
	g := MustNew(root, goldenSaves(t))
	// 每日重置由请求入口负责（Profile 现在是纯读），这里显式模拟一次入口。
	g.DailyTick()
	goldenCompare(t, "profile", g.Profile())
}

// goldenVariantSaves 构造三套补充夹具，覆盖单一夹具碰不到的分支：
// tutorial=空目录（全默认值）、rich=教程岛终局（宝箱/成就/银行/升级/已通关同时有值）、
// midgame=非教程岛（阶段营地等级、目标进度、多岛列表）。
func goldenVariantSaves(t *testing.T, kind string) string {
	t.Helper()
	dir := t.TempDir()
	write := func(name string, v any) {
		t.Helper()
		b, err := json.Marshal(v)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, name), b, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	const island2 = "88c1a83888ff9044cb35e481ae014b37"
	const tutorialBoxConfig = "ada0c85e89e59c34e807174089095248"
	switch kind {
	case "tutorial":
		// 空目录：玩家名、当前岛、存档全部走默认值。
	case "rich":
		write("playername.json", map[string]any{"name": "Rich"})
		write("current_island.json", map[string]any{"configId": TutorialIsland})
		write("island_state.json", map[string]any{"stage": 7})
		write("island_finished.json", map[string]any{"finished": true})
		write("box_state.json", map[string]any{
			"h02done": true, "h03done": true,
			"h04started": true, "h04startedAt": 1700000000000,
		})
		write("islands_progress.json", map[string]any{
			TutorialIsland: map[string]any{
				"survivors": 12, "metal": 40, "coins": 10,
				"raidHordes": []any{}, "sideMissions": []any{},
			},
		})
		write("shop_bank.json", map[string]any{
			"gems":  -5,
			"coins": 100,
			"items": map[string]any{
				HealthpackGUID:    map[string]any{"amount": 2, "cards": 1},
				tutorialBoxConfig: map[string]any{"amount": 1}, // 箱子配置不进背包
				BarricadeGUID:     map[string]any{"level": 3, "cards": 5},
			},
		})
		write("upgrades.json", map[string]any{
			BarricadeGUID: map[string]any{"level": 4, "spentCards": 2, "spentCoins": 30},
			TurretGUID:    map[string]any{"level": 2, "spentCoins": 10},
		})
		write("islands_finished.json", map[string]any{"finished": []any{Island1, Island1, ""}})
		write("camp_items.json", map[string]any{
			"layout1": []any{map[string]any{
				"itemId": "camp-item-1", "configId": BarricadeGUID, "level": 1,
				"boostLevel": 0, "campLayoutId": "layout1",
				"placement": map[string]any{"x": 1, "y": 2},
			}},
		})
		write("boxes.json", map[string]any{"instances": []any{
			map[string]any{"configId": tutorialBoxConfig, "itemId": "box-1", "level": 1, "startedAt": 1700000000000},
			map[string]any{"configId": tutorialBoxConfig, "itemId": "box-2", "level": 1, "startedAt": 1700000000000, "done": true},
		}})
		write("workers.json", map[string]any{"count": 3})
		write("friends.json", map[string]any{"ids": []any{"2002", ""}})
		write("shop_purchases.json", map[string]any{"bundle-guid": 2})
		write("hero_setup.json", map[string]any{
			"heroConfigId": HeroGUID, "weaponConfigId": WeaponGUID,
			"consumableConfigIds": []any{HealthpackGUID},
		})
		write("bonus_box.json", map[string]any{
			"openedDay": "2000-01-01", "openedToday": 3,
			"kills": 9, "lastOpened": 1700000000000,
		})
	case "midgame":
		write("playername.json", map[string]any{"name": "Mid"})
		write("current_island.json", map[string]any{"configId": Island1})
		write("islands_progress.json", map[string]any{
			Island1: map[string]any{"survivors": 5, "metal": 300, "coins": 20},
			island2: map[string]any{"survivors": 3, "metal": 50, "coins": 5},
		})
		write("shop_bank.json", map[string]any{"gems": 12})
	default:
		t.Fatalf("未知夹具 %q", kind)
	}
	return dir
}

// TestGoldenProfileVariants 用三套夹具分别锁定 Profile 的分支输出。
func TestGoldenProfileVariants(t *testing.T) {
	root := "../../../server"
	if _, err := os.Stat(root); err != nil {
		t.Skip("workspace server data not available")
	}
	for _, kind := range []string{"tutorial", "rich", "midgame"} {
		t.Run(kind, func(t *testing.T) {
			g := MustNew(root, goldenVariantSaves(t, kind))
			// 模拟请求入口的每日重置（Profile 本身只读）。
			g.DailyTick()
			goldenCompare(t, "profile_"+kind, g.Profile())
		})
	}
}

// TestGoldenIsland 固定岛屿世界状态的输出结构（含尸群当前路段）。
func TestGoldenIsland(t *testing.T) {
	root := "../../../server"
	if _, err := os.Stat(root); err != nil {
		t.Skip("workspace server data not available")
	}
	saves := goldenSaves(t)
	g := MustNew(root, saves)

	// 时间归一化之外的动态字段：entityVersion 已在 normalizeGolden 处理。
	goldenCompare(t, "island", g.IslandFor(Island1))

	// 输出必须可被再次读取（防止写坏存档）。
	if _, err := os.Stat(filepath.Join(saves, "islands_progress.json")); err != nil {
		t.Fatalf("存档文件丢失: %v", err)
	}
}

// goldenIslandSaves 构造一份"要素齐全"的岛屿存档：
// 已抵达的玩家营地尸群（type 10 事件 + location=营地）、在途尸群（当前路段 + 剩余路径）、
// 侧任务（带 scene）、好友营地（额外 location + camp + kickVote）、
// 袭击结算事件（PlayerCampRaidEvent）以及尸群掉落。
func goldenIslandSaves(t *testing.T) string {
	t.Helper()
	dir := goldenVariantSaves(t, "midgame")
	now := time.Now().UTC()
	write := func(name string, v any) {
		t.Helper()
		b, err := json.Marshal(v)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, name), b, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	const (
		camp       = "d416aa17-b8be-4187-bbb0-305a7d80b31d"
		friendCamp = "a1628036-07fa-480b-b3eb-e87eb1a432bf"
		spawn      = "cb7a2e3b-891f-431b-8c5a-2439700b6f54"
		sideLoc    = "c8af772c-fba8-4f7a-bca8-706208fe8054"
		mission    = "1553e774599b4494ca5bad09475d5965"
	)
	write("islands_progress.json", map[string]any{
		Island1: map[string]any{
			"survivors": 5, "metal": 300, "coins": 20, "raidSeq": 9,
			"raidHordes": []any{
				map[string]any{
					"id": "h-arrived", "kind": "survivor", "targetKind": "player",
					"spawn": spawn, "target": camp, "missionConfigId": mission,
					"hordeLevel": 2, "mutationType": 1, "hordeSeed": 11,
					"departureAt": now.Add(-4 * time.Hour).UnixMilli(),
					"arrivalAt":   now.Add(-1 * time.Hour).UnixMilli(),
					"rewards":     []any{map[string]any{"guid": GemsGUID, "amount": 3, "cards": 0}},
				},
				map[string]any{
					"id": "h-moving", "kind": "loot", "targetKind": "other",
					"spawn": spawn, "target": friendCamp, "missionConfigId": mission,
					"hordeLevel": 1, "mutationType": 0, "hordeSeed": 12,
					"departureAt": now.Add(-1 * time.Hour).UnixMilli(),
					"arrivalAt":   now.Add(7 * time.Hour).UnixMilli(),
					"rewards":     []any{},
				},
			},
			"sideMissions": []any{map[string]any{
				"slot": 1, "locationId": sideLoc,
				"missionGuid": "7c08195f632cf404daa1540e3ebc9107",
				"expiresAt":   now.Add(90 * time.Minute).UnixMilli(),
			}},
			"sideCooldowns": []any{}, "sideCleared": []any{},
			"friendCamps": []any{map[string]any{"locationId": friendCamp, "playerProfileId": "2002"}},
			"raidEvents": []any{map[string]any{
				"id": "evt-raid-1", "timeStamp": now.Add(-time.Hour).UnixMilli(),
				"locationId": camp, "hordeId": "h-arrived", "mutationType": 1, "survivors": 1,
			}},
		},
	})
	return dir
}

// TestGoldenIslandVariant 用要素齐全的存档锁定 IslandFor 的各分支输出。
func TestGoldenIslandVariant(t *testing.T) {
	root := "../../../server"
	if _, err := os.Stat(root); err != nil {
		t.Skip("workspace server data not available")
	}
	saves := goldenIslandSaves(t)
	g := MustNew(root, saves)
	goldenCompare(t, "island_rich", g.IslandFor(Island1))
}
