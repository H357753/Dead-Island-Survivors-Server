// 面板 HTTP 接口的统一响应契约。
//
// 背景：2026-11 之前每个 handler 各自拼 map 返回，同一种语义出现了六七种形状——
// 列表有 {items} / {items,hidden} / {current,islands} / {camps,workers} / 裸数组，
// 写操作有 {pid} / {ok:true} / {current} / {workers} / {restart:true} / 整份快照；
// 失败还有用 200 + {ok:false} 表达的。前端只能靠记路径分支去取数。
//
// 现在统一成两层：
//
//	成功：{"ok":true,  "data": <该接口的业务数据>}
//	失败：{"ok":false, "error": {"code": "...", "message": "中文提示"}}
//
// 几条硬约定：
//  1. 失败一律用非 2xx 状态码，不再用 200 表示失败。
//  2. `code` 是稳定的机器码（前端按它分支），`message` 是给人看的中文，可随时改。
//  3. 写操作成功时 data 里固定带 `changed`（本次真正改了什么）与 `backup`（备份路径）；
//     需要重启才生效的带 `restart:true`。
//  4. data 就是以前那些形状本身，业务字段名一个都没改——前端多解一层 envelope 而已。
package panel

import (
	"fmt"
	"net/http"
)

// 错误码。增删都要同步 docs/运维/控制面板.md §6，前端 core.js 按 code 分支。
const (
	codeBadRequest   = "BAD_REQUEST"   // 请求体解析失败、字段缺失或越界
	codeNotFound     = "NOT_FOUND"     // 路径里的对象不存在（岛、存档、箱子实例）
	codeConflict     = "CONFLICT"      // 当前状态不允许该操作（栏位满、工人占用）
	codeUnavailable  = "UNAVAILABLE"   // 依赖的数据表或游戏状态未加载
	codeInternal     = "INTERNAL"      // 未预期的服务端错误
	codeEngineFailed = "ENGINE_FAILED" // 服务端进程启停失败
)

// envelope 是所有接口的响应外形。
type envelope struct {
	OK    bool    `json:"ok"`
	Data  any     `json:"data,omitempty"`
	Error *apiErr `json:"error,omitempty"`
}

// apiErr 是失败时的错误对象。
type apiErr struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

// respondData 返回成功响应，业务数据放在 data 里。
//
// 传 nil 时 data 省略，前端拿到 undefined —— 需要「确实没有内容」与「操作成功无返回」
// 两种语义时，调用方应传一个显式的空对象/空切片，不要用 nil。
func respondData(w http.ResponseWriter, status int, data any) {
	writeJSON(w, status, envelope{OK: true, Data: data})
}

// respondErrCode 返回失败响应。status 必须是 4xx/5xx：
// 用 200 表示失败会让前端的 res.ok 判断失效，这正是本轮要消掉的旧毛病。
func respondErrCode(w http.ResponseWriter, status int, code string, format string, args ...any) {
	if status < 400 {
		// 调用方写错了状态码，宁可退化成 400 也不要在 200 上返回失败。
		status = http.StatusBadRequest
		if code == codeInternal {
			status = http.StatusInternalServerError
		}
	}
	writeJSON(w, status, envelope{OK: false, Error: &apiErr{Code: code, Message: fmt.Sprintf(format, args...)}})
}

// writeResult 是写操作成功的标准 data 形状。
//
// 用结构体而不是 map：字段名固定，前端不必猜哪次返回里有 backup、哪次没有。
type writeResult struct {
	Changed any    `json:"changed,omitempty"` // 本次真正改动的对象/数量，各接口自定
	Backup  string `json:"backup,omitempty"`  // 写入前的备份路径，便于回滚
	Restart bool   `json:"restart,omitempty"` // true 表示要重启服务端才生效
	// Data 给「写完之后顺手返回整份新快照」的接口用（银行业、宝箱、成就等）。
	Data any `json:"data,omitempty"`
}

// respondWrite 是写操作成功的快捷入口。
func respondWrite(w http.ResponseWriter, res writeResult) {
	respondData(w, http.StatusOK, res)
}
