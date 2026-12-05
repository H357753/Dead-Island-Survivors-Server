package jsonfile

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

// TestWriteReadRoundTrip 验证写入后可原样读回，且目录会自动创建。
func TestWriteReadRoundTrip(t *testing.T) {
	path := filepath.Join(t.TempDir(), "nested", "save.json")
	want := map[string]any{"survivors": 3, "name": "Tester"}
	if err := Write(path, want); err != nil {
		t.Fatal(err)
	}
	got := ReadMap(path)
	if got["survivors"] != float64(3) || got["name"] != "Tester" {
		t.Fatalf("读回内容不一致: %v", got)
	}
}

// TestWriteOverwritesAtomically 验证覆盖写：旧内容被完整替换，且不留下临时文件。
func TestWriteOverwritesAtomically(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "save.json")
	if err := Write(path, map[string]any{"a": 1}); err != nil {
		t.Fatal(err)
	}
	if err := Write(path, map[string]any{"b": 2}); err != nil {
		t.Fatal(err)
	}
	got := ReadMap(path)
	if _, ok := got["a"]; ok {
		t.Fatalf("旧字段仍在: %v", got)
	}
	if got["b"] != float64(2) {
		t.Fatalf("新字段缺失: %v", got)
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 || entries[0].Name() != "save.json" {
		t.Fatalf("临时文件未清理: %v", entries)
	}
}

// TestReadMissingOrBroken 验证缺文件/坏 JSON 都返回空 map，不 panic。
func TestReadMissingOrBroken(t *testing.T) {
	dir := t.TempDir()
	if got := ReadMap(filepath.Join(dir, "missing.json")); got == nil || len(got) != 0 {
		t.Fatalf("缺失文件应返回空 map: %v", got)
	}
	broken := filepath.Join(dir, "broken.json")
	if err := os.WriteFile(broken, []byte("{oops"), 0o644); err != nil {
		t.Fatal(err)
	}
	if got := ReadMap(broken); got == nil || len(got) != 0 {
		t.Fatalf("坏 JSON 应返回空 map: %v", got)
	}
}

// TestWriteRaw 验证字节直写（静态 JSON 片段）不改变内容。
func TestWriteRaw(t *testing.T) {
	path := filepath.Join(t.TempDir(), "flag.json")
	if err := WriteRaw(path, []byte(`{"finished":true}`)); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var m map[string]any
	if err := json.Unmarshal(b, &m); err != nil {
		t.Fatal(err)
	}
	if m["finished"] != true {
		t.Fatalf("内容不一致: %s", b)
	}
}

// TestWriteSliceRoot 验证根节点是数组时也能写入（如 upgrade 列表）。
func TestWriteSliceRoot(t *testing.T) {
	path := filepath.Join(t.TempDir(), "list.json")
	if err := Write(path, []any{map[string]any{"guid": "x"}}); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(b) != `[{"guid":"x"}]` {
		t.Fatalf("序列化结果异常: %s", b)
	}
}
