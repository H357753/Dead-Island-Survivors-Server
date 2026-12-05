// 测试辅助：解包统一响应信封。
//
// 面板所有 /api/ 响应都是 {"ok":true,"data":…} / {"ok":false,"error":{…}}，
// 测试要断言业务字段时得先剥掉这层。集中在这里，免得每个测试各写一遍。
package panel

import (
	"encoding/json"
	"testing"
)

// decodeData 把响应体解包成 data 再反序列化到 v。
//
// 失败时直接把原始响应打出来：信封化之后，只看 "json: cannot unmarshal"
// 完全不知道后端到底回了什么，排查成本远高于多打一行。
func decodeData(t *testing.T, body []byte, v any) {
	t.Helper()
	var env struct {
		OK    bool            `json:"ok"`
		Data  json.RawMessage `json:"data"`
		Error *apiErr         `json:"error"`
	}
	if err := json.Unmarshal(body, &env); err != nil {
		t.Fatalf("响应不是合法 JSON：%v；原文 %s", err, body)
	}
	if !env.OK {
		reason := "未知错误"
		if env.Error != nil {
			reason = env.Error.Code + "：" + env.Error.Message
		}
		t.Fatalf("接口返回失败：%s；原文 %s", reason, body)
	}
	if len(env.Data) == 0 {
		t.Fatalf("响应没有 data 字段；原文 %s", body)
	}
	if err := json.Unmarshal(env.Data, v); err != nil {
		t.Fatalf("data 反序列化失败：%v；data %.400s", err, env.Data)
	}
}

// dataMap 把响应体解包成 map，用于「只看某个键」的断言。
func dataMap(t *testing.T, body []byte) map[string]any {
	t.Helper()
	var m map[string]any
	decodeData(t, body, &m)
	return m
}

// decodeWriteData 解包写操作的 data.data —— 写接口的响应是
//
//	{ok:true, data:{changed:…, backup:…, restart:…, data:<新快照>}}
//
// 外层 data 是写结果，内层 data 才是业务快照。测试拿快照时走这个。
func decodeWriteData(t *testing.T, body []byte, v any) {
	t.Helper()
	var res writeResult
	decodeData(t, body, &res)
	if res.Data == nil {
		t.Fatalf("写响应里没有内层 data（新快照）；原文 %s", body)
	}
	raw, err := json.Marshal(res.Data)
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(raw, v); err != nil {
		t.Fatalf("内层 data 反序列化失败：%v；data %.400s", err, raw)
	}
}
