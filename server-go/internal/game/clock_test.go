// 本文件验证“时间与随机数可注入”：冻结时钟后，倒计时类字段应完全由注入值决定，
// 不再受真实时间影响。这是 S9 的目的——让依赖时间的规则可以确定性测试。
package game

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

// TestInjectedClockDrivesHordeTiming 冻结时钟后新建尸群：
// departureAt 必须等于注入时间，arrivalAt 必须等于“出发 + 路数 × 单段时长”。
func TestInjectedClockDrivesHordeTiming(t *testing.T) {
	g, progress := raidTestStore(t, map[string]any{Island1: map[string]any{"survivors": 4}})
	fixed := time.Date(2030, 1, 2, 3, 0, 0, 0, time.UTC)
	g.WithClock(func() time.Time { return fixed })

	def := islandDef(t, g)
	p := obj(progress[Island1])
	h, ok := g.newRaidHorde(Island1, def, p, g.now(), "loot", "", false)
	if !ok {
		t.Fatal("newRaidHorde 未生成尸群（数据缺任务/出生点/路线）")
	}
	if h.DepartureAt != fixed.UnixMilli() {
		t.Fatalf("departureAt=%d want %d", h.DepartureAt, fixed.UnixMilli())
	}
	roadHours := g.config().RoadHours
	if roadHours <= 0 {
		roadHours = defaultRoadHours
	}
	route := g.roadPath(Island1, h.Spawn, h.Target)
	wantArrival := fixed.Add(time.Duration(len(route)*roadHours) * time.Hour).UnixMilli()
	if h.ArrivalAt != wantArrival {
		t.Fatalf("arrivalAt=%d want %d (%d 段 × %dh)", h.ArrivalAt, wantArrival, len(route), roadHours)
	}
	// 段长随尸群落档，后续改 roadHours 不会让在途尸群跳段。
	if h.LegMs != int64(roadHours)*3600000 {
		t.Fatalf("legMs=%d want %dh", h.LegMs, roadHours)
	}
}

// TestInjectedRandMakesHordeDeterministic：随机源固定后，同一输入产出同一股尸群
// （id 里的序号、种子、目标都稳定），便于对生成规则做断言。
func TestInjectedRandMakesHordeDeterministic(t *testing.T) {
	g, progress := raidTestStore(t, map[string]any{Island1: map[string]any{"survivors": 4}})
	fixed := time.Date(2030, 1, 2, 3, 0, 0, 0, time.UTC)
	g.WithClock(func() time.Time { return fixed })
	g.WithRand(func(n int) int { return 0 }, func() float64 { return 0 })

	def := islandDef(t, g)
	pick := func() Horde {
		p := obj(progress[Island1])
		p["raidSeq"] = 0
		h, ok := g.newRaidHorde(Island1, def, p, g.now(), "loot", "", false)
		if !ok {
			t.Fatal("newRaidHorde 未生成尸群")
		}
		return h
	}
	a, b := pick(), pick()
	if a.ID != b.ID || a.HordeSeed != b.HordeSeed || a.Target != b.Target || a.Spawn != b.Spawn {
		t.Fatalf("随机源固定后仍不确定：\n%+v\n%+v", a, b)
	}
}

// TestClockFallsBackToRealTime：不注入时 to 走真实时间，且为 UTC。
func TestClockFallsBackToRealTime(t *testing.T) {
	g := MustNew(t.TempDir(), t.TempDir())
	now := g.now()
	if now.IsZero() {
		t.Fatal("now() 返回零值")
	}
	if _, offset := now.Zone(); offset != 0 {
		t.Fatalf("now() 应为 UTC，实际 offset=%d", offset)
	}
	if d := time.Since(now); d < -time.Minute || d > time.Minute {
		t.Fatalf("now() 与真实时间偏差过大: %v", d)
	}
}

// TestDataCacheReturnsSameMap：第二次读取必须命中缓存（同一个对象），
// 且内容与首次一致。
func TestDataCacheReturnsSameMap(t *testing.T) {
	root := "../../../server"
	if _, err := os.Stat(filepath.Join(root, "islands.json")); err != nil {
		t.Skip("workspace server data not available")
	}
	g := MustNew(root, t.TempDir())
	first := g.data("islands.json")
	if len(first) == 0 {
		t.Fatal("islands.json 未读到内容")
	}
	second := g.data("islands.json")
	if &first == &second {
		t.Fatal("map 是按引用比较的类型，这里应比较底层对象")
	}
	if !sameMap(first, second) {
		t.Fatal("第二次读取未命中缓存（返回了新的 map）")
	}
}

// sameMap 判断两个 map 是否指向同一底层对象：改其中一个的键会反映到另一个。
func sameMap(a, b map[string]any) bool {
	if len(a) != len(b) {
		return false
	}
	probe := "\x00cache-probe"
	a[probe] = 1
	_, ok := b[probe]
	delete(a, probe)
	return ok
}

// BenchmarkDataRead 对比“每次读盘解析”与“命中缓存”的差距。
func BenchmarkDataRead(b *testing.B) {
	root := "../../../server"
	if _, err := os.Stat(filepath.Join(root, "islands.json")); err != nil {
		b.Skip("workspace server data not available")
	}
	g := MustNew(root, b.TempDir())

	b.Run("cached", func(b *testing.B) {
		for i := 0; i < b.N; i++ {
			_ = g.data("islands.json")
		}
	})
	b.Run("direct", func(b *testing.B) {
		for i := 0; i < b.N; i++ {
			_ = readMap(filepath.Join(root, "islands.json"))
		}
	})
}
