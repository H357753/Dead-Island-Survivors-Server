package game

import "di7d/server/internal/jsonx"

// 本文件只放 JSON 取值别名。
//
// 游戏数据与存档都是 map[string]any，业务代码里 num/str/obj/arr 出现数百次；
// 保留这四个短名，既避免改名噪音，又把实现收敛到 internal/jsonx（可单独测试）。
// 新代码建议直接调用 jsonx.Num / jsonx.Str / jsonx.Obj / jsonx.Arr。

// num 取整数；无法识别时返回 0（实现见 jsonx.Num）。
func num(v any) int { return jsonx.Num(v) }

// str 取字符串；非字符串返回空串（实现见 jsonx.Str）。
func str(v any) string { return jsonx.Str(v) }

// obj 取对象；非对象返回空 map（实现见 jsonx.Obj）。
func obj(v any) map[string]any { return jsonx.Obj(v) }

// arr 取数组；非数组返回 nil（实现见 jsonx.Arr）。
func arr(v any) []any { return jsonx.Arr(v) }
