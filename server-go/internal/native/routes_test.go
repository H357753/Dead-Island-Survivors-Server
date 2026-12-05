package native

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

// TestRouteTable 是路由分派的基线测试。
//
// Serve 目前是一条按顺序匹配的 if 链（重构方案 S8 会改成表驱动），
// 这里固定“哪些路径必须被本层接住、哪些必须落到 501”，
// 后续改造只要保持这张表不变即可。
func TestRouteTable(t *testing.T) {
	root := "../../../server"
	if _, err := os.Stat(root); err != nil {
		t.Skip("workspace server data not available")
	}
	saves := t.TempDir()
	h := &Handler{Base: "http://127.0.0.1:8080", DataDir: root, SavesDir: saves, Game: game.MustNew(root, saves)}

	cases := []struct {
		method  string
		path    string
		handled bool
	}{
		{http.MethodGet, "/version", true},
		{http.MethodGet, "/api/v1/di7d-revival-v1", true},
		{http.MethodGet, "/api/v1/di7d-revival-v1/version", true},
		{http.MethodGet, "/api/v1/di7d-revival-v1/gamedata/params", true},
		{http.MethodGet, "/api/v1/di7d-revival-v1/playerProfiles/my", true},
		{http.MethodGet, "/api/v1/di7d-revival-v1/islands/my", true},
		{http.MethodGet, "/api/v1/di7d-revival-v1/islands/hasJoined", true},
		{http.MethodPost, "/api/v1/di7d-revival-v1/islands/leave", true},
		{http.MethodGet, "/api/v1/di7d-revival-v1/playerProfiles/retrieveFriends", true},
		{http.MethodGet, "/api/v1/di7d-revival-v1/achievements/my", true},
		{http.MethodPut, "/api/v1/di7d-revival-v1/playerProfiles/changeMyName", true},
		{http.MethodGet, "/api/v1/di7d-revival-v1/users/1001", true},
		{http.MethodGet, "/api/v1/di7d-revival-v1/doesNotExist", false},
		{http.MethodDelete, "/api/v1/di7d-revival-v1/islands/my", false},
	}

	for _, c := range cases {
		rr := httptest.NewRecorder()
		r := httptest.NewRequest(c.method, c.path, nil)
		got := h.Serve(rr, r)
		if got != c.handled {
			t.Fatalf("%s %s handled=%v want %v (status=%d)", c.method, c.path, got, c.handled, rr.Code)
		}
		if got && rr.Code >= 500 {
			t.Fatalf("%s %s 返回 %d，不应是 5xx", c.method, c.path, rr.Code)
		}
	}
}

// TestUnknownRouteReturnsFalse 验证未实现接口交给 main 回 501（并打 UNHANDLED）。
func TestUnknownRouteReturnsFalse(t *testing.T) {
	h := &Handler{Base: "http://127.0.0.1:8080"}
	rr := httptest.NewRecorder()
	r := httptest.NewRequest(http.MethodGet, "/api/v1/di7d-revival-v1/nope", nil)
	if h.Serve(rr, r) {
		t.Fatal("未知路由不应被本层处理")
	}
}

// TestStaticRoutesServed 验证 staticRoutes 表里的每条路径都真的被接住，
// 且返回合法 JSON（表是手工维护的，容易与 serveMeta 的删除动作脱节）。
func TestStaticRoutesServed(t *testing.T) {
	h := &Handler{Base: "http://127.0.0.1:8080"}
	for path := range staticRoutes {
		rr := httptest.NewRecorder()
		if !h.Serve(rr, httptest.NewRequest(http.MethodGet, path, nil)) {
			t.Fatalf("静态路由未被处理: %s", path)
		}
		if rr.Code != http.StatusOK {
			t.Fatalf("%s status=%d", path, rr.Code)
		}
		var body map[string]any
		if err := json.Unmarshal(rr.Body.Bytes(), &body); err != nil {
			t.Fatalf("%s 响应不是 JSON 对象: %v (%s)", path, err, rr.Body.String())
		}
	}
}

// TestIslandEventsRoute 验证事件分页路由真的解析出岛 id / count / page。
//
// 这条路径以前固定回 []，“参数错位”和“没有历史”看起来一模一样；
// 用一个只有 2 条事件的存档把分页切片、末页空、别岛空一起锁住。
func TestIslandEventsRoute(t *testing.T) {
	root := "../../../server"
	if _, err := os.Stat(root); err != nil {
		t.Skip("workspace server data not available")
	}
	saves := t.TempDir()
	cfg := game.Island1
	progress := map[string]any{cfg: map[string]any{
		"schemaVersion": 3,
		"survivors":     0,
		"eventLog": []any{
			map[string]any{"id": "evt-a", "type": 17, "timeStamp": int64(1700000000000), "amountChange": 1},
			map[string]any{"id": "evt-b", "type": 17, "timeStamp": int64(1700000001000), "amountChange": 1},
		},
	}}
	raw, err := json.Marshal(progress)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(saves, "islands_progress.json"), raw, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(saves, "current_island.json"), []byte(`{"configId":"`+cfg+`"}`), 0o644); err != nil {
		t.Fatal(err)
	}

	h := &Handler{Base: "http://127.0.0.1:8080", DataDir: root, SavesDir: saves, Game: game.MustNew(root, saves)}
	fetch := func(path string) []map[string]any {
		t.Helper()
		rr := httptest.NewRecorder()
		if !h.Serve(rr, httptest.NewRequest(http.MethodGet, path, nil)) {
			t.Fatalf("%s 未被处理", path)
		}
		if rr.Code != http.StatusOK {
			t.Fatalf("%s status=%d", path, rr.Code)
		}
		var list []map[string]any
		if err := json.Unmarshal(rr.Body.Bytes(), &list); err != nil {
			t.Fatalf("%s 响应不是数组: %v (%s)", path, err, rr.Body.String())
		}
		return list
	}

	base := "/api/v1/di7d-revival-v1/islands/island-" + cfg[:12] + "/events"
	if got := fetch(base + "/1/1"); len(got) != 1 || got[0]["objectId"] != "evt-b" {
		t.Fatalf("第 1 页=%v want [evt-b]（最新一条）", got)
	}
	if got := fetch(base + "/1/2"); len(got) != 1 || got[0]["objectId"] != "evt-a" {
		t.Fatalf("第 2 页=%v want [evt-a]", got)
	}
	if got := fetch(base + "/1/3"); len(got) != 0 {
		t.Fatalf("越界页=%v want []", got)
	}
	if got := fetch("/api/v1/di7d-revival-v1/islands/island-000000000000/events/10/1"); len(got) != 0 {
		t.Fatalf("别岛=%v want []", got)
	}
}

// TestStaticRoutesDoNotShadowPrefixRoutes 防止把前缀接口误放进静态表：
// 静态表是精确匹配，只有真正与路径完全相同的请求会命中。
func TestStaticRoutesDoNotShadowPrefixRoutes(t *testing.T) {
	for path := range staticRoutes {
		if strings.HasSuffix(path, "/") {
			t.Fatalf("静态表不应收录以 / 结尾的前缀路径: %s", path)
		}
	}
	// 代表性命中用例：前缀路由不能被静态表抢走。
	// /users/{id} 要读档案，因此需要真实数据目录。
	root := "../../../server"
	if _, err := os.Stat(root); err != nil {
		t.Skip("workspace server data not available")
	}
	h := &Handler{Base: "http://127.0.0.1:8080", DataDir: root, SavesDir: t.TempDir(), Game: game.MustNew(root, t.TempDir())}
	rr := httptest.NewRecorder()
	if !h.Serve(rr, httptest.NewRequest(http.MethodGet, "/api/v1/di7d-revival-v1/users/1001", nil)) {
		t.Fatal("前缀路由 /users/{id} 未被处理")
	}
	if rr.Code != http.StatusOK {
		t.Fatalf("status=%d", rr.Code)
	}
}

// TestLeaveIsland 固定切岛前置接口的契约。
//
// 客户端在岛内点“加入另一座岛”时先 leave 再 createJoin，且 createJoin 只在 leave 的
// onSuccess 里发出；leave 回 501 会让切岛整条链断在第一步。这里锁定三点：
// 被本层接住、回 200 + JSON 对象、不改 current_island（真正的换岛由 createJoin 完成）。
func TestLeaveIsland(t *testing.T) {
	root := "../../../server"
	if _, err := os.Stat(root); err != nil {
		t.Skip("workspace server data not available")
	}
	saves := t.TempDir()
	h := &Handler{Base: "http://127.0.0.1:8080", DataDir: root, SavesDir: saves, Game: game.MustNew(root, saves)}
	before := h.Game.CurrentIsland()

	rr := httptest.NewRecorder()
	if !h.Serve(rr, httptest.NewRequest(http.MethodPost, "/api/v1/di7d-revival-v1/islands/leave", nil)) {
		t.Fatal("leave 未被处理")
	}
	if rr.Code != http.StatusOK {
		t.Fatalf("status=%d body=%s", rr.Code, rr.Body.String())
	}
	var body map[string]any
	if err := json.Unmarshal(rr.Body.Bytes(), &body); err != nil {
		t.Fatalf("响应不是 JSON 对象: %q", rr.Body.String())
	}
	if got := h.Game.CurrentIsland(); got != before {
		t.Fatalf("leave 不应改当前岛: %s -> %s", before, got)
	}
}
