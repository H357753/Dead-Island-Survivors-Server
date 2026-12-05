package game

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strconv"
	"testing"
)

// boxPickStore 造一个只够喂抽取逻辑的 Store：岛屿定义表 + 箱子表 + 临时存档目录。
//
// 不用 raidTestStore：那个夹具面向"完整存档"，这里只需要 islands.json 的 rewards
// 与 box_data 的箱子集合，夹具越小越容易看清测的是什么。
func boxPickStore(t *testing.T, disabled map[string][]int) (*Store, string) {
	t.Helper()
	root := t.TempDir()
	dataDir := filepath.Join(root, "server")
	savesDir := filepath.Join(root, "saves")
	if err := os.MkdirAll(dataDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(savesDir, 0o755); err != nil {
		t.Fatal(err)
	}

	// 两个箱子 + 一个货币，够覆盖"箱子 vs 非箱子"与"多箱子"两种分支。
	boxes := `{"boxes":{
      "box-a":{"name":"GachaBox_A","openType":0,"hoursToOpen":1,"slots":1,"levels":[{"totalCards":1}]},
      "box-b":{"name":"GachaBox_B","openType":0,"hoursToOpen":1,"slots":1,"levels":[{"totalCards":1}]},
      "box-c":{"name":"GachaBox_C","openType":0,"hoursToOpen":1,"slots":1,"levels":[{"totalCards":1}]}
    }}`
	if err := os.WriteFile(filepath.Join(dataDir, "box_data.json"), []byte(boxes), 0o644); err != nil {
		t.Fatal(err)
	}

	if disabled != nil {
		body := `{"disabled":{`
		first := true
		for guid, islands := range disabled {
			if !first {
				body += ","
			}
			first = false
			body += `"` + guid + `":[`
			for i, idx := range islands {
				if i > 0 {
					body += ","
				}
				body += strconv.Itoa(idx)
			}
			body += `]`
		}
		body += `}}`
		if err := os.WriteFile(filepath.Join(dataDir, "box_island_enabled.json"), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	g := MustNew(dataDir, savesDir)
	if g.Data.Boxes == nil {
		t.Fatal("箱子表未加载")
	}
	return g, dataDir
}

// islandDefWithRewards 拼一座岛的最小定义：只需要 index 与 rewards 两处。
func islandDefWithRewards(index int, campRows string) map[string]any {
	return map[string]any{
		"index": index,
		"rewards": map[string]any{
			"CampMission": mustJSONArr(campRows),
		},
	}
}

// mustJSONArr 把 JSON 文本解析成 []any（测试里拼奖励行用）。
func mustJSONArr(s string) []any {
	var out []any
	if err := json.Unmarshal([]byte(s), &out); err != nil {
		panic(err)
	}
	return out
}

// 单个箱子必须必得：方案要求「一个箱子被拖到栏位则不显示概率」。
func TestMissionRewardsSingleBoxAlwaysGranted(t *testing.T) {
	g, _ := boxPickStore(t, nil)
	def := islandDefWithRewards(2, `[
      {"guid":"box-a","easy":1,"medium":0,"hard":0,"boss":0,"chance":0},
      {"guid":"0404921f06bb1ca46a90555443fcbb91","easy":100,"medium":0,"hard":0,"boss":0}
    ]`)
	for i := 0; i < 50; i++ {
		got := g.campMissionRewards(def, 0)
		if !hasGUID(got, "box-a") {
			t.Fatalf("第 %d 次没发单箱子：%+v", i+1, got)
		}
		// 非箱子奖励照发，不受抽签影响。
		if !hasGUID(got, "0404921f06bb1ca46a90555443fcbb91") {
			t.Fatalf("第 %d 次漏发货币：%+v", i+1, got)
		}
	}
}

// 多个箱子：每次只发一个（多选一），不会同时发两个。
func TestMissionRewardsMultipleBoxesPicksExactlyOne(t *testing.T) {
	g, _ := boxPickStore(t, nil)
	def := islandDefWithRewards(2, `[
      {"guid":"box-a","easy":1,"medium":0,"hard":0,"boss":0,"chance":50},
      {"guid":"box-b","easy":1,"medium":0,"hard":0,"boss":0,"chance":50}
    ]`)
	for i := 0; i < 100; i++ {
		got := g.campMissionRewards(def, 0)
		n := 0
		if hasGUID(got, "box-a") {
			n++
		}
		if hasGUID(got, "box-b") {
			n++
		}
		if n != 1 {
			t.Fatalf("第 %d 次发出了 %d 个箱子（应为 1）：%+v", i+1, n, got)
		}
	}
}

// 概率分布要跟权重走：A 90% / B 10%，抽 2000 次 A 应占绝大多数。
func TestMissionRewardsHonorsChanceWeights(t *testing.T) {
	g, _ := boxPickStore(t, nil)
	def := islandDefWithRewards(2, `[
      {"guid":"box-a","easy":1,"medium":0,"hard":0,"boss":0,"chance":90},
      {"guid":"box-b","easy":1,"medium":0,"hard":0,"boss":0,"chance":10}
    ]`)
	const rounds = 2000
	a := 0
	for i := 0; i < rounds; i++ {
		if hasGUID(g.campMissionRewards(def, 0), "box-a") {
			a++
		}
	}
	ratio := float64(a) / rounds
	// 90% 的期望，容忍 6 个百分点：2000 次的二项波动远小于此。
	if ratio < 0.84 || ratio > 0.96 {
		t.Fatalf("A 的命中率 %.3f 偏离 0.90 太多", ratio)
	}
}

// 未配概率的多个箱子退化成等概率，且一定抽一个（不会什么都不掉）。
func TestMissionRewardsUnconfiguredBoxesAreEven(t *testing.T) {
	g, _ := boxPickStore(t, nil)
	def := islandDefWithRewards(2, `[
      {"guid":"box-a","easy":1,"medium":0,"hard":0,"boss":0},
      {"guid":"box-b","easy":1,"medium":0,"hard":0,"boss":0}
    ]`)
	seen := map[string]int{}
	for i := 0; i < 400; i++ {
		got := g.campMissionRewards(def, 0)
		if len(got) != 1 {
			t.Fatalf("第 %d 次应恰好 1 条奖励，实际 %+v", i+1, got)
		}
		seen[got[0].GUID]++
	}
	if seen["box-a"] == 0 || seen["box-b"] == 0 {
		t.Fatalf("等概率抽签应两个箱子都出现过：%+v", seen)
	}
}

// 合计不足 100 时允许"这一档不掉箱子"：掷点落在空隙里就不发。
func TestMissionRewardsChanceUnder100MayDropNothing(t *testing.T) {
	g, _ := boxPickStore(t, nil)
	// A 只占 1%：1000 次里应有相当比例一次箱子都不掉。
	def := islandDefWithRewards(2, `[
      {"guid":"box-a","easy":1,"medium":0,"hard":0,"boss":0,"chance":1},
      {"guid":"box-b","easy":1,"medium":0,"hard":0,"boss":0,"chance":1}
    ]`)
	empty := 0
	for i := 0; i < 1000; i++ {
		if len(g.campMissionRewards(def, 0)) == 0 {
			empty++
		}
	}
	if empty < 900 {
		t.Fatalf("合计 2%% 时不该只有这么点空档，实际空 %d/1000", empty)
	}
}

// 本岛禁用的箱子永远不被抽中，且配置还在（不报错、不影响别的箱子）。
func TestMissionRewardsSkipsDisabledBox(t *testing.T) {
	g, _ := boxPickStore(t, map[string][]int{"box-b": {2}})
	def := islandDefWithRewards(2, `[
      {"guid":"box-a","easy":1,"medium":0,"hard":0,"boss":0,"chance":10},
      {"guid":"box-b","easy":1,"medium":0,"hard":0,"boss":0,"chance":90}
    ]`)
	for i := 0; i < 300; i++ {
		got := g.campMissionRewards(def, 0)
		if hasGUID(got, "box-b") {
			t.Fatalf("第 %d 次抽中了本岛禁用的箱子：%+v", i+1, got)
		}
		// A 只剩它自己参与，必然每次都发。
		if !hasGUID(got, "box-a") {
			t.Fatalf("第 %d 次没有发唯一可用的箱子：%+v", i+1, got)
		}
	}
}

// 禁用只对指定岛生效：同一份数据在别的岛照常参与抽签。
func TestMissionRewardsDisableIsPerIsland(t *testing.T) {
	g, _ := boxPickStore(t, map[string][]int{"box-b": {2}})
	// 岛序 5 没有禁用记录，两个箱子都应有机会出现。
	def := islandDefWithRewards(5, `[
      {"guid":"box-a","easy":1,"medium":0,"hard":0,"boss":0,"chance":50},
      {"guid":"box-b","easy":1,"medium":0,"hard":0,"boss":0,"chance":50}
    ]`)
	seenB := false
	for i := 0; i < 400; i++ {
		if hasGUID(g.campMissionRewards(def, 0), "box-b") {
			seenB = true
			break
		}
	}
	if !seenB {
		t.Fatal("岛序 5 未禁用 box-b，它应当被抽中过")
	}
}

// hasGUID 判断奖励列表里是否含某个 guid。
func hasGUID(list []Reward, guid string) bool {
	for _, r := range list {
		if r.GUID == guid {
			return true
		}
	}
	return false
}
