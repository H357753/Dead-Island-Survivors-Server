package applog

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// 本文件验证日志落盘：格式、跨天切分、清理与 diff 摘要。
// 进程被杀后要靠这些行定位“哪个请求改了什么”，格式不能悄悄变。

// TestLoggerWritesTaggedLines 三类记录都带时间戳与标签。
func TestLoggerWritesTaggedLines(t *testing.T) {
	dir := t.TempDir()
	l, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	fixed := time.Date(2026, 10, 25, 13, 45, 12, 345e6, time.FixedZone("CST", 8*3600))
	l.SetClock(func() time.Time { return fixed })
	SetGlobal(l)
	defer SetGlobal(nil)

	Event("raid.settle", "horde", "horde-i1-raid-34", "survivors", "4->3")
	RequestStart("POST", "/api/v1/di7d-revival-v1/attackHorde/x/win/v3", `{"killedZombies":37}`)
	RequestDone("POST", "/api/v1/di7d-revival-v1/attackHorde/x/win/v3", 200, 12*time.Millisecond, 843, "")
	Save("islands_progress.json", []byte(`{"survivors":4}`), []byte(`{"survivors":3}`))

	body := readLog(t, dir, "server-2026-10-25.log")
	for _, want := range []string{
		"2026-10-25T13:45:12.345+08:00 EVT raid.settle horde=horde-i1-raid-34 survivors=4->3",
		"REQ POST /api/v1/di7d-revival-v1/attackHorde/x/win/v3",
		"RES POST /api/v1/di7d-revival-v1/attackHorde/x/win/v3 200 12ms 843B",
		`body="{\"killedZombies\":37}"`,
		"SAVE islands_progress.json 15B",
		"survivors: 4->3",
	} {
		if !strings.Contains(body, want) {
			t.Fatalf("日志缺少 %q：\n%s", want, body)
		}
	}
}

// TestLoggerRotatesByDay 跨天换文件，不把两天混在一起。
func TestLoggerRotatesByDay(t *testing.T) {
	dir := t.TempDir()
	l, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	day1 := time.Date(2026, 10, 24, 23, 59, 0, 0, time.Local)
	l.SetClock(func() time.Time { return day1 })
	SetGlobal(l)
	defer SetGlobal(nil)
	Event("test.day1")

	day2 := day1.Add(2 * time.Minute)
	l.SetClock(func() time.Time { return day2 })
	Event("test.day2")

	if s := readLog(t, dir, "server-2026-10-24.log"); !strings.Contains(s, "test.day1") {
		t.Fatalf("24 日日志缺少内容：%s", s)
	}
	if s := readLog(t, dir, "server-2026-10-25.log"); !strings.Contains(s, "test.day2") {
		t.Fatalf("25 日日志缺少内容：%s", s)
	}
}

// TestLoggerCleansOldFiles 超过保留期的日志在启动时删除，近期的不动。
func TestLoggerCleansOldFiles(t *testing.T) {
	dir := t.TempDir()
	old := filepath.Join(dir, "server-2020-01-01.log")
	recent := filepath.Join(dir, "server-"+time.Now().AddDate(0, 0, -1).Format("2006-01-02")+".log")
	for _, p := range []string{old, recent} {
		if err := os.WriteFile(p, []byte("x\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	l, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	if _, err := os.Stat(old); !os.IsNotExist(err) {
		t.Fatal("过期日志没有被清理")
	}
	if _, err := os.Stat(recent); err != nil {
		t.Fatalf("保留期内的日志被误删: %v", err)
	}
}

// TestDiffSummary 存档 diff 只列变化字段，数组看长度与元素。
func TestDiffSummary(t *testing.T) {
	old := []byte(`{"survivors":4,"metal":3500,"raidHordes":[{"id":"a","kind":"loot"}],"nested":{"x":1}}`)
	new := []byte(`{"survivors":3,"metal":3500,"raidHordes":[],"nested":{"x":1},"flag":true}`)
	got := diffSummary(old, new, 12)
	for _, want := range []string{"survivors: 4->3", "raidHordes.len: 1->0", "flag: +true"} {
		if !strings.Contains(got, want) {
			t.Fatalf("diff 缺少 %q：%s", want, got)
		}
	}
	if strings.Contains(got, "raidHordes[0]") { // 数组变短：只记 .len，不逐字段列被删元素
		t.Fatalf("数组删除不该展开元素字段：%s", got)
	}
	if strings.Contains(got, "metal") || strings.Contains(got, "nested") {
		t.Fatalf("未变化的字段不应出现：%s", got)
	}
	if diffSummary(old, old, 12) != "" {
		t.Fatal("内容相同时 diff 应为空")
	}
}

// TestDiffSummaryCaps 变化过多时截断并标注剩余条数。
func TestDiffSummaryCaps(t *testing.T) {
	old := []byte(`{"x":0}`)
	new := []byte(`{"a":1,"b":2,"c":3,"d":4}`)
	got := diffSummary(old, new, 2)
	if !strings.Contains(got, "+3 more") {
		t.Fatalf("截断标记缺失：%s", got)
	}
}

// readLog 读日志文件内容（不存在则返回空串）。
func readLog(t *testing.T, dir, name string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(dir, name))
	if err != nil {
		t.Fatalf("读日志 %s 失败: %v", name, err)
	}
	return string(b)
}
