// Package jsonx 提供 JSON 反序列化后的“宽松取值”辅助函数。
//
// 游戏数据与存档统一用 map[string]any 承载（见重构方案 S7 之前的状态），
// 从 map 里取值时字段可能缺失、类型可能与预期不一致。这里的函数把这类
// 情况统一收敛为“零值”，避免每个调用点都写类型断言。
package jsonx

import "strconv"

// Num 把任意 JSON 数值转成 int：支持 float64（encoding/json 默认）、int、int64、
// 以及数字字符串；无法识别时返回 0。
func Num(v any) int {
	switch x := v.(type) {
	case float64:
		return int(x)
	case int:
		return x
	case int64:
		return int(x)
	case string:
		n, _ := strconv.Atoi(x)
		return n
	}
	return 0
}

// Str 取出字符串值；非字符串（含 nil）返回空串。
func Str(v any) string {
	s, _ := v.(string)
	return s
}

// Obj 取出 JSON 对象；非对象返回空 map（非 nil），便于链式取值不 panic。
func Obj(v any) map[string]any {
	if m, ok := v.(map[string]any); ok {
		return m
	}
	return map[string]any{}
}

// Arr 取出 JSON 数组；非数组返回 nil（调用方用 len()/range 都安全）。
func Arr(v any) []any {
	if a, ok := v.([]any); ok {
		return a
	}
	return nil
}
