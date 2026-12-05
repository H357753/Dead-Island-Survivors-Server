package game

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// 本文件覆盖每日重置（北京时间 08:00 换日）：
// 营业日边界、跨日清零、同日幂等、读路径不写盘、写操作自带重置。

// writeDailySave 写一个测试存档文件。
func writeDailySave(t *testing.T, dir, name string, v any) {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, name), b, 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestShopDayKeyBoundary(t *testing.T) {
	// 北京时间 08:00 = UTC 00:00；前一天 23:59:59Z 仍属上一个营业日。
	cases := []struct{ utc, want string }{
		{"2026-10-23T23:59:59Z", "2026-10-23"},
		{"2026-10-24T00:00:00Z", "2026-10-24"},
		{"2026-10-24T23:59:59Z", "2026-10-24"},
		{"2026-10-25T00:00:00Z", "2026-10-25"},
	}
	for _, c := range cases {
		ts, err := time.Parse(time.RFC3339, c.utc)
		if err != nil {
			t.Fatal(err)
		}
		if got := shopDayKey(ts); got != c.want {
			t.Errorf("shopDayKey(%s)=%s want %s", c.utc, got, c.want)
		}
	}
}

// TestDailyTickResetsBothStates 验证跨日时两条每日状态都会清零，
// 且不应该被重置的字段（累计击杀、上次开箱时间）保持不变。
func TestDailyTickResetsBothStates(t *testing.T) {
	dir := t.TempDir()
	writeDailySave(t, dir, "bonus_box.json", map[string]any{
		"openedDay": "2026-10-24", "openedToday": 3,
		"kills": 9, "lastOpened": 1700000000000,
	})
	writeDailySave(t, dir, "shop_daily.json", map[string]any{
		"day": "2026-10-24", "cards": map[string]any{"c1": 1}, "freeBoxes": map[string]any{"f1": 1},
	})

	fixed := time.Date(2026, 10, 25, 1, 0, 0, 0, time.UTC) // 北京 09:00
	g := MustNew("", dir).WithClock(func() time.Time { return fixed })
	g.DailyTick()

	bonus := g.bonusState()
	if got := str(bonus["openedDay"]); got != "2026-10-25" {
		t.Fatalf("openedDay=%q", got)
	}
	if got := num(bonus["openedToday"]); got != 0 {
		t.Fatalf("openedToday=%d want 0", got)
	}
	if got := num(bonus["kills"]); got != 9 {
		t.Fatalf("kills=%d want 9（跨日不应清击杀）", got)
	}
	if got := int64(num(bonus["lastOpened"])); got != 1700000000000 {
		t.Fatalf("lastOpened=%d want 保留", got)
	}

	daily := g.shopDaily()
	if got := str(daily["day"]); got != "2026-10-25" {
		t.Fatalf("day=%q", got)
	}
	if got := len(obj(daily["cards"])); got != 0 {
		t.Fatalf("cards=%d want 0", got)
	}
	if got := len(obj(daily["freeBoxes"])); got != 0 {
		t.Fatalf("freeBoxes=%d want 0", got)
	}
}

// TestDailyTickSameDayIsNoop 验证同一营业日内的第二次调用不做任何写盘。
// 用一个“不该被清掉”的哨兵值证明没有重新执行重置。
func TestDailyTickSameDayIsNoop(t *testing.T) {
	dir := t.TempDir()
	fixed := time.Date(2026, 10, 25, 1, 0, 0, 0, time.UTC)
	g := MustNew("", dir).WithClock(func() time.Time { return fixed })
	g.DailyTick()

	// 模拟同日内的其他写入，再次 tick 不应把它清掉。
	bonus := g.bonusState()
	bonus["openedToday"] = 2
	if err := g.writeSave("bonus_box.json", bonus); err != nil {
		t.Fatal(err)
	}
	g.DailyTick()
	if got := num(g.bonusState()["openedToday"]); got != 2 {
		t.Fatalf("openedToday=%d want 2（同日不应重置）", got)
	}
}

// TestProfileDoesNotWriteDailyState 锁定“读路径纯读”：
// 跨日后的第一次 Profile 不应改写存档，只有 DailyTick 才重置。
func TestProfileDoesNotWriteDailyState(t *testing.T) {
	root := "../../../server"
	if _, err := os.Stat(root); err != nil {
		t.Skip("workspace server data not available")
	}
	dir := t.TempDir()
	writeDailySave(t, dir, "bonus_box.json", map[string]any{
		"openedDay": "2026-10-24", "openedToday": 3, "kills": 1,
	})
	before, err := os.ReadFile(filepath.Join(dir, "bonus_box.json"))
	if err != nil {
		t.Fatal(err)
	}

	fixed := time.Date(2026, 10, 25, 1, 0, 0, 0, time.UTC)
	g := MustNew(root, dir).WithClock(func() time.Time { return fixed })

	prof := g.Profile()
	if got := num(obj(prof["bonusBoxState"])["numTimesOpened"]); got != 3 {
		t.Fatalf("Profile 读到的 numTimesOpened=%d want 3（未重置）", got)
	}
	after, err := os.ReadFile(filepath.Join(dir, "bonus_box.json"))
	if err != nil {
		t.Fatal(err)
	}
	if string(before) != string(after) {
		t.Fatal("Profile 不应改写 bonus_box.json")
	}

	g.DailyTick()
	prof = g.Profile()
	if got := num(obj(prof["bonusBoxState"])["numTimesOpened"]); got != 0 {
		t.Fatalf("DailyTick 后 numTimesOpened=%d want 0", got)
	}
}

// TestOpenBonusBoxSelfTicks 验证不经过 HTTP 直接开箱时，
// 也会先做每日重置（昨天已用满不应挡住今天）。
func TestOpenBonusBoxSelfTicks(t *testing.T) {
	root := "../../../server"
	if _, err := os.Stat(root); err != nil {
		t.Skip("workspace server data not available")
	}
	dir := t.TempDir()
	// 击杀必须攒满 BonusBoxMaxAmount（200）才允许开箱，见 OpenBonusBox。
	writeDailySave(t, dir, "bonus_box.json", map[string]any{
		"openedDay": "2026-10-24", "openedToday": 5, "kills": 200,
	})

	fixed := time.Date(2026, 10, 25, 1, 0, 0, 0, time.UTC)
	g := MustNew(root, dir).WithClock(func() time.Time { return fixed })

	resp := g.OpenBonusBox()
	if errCode := str(resp["error"]); errCode != "" {
		t.Fatalf("开箱失败: %s（每日重置未生效）", errCode)
	}
	bonus := g.bonusState()
	if got := str(bonus["openedDay"]); got != "2026-10-25" {
		t.Fatalf("openedDay=%q", got)
	}
	if got := num(bonus["openedToday"]); got != 1 {
		t.Fatalf("openedToday=%d want 1（重置后开一次只 +1）", got)
	}
	if got := num(bonus["kills"]); got != 0 {
		t.Fatalf("kills=%d want 0（开箱后清零）", got)
	}
}
