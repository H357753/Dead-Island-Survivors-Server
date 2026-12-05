package gamedata

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

// 测试用真实数据表：路径相对包目录，找不到就跳过（CI 里可能没有 server/）。
func realDir(t *testing.T) string {
	t.Helper()
	dir := filepath.Join("..", "..", "..", "server")
	if _, err := os.Stat(filepath.Join(dir, FileIslands)); err != nil {
		t.Skip("没有 server/ 数据目录，跳过")
	}
	return dir
}

// struct 少定义一个字段，这里会立刻暴露：重新序列化后与原始 JSON 做语义比较。
//
// null 与零值（""/0/false/缺键）视为等价——服务端取值函数 str()/num()
// 本来就把它们当同一个意思，没必要为此把每个字段都做成指针。
func TestTablesCoverAllFields(t *testing.T) {
	dir := realDir(t)
	d, err := Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		file string
		v    any
	}{
		{FileIslands, d.Islands},
		{FileConfig, d.Config},
		{FileRoads, d.Roads},
		{FileShop, d.Shop},
		{FileBoxes, d.Boxes},
		{FileCards, d.Cards},
		{FileUpgrades, d.Upgrades},
		{FileTraps, d.Traps},
		{FileConsumables, d.Consumables},
		{FileHordeTemplates, d.Hordes},
		{FileAchievements, d.Achievements},
	}
	for _, c := range cases {
		orig := readAny(t, filepath.Join(dir, c.file))
		round := toAny(t, c.v)
		if diff := diffJSON("", orig, round); diff != "" {
			t.Errorf("%s 往返后不一致：%s", c.file, diff)
		}
	}
}

func readAny(t *testing.T, path string) any {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var v any
	if err := json.Unmarshal(b, &v); err != nil {
		t.Fatal(err)
	}
	return v
}

func toAny(t *testing.T, v any) any {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	var out any
	if err := json.Unmarshal(b, &out); err != nil {
		t.Fatal(err)
	}
	return out
}

// diffJSON 返回第一处实质差异；零值与 null 之间不算差异。
func diffJSON(path string, a, b any) string {
	if isZeroish(a) && isZeroish(b) {
		return ""
	}
	switch av := a.(type) {
	case map[string]any:
		bv, ok := b.(map[string]any)
		if !ok {
			return fmt.Sprintf("%s: 类型 %T != %T", path, a, b)
		}
		for k, v := range av {
			if _, exists := bv[k]; !exists && isZeroish(v) {
				continue
			}
			if d := diffJSON(join(path, k), v, bv[k]); d != "" {
				return d
			}
		}
		for k, v := range bv {
			if _, exists := av[k]; !exists && !isZeroish(v) {
				return fmt.Sprintf("%s: 多出键 %s=%v", path, k, v)
			}
		}
		return ""
	case []any:
		bv, ok := b.([]any)
		if !ok {
			return fmt.Sprintf("%s: 类型 %T != %T", path, a, b)
		}
		if len(av) != len(bv) {
			return fmt.Sprintf("%s: 长度 %d != %d", path, len(av), len(bv))
		}
		for i := range av {
			if d := diffJSON(fmt.Sprintf("%s[%d]", path, i), av[i], bv[i]); d != "" {
				return d
			}
		}
		return ""
	default:
		if !reflect.DeepEqual(a, b) {
			return fmt.Sprintf("%s: %v != %v", path, a, b)
		}
		return ""
	}
}

func join(path, key string) string {
	if path == "" {
		return key
	}
	return path + "." + key
}

func isZeroish(v any) bool {
	switch t := v.(type) {
	case nil:
		return true
	case string:
		return t == ""
	case float64:
		return t == 0
	case bool:
		return !t
	case []any:
		return len(t) == 0
	case map[string]any:
		return len(t) == 0
	}
	return false
}

// Update 只改目标路径，其余字段必须原样保留。
func TestUpdateKeepsOtherFields(t *testing.T) {
	dir := t.TempDir()
	src := realDir(t)
	srcFile := filepath.Join(src, FileConfig)
	raw, err := os.ReadFile(srcFile)
	if err != nil {
		t.Fatal(err)
	}
	dst := filepath.Join(dir, FileConfig)
	if err := os.WriteFile(dst, raw, 0o644); err != nil {
		t.Fatal(err)
	}

	if err := Update(dir, FileConfig, []string{"roadHours"}, 7); err != nil {
		t.Fatal(err)
	}
	before, err := readRawObject(srcFile)
	if err != nil {
		t.Fatal(err)
	}
	after, err := readRawObject(dst)
	if err != nil {
		t.Fatal(err)
	}
	if got := after["roadHours"]; got != float64(7) {
		t.Fatalf("roadHours = %v，期望 7", got)
	}
	if notes, ok := after["_说明"].([]any); !ok || len(notes) == 0 {
		t.Fatal("_说明 字段被写丢了")
	}
	for _, key := range []string{"raidHours", "eventLogLimit", "hordeSpeedMultipliers"} {
		if !reflect.DeepEqual(after[key], before[key]) {
			t.Fatalf("%s 被误改：%v != %v", key, after[key], before[key])
		}
	}
}

// Update 必须保留源文件的换行符：这些表由 Windows 侧的生成器写出，
// 统一成 LF 会让每次改一个值都变成整文件 diff，看不出真正改了什么。
func TestUpdateKeepsLineEnding(t *testing.T) {
	base := map[string]any{"roadHours": 4, "_说明": []any{"源文件说明"}}
	body, err := json.MarshalIndent(base, "", " ")
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name string
		eol  string
	}{
		{"crlf", "\r\n"},
		{"lf", "\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			file := filepath.Join(dir, "cfg.json")
			content := strings.ReplaceAll(string(body), "\n", tc.eol) + tc.eol
			if err := os.WriteFile(file, []byte(content), 0o644); err != nil {
				t.Fatal(err)
			}

			if err := Update(dir, "cfg.json", []string{"roadHours"}, 9); err != nil {
				t.Fatal(err)
			}
			out, err := os.ReadFile(file)
			if err != nil {
				t.Fatal(err)
			}

			if tc.eol == "\r\n" {
				if !bytes.Contains(out, []byte("\r\n")) {
					t.Fatal("CRLF 源文件被写成了 LF")
				}
				if bytes.Contains(bytes.ReplaceAll(out, []byte("\r\n"), nil), []byte("\n")) {
					t.Fatal("写回后混入了裸 LF")
				}
			} else if bytes.Contains(out, []byte("\r")) {
				t.Fatal("LF 源文件被写成了 CRLF")
			}

			var got map[string]any
			if err := json.Unmarshal(out, &got); err != nil {
				t.Fatalf("写回的不是合法 JSON: %v", err)
			}
			if got["roadHours"] != float64(9) {
				t.Fatalf("roadHours = %v，期望 9", got["roadHours"])
			}
			if notes, ok := got["_说明"].([]any); !ok || len(notes) != 1 {
				t.Fatal("_说明 字段被写丢了")
			}
		})
	}
}
