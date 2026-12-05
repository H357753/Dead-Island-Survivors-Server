package game

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"di7d/server/internal/applog"
)

// 本文件验证“存档变化”会落到日志：文件名 + 字段级 diff（旧值 → 新值）。
// 进程被杀后靠它回答“哪一次把 values 改成了什么”。

// TestWriteSaveLogsDiff 首次写入显示 +新值，再次写入显示 旧值->新值。
func TestWriteSaveLogsDiff(t *testing.T) {
	root := "../../../server"
	if _, err := os.Stat(root); err != nil {
		t.Skip("workspace server data not available")
	}
	dir := t.TempDir()
	lg, err := applog.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	applog.SetGlobal(lg)
	defer applog.CloseGlobal()

	g := MustNew(root, t.TempDir())
	if err := g.SetName("Alice"); err != nil {
		t.Fatal(err)
	}
	if err := g.SetName("Bob"); err != nil {
		t.Fatal(err)
	}

	body := readSaveLog(t, dir)
	for _, want := range []string{"SAVE playername.json", "name: +Alice", "name: Alice->Bob"} {
		if !strings.Contains(body, want) {
			t.Fatalf("存档日志缺少 %q：\n%s", want, body)
		}
	}
}

// readSaveLog 读今天的服务端日志。
func readSaveLog(t *testing.T, dir string) string {
	t.Helper()
	name := "server-" + time.Now().Format("2006-01-02") + ".log"
	b, err := os.ReadFile(filepath.Join(dir, name))
	if err != nil {
		t.Fatalf("读日志失败: %v", err)
	}
	return string(b)
}
