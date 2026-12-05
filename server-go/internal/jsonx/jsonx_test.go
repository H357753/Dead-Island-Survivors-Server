package jsonx

import (
	"encoding/json"
	"testing"
)

// TestNum 覆盖 JSON 反序列化后可能出现的全部数值形态。
func TestNum(t *testing.T) {
	cases := []struct {
		in   any
		want int
	}{
		{float64(7), 7},
		{float64(7.9), 7},
		{int(3), 3},
		{int64(9), 9},
		{"12", 12},
		{"not-a-number", 0},
		{nil, 0},
		{true, 0},
		{map[string]any{}, 0},
	}
	for _, c := range cases {
		if got := Num(c.in); got != c.want {
			t.Fatalf("Num(%#v)=%d want %d", c.in, got, c.want)
		}
	}
}

// TestStr 覆盖字符串与非字符串输入。
func TestStr(t *testing.T) {
	if got := Str("abc"); got != "abc" {
		t.Fatalf("Str=%q", got)
	}
	for _, in := range []any{nil, 1, float64(2), []any{}} {
		if got := Str(in); got != "" {
			t.Fatalf("Str(%#v)=%q want empty", in, got)
		}
	}
}

// TestObj 保证非对象输入返回空 map 而不是 nil，便于链式访问。
func TestObj(t *testing.T) {
	in := map[string]any{"a": 1}
	if got := Obj(in); got["a"] != 1 {
		t.Fatalf("Obj=%v", got)
	}
	for _, v := range []any{nil, "x", 3, []any{}} {
		got := Obj(v)
		if got == nil || len(got) != 0 {
			t.Fatalf("Obj(%#v)=%v want empty non-nil map", v, got)
		}
	}
}

// TestArr 保证非数组输入返回 nil。
func TestArr(t *testing.T) {
	if got := Arr([]any{1, 2}); len(got) != 2 {
		t.Fatalf("Arr=%v", got)
	}
	for _, v := range []any{nil, "x", 1, map[string]any{}} {
		if got := Arr(v); got != nil {
			t.Fatalf("Arr(%#v)=%v want nil", v, got)
		}
	}
}

// TestRoundTrip 用真实 JSON 反序列化结果验证取值函数（JSON 数字都是 float64）。
func TestRoundTrip(t *testing.T) {
	var m map[string]any
	if err := json.Unmarshal([]byte(`{"level":3,"name":"Tester","items":[{"amount":2}]}`), &m); err != nil {
		t.Fatal(err)
	}
	if Num(m["level"]) != 3 || Str(m["name"]) != "Tester" {
		t.Fatalf("unexpected: %v", m)
	}
	items := Arr(m["items"])
	if len(items) != 1 || Num(Obj(items[0])["amount"]) != 2 {
		t.Fatalf("unexpected items: %v", items)
	}
}
