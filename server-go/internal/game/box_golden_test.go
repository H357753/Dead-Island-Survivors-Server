package game

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"testing"
)

// fixedRand 给出一组确定性随机源（xorshift），跨进程稳定。
//
// 抽卡结果依赖 randN/randF 的调用次数与顺序，用固定源 + 录制基线，
// 才能证明"重构没有改变概率走向"。
func fixedRand() (func(int) int, func() float64) {
	var state uint64 = 0x9E3779B97F4A7C15
	next := func() uint64 {
		state ^= state << 13
		state ^= state >> 7
		state ^= state << 17
		return state
	}
	intn := func(n int) int {
		if n <= 0 {
			return 0
		}
		return int(next() % uint64(n))
	}
	float := func() float64 { return float64(next()%1_000_003) / 1_000_003 }
	return intn, float
}

// TestBoxRewardsGolden 录制/比对全箱子抽卡结果。
//
// 生成基线：UPDATE_GOLDEN=1 go test ./internal/game -run TestBoxRewardsGolden
// 重构后重跑同一个测试，输出必须逐字节一致。
func TestBoxRewardsGolden(t *testing.T) {
	root := "../../../server"
	if _, err := os.Stat(filepath.Join(root, "box_data.json")); err != nil {
		t.Skip("workspace server data not available")
	}
	s := MustNew(root, t.TempDir())
	intn, float := fixedRand()
	s.WithRand(intn, float)

	ids := make([]string, 0, len(s.Data.Boxes.Boxes))
	for id := range s.Data.Boxes.Boxes {
		ids = append(ids, id)
	}
	sort.Strings(ids)

	got := map[string][]Reward{}
	for _, id := range ids {
		box := s.Data.Boxes.Boxes[id]
		n := len(box.Levels)
		levels := []int{0}
		if n > 1 {
			levels = append(levels, 1, n/2, n-1)
		}
		for _, lv := range levels {
			for _, island := range []int{0, 1, 5, 10} {
				key := fmt.Sprintf("%s|%d|%d", id, lv, island)
				got[key] = s.rollBoxRewards(id, lv, island)
			}
		}
	}

	path := filepath.Join("testdata", "box_rewards.golden.json")
	if os.Getenv("UPDATE_GOLDEN") == "1" {
		if err := os.MkdirAll("testdata", 0o755); err != nil {
			t.Fatal(err)
		}
		b, err := json.MarshalIndent(got, "", " ")
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, append(b, '\n'), 0o644); err != nil {
			t.Fatal(err)
		}
		t.Logf("已录制 %d 条抽卡基线", len(got))
		return
	}

	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("缺少基线文件（先跑 UPDATE_GOLDEN=1）：%v", err)
	}
	var want map[string][]Reward
	if err := json.Unmarshal(raw, &want); err != nil {
		t.Fatal(err)
	}
	if len(want) != len(got) {
		t.Fatalf("用例数 %d，基线 %d", len(got), len(want))
	}
	keys := make([]string, 0, len(got))
	for k := range got {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		if !reflect.DeepEqual(got[k], want[k]) {
			t.Fatalf("%s 抽卡结果变化：\n got=%v\nwant=%v", k, got[k], want[k])
		}
	}
}
