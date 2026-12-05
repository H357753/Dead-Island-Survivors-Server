// 本文件负责“存档写了什么变化”的摘要：把两份 JSON 摊平成路径→值，比较后
// 生成一行可读的 diff。日志不追求完整还原，只回答“哪几个字段被改了”。
package applog

import (
	"encoding/json"
	"sort"
	"strconv"
	"strings"
)

const (
	diffMaxDepth = 6   // 嵌套深度上限（超过只记 {...}/[n]）
	diffMaxNodes = 400 // 单份 JSON 摊平后的节点上限，防止异常存档拖慢
	diffMaxArray = 8   // 数组最多展开几项（长度另记 .len）
)

// diffSummary 返回 "k: old->new; k2: +new" 形式的摘要；无变化返回空串。
func diffSummary(oldRaw, newRaw []byte, max int) string {
	oldFlat := flattenJSON(oldRaw)
	newFlat := flattenJSON(newRaw)
	if oldFlat == nil && newFlat == nil {
		return ""
	}
	added, removed, changed := 0, 0, 0
	parts := make([]string, 0, 8)
	keys := make([]string, 0, len(newFlat)+len(oldFlat))
	for k := range newFlat {
		keys = append(keys, k)
	}
	for k := range oldFlat {
		if _, ok := newFlat[k]; !ok {
			keys = append(keys, k)
		}
	}
	sort.Strings(keys)
	for _, k := range keys {
		ov, okOld := oldFlat[k]
		nv, okNew := newFlat[k]
		switch {
		case !okOld:
			added++
			parts = append(parts, k+": +"+shortValue(nv))
		case !okNew:
			// 数组整体变短时，被删掉的下标会连带产生十几个字段差；
			// 有 .len 就够了，这里跳过，避免一条日志被一个删除动作刷满。
			if isRemovedArrayElement(k, oldFlat, newFlat) {
				continue
			}
			removed++
			parts = append(parts, k+": -"+shortValue(ov))
		case ov != nv:
			changed++
			parts = append(parts, k+": "+shortValue(ov)+"->"+shortValue(nv))
		}
	}
	if len(parts) == 0 {
		return ""
	}
	if max > 0 && len(parts) > max {
		parts = append(parts[:max], "+"+strconv.Itoa(len(parts)-max)+" more")
	}
	return "diff=\"" + strings.Join(parts, "; ") + "\""
}

// isRemovedArrayElement 判断某个被删键是不是“数组变短”带来的元素字段：
// 例：raidHordes[2].id 在 raidHordes.len 3->2 时属于连带删除。
func isRemovedArrayElement(k string, oldFlat, newFlat map[string]string) bool {
	i := strings.IndexByte(k, '[')
	if i < 0 {
		return false
	}
	j := strings.IndexByte(k[i:], ']')
	if j < 0 {
		return false
	}
	idx, err := strconv.Atoi(k[i+1 : i+j])
	if err != nil {
		return false
	}
	arr := k[:i]
	newLen, errNew := strconv.Atoi(newFlat[arr+".len"])
	oldLen, errOld := strconv.Atoi(oldFlat[arr+".len"])
	if errNew != nil || errOld != nil {
		return false
	}
	return oldLen > newLen && idx >= newLen
}

// flattenJSON 把 JSON 摊平成 路径→值 文本；解析失败返回 nil。
func flattenJSON(raw []byte) map[string]string {
	if len(raw) == 0 {
		return map[string]string{}
	}
	var v any
	if err := json.Unmarshal(raw, &v); err != nil {
		return nil
	}
	out := make(map[string]string, 32)
	nodes := 0
	flattenValue("", v, 0, out, &nodes)
	return out
}

// flattenValue 递归摊平；路径形如 raidHordes[0].rewards[1].amount。
func flattenValue(path string, v any, depth int, out map[string]string, nodes *int) {
	if *nodes >= diffMaxNodes {
		return
	}
	*nodes = *nodes + 1
	if depth > diffMaxDepth {
		out[path] = "…"
		return
	}
	switch t := v.(type) {
	case map[string]any:
		if len(t) == 0 {
			out[path] = "{}"
			return
		}
		for k, child := range t {
			next := k
			if path != "" {
				next = path + "." + k
			}
			flattenValue(next, child, depth+1, out, nodes)
		}
	case []any:
		out[path+".len"] = strconv.Itoa(len(t))
		for i, child := range t {
			if i >= diffMaxArray {
				break
			}
			flattenValue(path+"["+strconv.Itoa(i)+"]", child, depth+1, out, nodes)
		}
	default:
		out[path] = valueString(v)
	}
}

// valueString 把标量格式化成稳定文本（整数不带小数点、浮点保留原样）。
func valueString(v any) string {
	switch t := v.(type) {
	case nil:
		return "null"
	case string:
		return t
	case bool:
		return strconv.FormatBool(t)
	case float64:
		if t == float64(int64(t)) && t < 1e15 && t > -1e15 {
			return strconv.FormatInt(int64(t), 10)
		}
		return strconv.FormatFloat(t, 'g', -1, 64)
	case json.Number:
		return t.String()
	default:
		return "?"
	}
}

// shortValue 压缩过长的字符串，并给含空白的值加引号。
func shortValue(s string) string {
	if len(s) > 60 {
		s = s[:60] + "…"
	}
	if strings.ContainsAny(s, " \"") {
		return strconv.Quote(s)
	}
	return s
}
