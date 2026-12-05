// 面板接口契约测试：锁住「所有 /api/ 响应都走统一信封」这条约定。
//
// 起因：2026-11 之前各 handler 各拼各的，同一种语义出现六七种形状，
// 失败还有用 200 + {ok:false} 表达的。这个测试对每个已注册路由发一次请求，
// 断言响应外形符合契约——以后新增接口忘了用 respondData，这里立刻红。
package panel

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"di7d/server/internal/game"
)

// envelopeOf 把响应体解析回 envelope，用来断言外形。
func envelopeOf(t *testing.T, body []byte) envelope {
	t.Helper()
	var env envelope
	if err := json.Unmarshal(body, &env); err != nil {
		t.Fatalf("响应不是合法 JSON：%v；原文 %.200s", err, body)
	}
	return env
}

// envelopeFixture 造一个最小的项目根：够让各接口跑通或跑出可预期的错误。
//
// 关键点：面板的写入类接口在 s.Game == nil 时一律先返回 503，
// 那样就测不到「参数校验失败该用哪个状态码」。所以这里显式用 game.MustNew
// 装配一个带数据表的 Store——MustNew 走宽松加载，缺表留空但不报错。
func envelopeFixture(t *testing.T) *Server {
	t.Helper()
	root := t.TempDir()
	write := func(rel, body string) {
		p := filepath.Join(root, rel)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	// 面板读的只读表：islands.json 里放一座岛，让岛屿/任务/奖励接口能定位到目标。
	write("server/islands.json", `{"island-1":{
		"name":"Island_1","index":1,"goalType":0,
		"rewards":{"CampMission":[],"SideMission":[],"EventMission":[]}}}`)
	write("server/islands_config.json", `{}`)
	write("server/achievements_data.json", `{"achievements":[]}`)
	write("server/box_data.json", `{"boxes":[]}`)
	write("server/shop_data.json", `{"products":[],"bundles":[]}`)
	write("server/upgrade_costs.json", `{"items":{}}`)
	write("server/card_unlocks.json", `{}`)
	write("server/item_catalog.json", `{"items":{}}`)

	// 存档侧
	write("server/saves/current_island.json", `{"configId":"island-1"}`)
	write("server/saves/islands_progress.json", `{"island-1":{"survivors":1,"metal":10}}`)
	write("server/saves/shop_bank.json", `{"gems":5,"coins":6,"items":{}}`)
	write("server/saves/achievements_state.json", `{}`)
	write("server/saves/boxes.json", `{"instances":[]}`)
	write("server/saves/workers.json", `{"count":1}`)

	srv := New(root)
	// New 里 game.New 是严格加载，缺表会返回 nil；这里补一个宽松实例，
	// 让写入类接口走到各自的参数校验分支。
	srv.Game = game.MustNew(filepath.Join(root, "server"), srv.savesDir())
	return srv
}

// TestAPIEnvelopeOnSuccess 逐个只读路由断言响应都包了 {ok:true, data}。
//
// 缺数据表导致 5xx 也接受，但那种情况下必须走同一套错误信封——
// 「成功有一致的壳、失败也有一致的壳」才是这条契约的意义。
func TestAPIEnvelopeOnSuccess(t *testing.T) {
	srv := envelopeFixture(t)
	h := srv.Handler()

	gets := []string{
		"/api/status",
		"/api/config",
		"/api/islands",
		"/api/items",
		"/api/bank",
		"/api/achievements",
		"/api/boxes",
		"/api/boxes/sources",
		"/api/shop",
		"/api/camps",
		"/api/saves",
		"/api/values",
		"/api/balance",
		"/api/debug/build",
		"/api/debug/routes",
		"/api/debug/requests",
		"/api/debug/snapshot",
		"/api/gamedata/auto",
	}

	for _, path := range gets {
		t.Run(path, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodGet, path, nil)
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, req)

			env := envelopeOf(t, rec.Body.Bytes())
			if rec.Code >= 400 {
				if env.OK {
					t.Fatalf("%s 状态码 %d 但 ok=true", path, rec.Code)
				}
				if env.Error == nil || env.Error.Code == "" || env.Error.Message == "" {
					t.Fatalf("%s 错误信封缺少 code/message：%+v", path, env.Error)
				}
				return
			}
			if !env.OK {
				t.Fatalf("%s 成功响应 ok 不是 true：%.200s", path, rec.Body.String())
			}
			if env.Error != nil {
				t.Fatalf("%s 成功响应不该带 error：%+v", path, env.Error)
			}
		})
	}
}

// TestAPIEnvelopeOnError 断言失败响应一定用非 2xx，且错误对象结构完整。
func TestAPIEnvelopeOnError(t *testing.T) {
	srv := envelopeFixture(t)
	h := srv.Handler()

	cases := []struct {
		name   string
		method string
		path   string
		body   string
		want   int
	}{
		{"未知岛屿", http.MethodPut, "/api/islands",
			`{"configId":"nope","field":"survivors","value":1}`, http.StatusNotFound},
		{"非法字段", http.MethodPut, "/api/islands",
			`{"configId":"island-1","field":"stage","value":1}`, http.StatusBadRequest},
		{"坏 JSON", http.MethodPut, "/api/config", `{`, http.StatusBadRequest},
		{"未知存档", http.MethodGet, "/api/saves/nope.json", "", http.StatusNotFound},
		{"路径穿越", http.MethodGet, "/api/saves/..%2Fescape.json", "", http.StatusBadRequest},
		{"未知箱子实例", http.MethodPut, "/api/boxes",
			`{"itemId":"nope","level":1}`, http.StatusNotFound},
		{"负数进度", http.MethodPut, "/api/achievements",
			`{"configId":"x","tracker":-1}`, http.StatusBadRequest},
		{"负数资源", http.MethodPut, "/api/values",
			`{"gems":-1}`, http.StatusBadRequest},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest(tc.method, tc.path, strings.NewReader(tc.body))
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, req)

			if rec.Code != tc.want {
				t.Fatalf("%s：状态码 %d，期望 %d；响应 %s",
					tc.name, rec.Code, tc.want, rec.Body.String())
			}
			env := envelopeOf(t, rec.Body.Bytes())
			if env.OK {
				t.Fatalf("%s：失败响应 ok 不该是 true", tc.name)
			}
			if env.Error == nil {
				t.Fatalf("%s：缺少 error 对象", tc.name)
			}
			if env.Error.Code == "" {
				t.Fatalf("%s：error.code 为空（前端无法分支）", tc.name)
			}
			if env.Error.Message == "" {
				t.Fatalf("%s：error.message 为空（用户看不到原因）", tc.name)
			}
			if !hasCJK(env.Error.Message) {
				t.Fatalf("%s：错误文案不是中文：%q", tc.name, env.Error.Message)
			}
		})
	}
}

// TestWriteResponseShape 断言写操作成功时 data 是 {changed, ...} 形状：
// 前端靠 changed 判断「这次到底动了什么」，不能指望它回整份旧快照。
func TestWriteResponseShape(t *testing.T) {
	srv := envelopeFixture(t)
	h := srv.Handler()

	req := httptest.NewRequest(http.MethodPut, "/api/values",
		strings.NewReader(`{"gems":42}`))
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("写入返回 %d：%s", rec.Code, rec.Body.String())
	}

	env := envelopeOf(t, rec.Body.Bytes())
	if !env.OK {
		t.Fatalf("写成功但 ok 不是 true")
	}
	raw, err := json.Marshal(env.Data)
	if err != nil {
		t.Fatal(err)
	}
	var data map[string]any
	if err := json.Unmarshal(raw, &data); err != nil {
		t.Fatalf("写响应 data 不是对象：%s", raw)
	}
	changed, ok := data["changed"].(map[string]any)
	if !ok {
		t.Fatalf("写响应缺少 changed 对象：%s", raw)
	}
	if v, ok := changed["gems"].(float64); !ok || int(v) != 42 {
		t.Fatalf("changed.gems 不是 42：%v", changed["gems"])
	}
}

// hasCJK 判断字符串里有没有汉字。
func hasCJK(s string) bool {
	for _, r := range s {
		if r >= 0x4E00 && r <= 0x9FFF {
			return true
		}
	}
	return false
}
