package native

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"di7d/server/internal/game"
)

func TestRootLinks(t *testing.T) {
	h := &Handler{Base: "http://127.0.0.1:8080"}
	rr := httptest.NewRecorder()
	r := httptest.NewRequest(http.MethodGet, "/api/v1/di7d-revival-v1", nil)
	if !h.Serve(rr, r) {
		t.Fatal("route not handled")
	}
	if !strings.Contains(rr.Body.String(), "anonymousLogin") {
		t.Fatalf("unexpected body: %s", rr.Body.String())
	}
}

// newAuthHandler 是认证链路夹具：需要数据表才能装配账号表，
// 但只碰 accounts.json 与 accounts/{id}/。
func newAuthHandler(t *testing.T) *Handler {
	t.Helper()
	root := "../../../server"
	if _, err := os.Stat(root); err != nil {
		t.Skip("workspace server data not available")
	}
	saves := t.TempDir()
	accounts, err := game.OpenAccounts(root, saves)
	if err != nil {
		t.Fatal(err)
	}
	return &Handler{
		Base: "http://127.0.0.1:8080", DataDir: root, SavesDir: saves,
		Game: accounts.DefaultStore(), Accounts: accounts,
	}
}

// assertCallbackLocation 校验 302 的 Location 形态：
// accountId 在 query 里给服务端用，fragment 里给客户端 ExtractAuthToken 用，
// 且 fragment 每段必须恰好一个等号（客户端 TryExtractUriParam 的要求）。
func assertCallbackLocation(t *testing.T, loc, accountID string) {
	t.Helper()
	head := "http://127.0.0.1:8080/callback?accountId=" + accountID + "#"
	if !strings.HasPrefix(loc, head) || !strings.HasSuffix(loc, "&accountId="+accountID) {
		t.Fatalf("location=%s", loc)
	}
	for _, kv := range strings.Split(strings.TrimPrefix(loc, head), "&") {
		if len(strings.Split(kv, "=")) != 2 {
			t.Fatalf("fragment 不是 k=v 两段式: %q", kv)
		}
	}
}

func TestAnonymousLoginRedirect(t *testing.T) {
	h := newAuthHandler(t)
	rr := httptest.NewRecorder()
	r := httptest.NewRequest(http.MethodPost, "/api/v1/di7d-revival-v1/anonymousLogin", nil)
	if !h.Serve(rr, r) {
		t.Fatal("route not handled")
	}
	if rr.Code != http.StatusFound {
		t.Fatalf("status=%d", rr.Code)
	}
	assertCallbackLocation(t, rr.Header().Get("Location"), "1001")
}

// TestAuthLoginUsesSavedCredentials 覆盖客户端第二次冷启动的分支：
// KeyChain 里已有 username/password 时走 POST {auth}?username=&password= 换 token。
func TestAuthLoginUsesSavedCredentials(t *testing.T) {
	h := newAuthHandler(t)
	acc, err := h.Accounts.Register()
	if err != nil {
		t.Fatal(err)
	}

	rr := httptest.NewRecorder()
	r := httptest.NewRequest(http.MethodPost, "/api/v1/di7d-revival-v1?username="+acc.ID+"&password="+acc.Password, nil)
	if !h.Serve(rr, r) {
		t.Fatal("auth 端点未被处理")
	}
	if rr.Code != http.StatusFound {
		t.Fatalf("status=%d body=%s", rr.Code, rr.Body.String())
	}
	assertCallbackLocation(t, rr.Header().Get("Location"), acc.ID)
}

// TestAuthLoginRejectsWrongPassword 锁定失败语义：401 + errorCode=1，
// 客户端据此走 AuthenticationFailed，而不是被 5xx 归到断线重试。
func TestAuthLoginRejectsWrongPassword(t *testing.T) {
	h := newAuthHandler(t)
	if _, err := h.Accounts.Register(); err != nil {
		t.Fatal(err)
	}

	rr := httptest.NewRecorder()
	r := httptest.NewRequest(http.MethodPost, "/api/v1/di7d-revival-v1?username=1001&password=wrong", nil)
	if !h.Serve(rr, r) {
		t.Fatal("auth 端点未被处理")
	}
	if rr.Code != http.StatusUnauthorized {
		t.Fatalf("status=%d body=%s", rr.Code, rr.Body.String())
	}
	var body map[string]any
	if err := json.Unmarshal(rr.Body.Bytes(), &body); err != nil {
		t.Fatalf("错误体不是 JSON: %v (%s)", err, rr.Body.String())
	}
	if body["errorCode"] != float64(1) || body["error"] != "AuthenticationFailed" {
		t.Fatalf("错误体=%v", body)
	}
}

// TestUsersResourceCarriesAccountFields 验证 /users/{id} 的字段并集：
// 本人同时是 CAS 账号与浅档案，好友营地视图只回浅档案。
func TestUsersResourceCarriesAccountFields(t *testing.T) {
	root := "../../../server"
	if _, err := os.Stat(root); err != nil {
		t.Skip("workspace server data not available")
	}
	saves := t.TempDir()
	accounts, err := game.OpenAccounts(root, saves)
	if err != nil {
		t.Fatal(err)
	}
	h := &Handler{Base: "http://127.0.0.1:8080", DataDir: root, SavesDir: saves, Game: accounts.DefaultStore(), Accounts: accounts}
	acc, err := accounts.Register()
	if err != nil {
		t.Fatal(err)
	}

	get := func(path string) map[string]any {
		t.Helper()
		rr := httptest.NewRecorder()
		if !h.Serve(rr, httptest.NewRequest(http.MethodGet, path, nil)) {
			t.Fatalf("%s 未被处理", path)
		}
		if rr.Code != http.StatusOK {
			t.Fatalf("%s status=%d", path, rr.Code)
		}
		var body map[string]any
		if err := json.Unmarshal(rr.Body.Bytes(), &body); err != nil {
			t.Fatalf("%s 响应不是 JSON 对象: %v", path, err)
		}
		return body
	}

	me := get("/api/v1/di7d-revival-v1/users/" + acc.ID)
	if me["id"] != acc.ID || me["password"] != acc.Password || me["createdAt"] == nil {
		t.Fatalf("账号字段缺失: %v", me)
	}
	if accounts, ok := me["accounts"].([]any); !ok || len(accounts) != 0 {
		t.Fatalf("accounts 必须是空数组: %v", me["accounts"])
	}
	// 浅档案字段仍在（营地标牌也走这条路径）。
	for _, k := range []string{"name", "campLevel", "inventoryItems", "selectedHero"} {
		if _, ok := me[k]; !ok {
			t.Fatalf("浅档案字段 %s 缺失: %v", k, me)
		}
	}

	friend := get("/api/v1/di7d-revival-v1/users/2002")
	if _, ok := friend["password"]; ok {
		t.Fatalf("好友营地视图不应带 password: %v", friend)
	}
}

// TestSingleAccountAlwaysServes1001 锁定单账号契约的传输层表现。
//
// 客户端无论匿名登录几次、带什么 token，请求都落到 1001 的存档：
// 这是"完全打包运行"的前提——换了设备或清了凭据重装，玩家看到的还是同一份进度，
// 不会因为账号 id 漂移而"存档不见了"。
func TestSingleAccountAlwaysServes1001(t *testing.T) {
	root := "../../../server"
	if _, err := os.Stat(root); err != nil {
		t.Skip("workspace server data not available")
	}
	saves := t.TempDir()
	accounts, err := game.OpenAccounts(root, saves)
	if err != nil {
		t.Fatal(err)
	}
	h := &Handler{Base: "http://127.0.0.1:8080", DataDir: root, SavesDir: saves, Game: accounts.DefaultStore(), Accounts: accounts}

	reg := func() game.CASAccount {
		t.Helper()
		acc, err := accounts.Register()
		if err != nil {
			t.Fatal(err)
		}
		return acc
	}
	a1, a2 := reg(), reg()
	if a1.ID != game.LocalAccountID || a2.ID != game.LocalAccountID {
		t.Fatalf("两次登录应都是 %s，实际 %s / %s", game.LocalAccountID, a1.ID, a2.ID)
	}

	do := func(acc game.CASAccount, method, path, body string) *httptest.ResponseRecorder {
		t.Helper()
		var rdr io.Reader
		if body != "" {
			rdr = strings.NewReader(body)
		}
		r := httptest.NewRequest(method, path, rdr)
		r.Header.Set("Authorization", "Bearer "+acc.Token)
		rr := httptest.NewRecorder()
		if !h.Serve(rr, r) {
			t.Fatalf("%s %s 未被处理", method, path)
		}
		return rr
	}

	// 用第二个 token 改名——它必须改到同一份档案上。
	if rr := do(a2, http.MethodPut, "/api/v1/di7d-revival-v1/playerProfiles/changeMyName", `{"name":"Alpha"}`); rr.Code != http.StatusOK {
		t.Fatalf("改名 status=%d", rr.Code)
	}
	if rr := do(a2, http.MethodPut, "/api/v1/di7d-revival-v1/clientSavegame/"+game.LocalAccountID, `{"who":"`+game.LocalAccountID+`"}`); rr.Code != http.StatusOK {
		t.Fatalf("写存档 status=%d", rr.Code)
	}

	// 用第一个（已失效的旧）token 读回来，应当看到同一份数据。
	rr := do(a1, http.MethodGet, "/api/v1/di7d-revival-v1/playerProfiles/my", "")
	var p map[string]any
	if err := json.Unmarshal(rr.Body.Bytes(), &p); err != nil {
		t.Fatalf("档案不是 JSON: %v", err)
	}
	if p["name"] != "Alpha" || p["id"] != game.LocalAccountID {
		t.Fatalf("档案不符: %v", p)
	}
	rr = do(a1, http.MethodGet, "/api/v1/di7d-revival-v1/clientSavegame/"+game.LocalAccountID, "")
	if !strings.Contains(rr.Body.String(), `"who":"`+game.LocalAccountID+`"`) {
		t.Fatalf("读到的存档不符: %s", rr.Body.String())
	}

	// 非 1001 的 id 也必须落到同一目录，不存在第二个存档。
	if d1, d2 := accounts.SavesDir(game.LocalAccountID), accounts.SavesDir("1002"); d1 != d2 {
		t.Fatalf("单账号下目录必须相同，实际 %s / %s", d1, d2)
	}
}

func TestGameDataParams(t *testing.T) {
	h := &Handler{Base: "http://127.0.0.1:8080"}
	rr := httptest.NewRecorder()
	r := httptest.NewRequest(http.MethodGet, "/api/v1/di7d-revival-v1/gamedata/params", nil)
	if !h.Serve(rr, r) {
		t.Fatal("route not handled")
	}
	if !strings.Contains(rr.Body.String(), "server.speed") {
		t.Fatalf("body=%s", rr.Body.String())
	}
}

func TestClientSavegameRoundTrip(t *testing.T) {
	h := &Handler{Base: "http://127.0.0.1:8080", SavesDir: t.TempDir()}
	body := `{"version":1,"data":{"x":"y"}}`
	rr := httptest.NewRecorder()
	put := httptest.NewRequest(http.MethodPut, "/api/v1/di7d-revival-v1/clientSavegame/1001", strings.NewReader(body))
	if !h.Serve(rr, put) || rr.Code != http.StatusOK {
		t.Fatalf("put status=%d", rr.Code)
	}
	if _, err := os.Stat(h.SavesDir + "/savegame_1001.json"); err != nil {
		t.Fatal(err)
	}
	rr = httptest.NewRecorder()
	get := httptest.NewRequest(http.MethodGet, "/api/v1/di7d-revival-v1/clientSavegame/1001", nil)
	if !h.Serve(rr, get) {
		t.Fatal("get not handled")
	}
	if rr.Body.String() != body {
		t.Fatalf("body=%s", rr.Body.String())
	}
}

func TestFriendsAndHasJoined(t *testing.T) {
	h := &Handler{Base: "http://127.0.0.1:8080"}
	rr := httptest.NewRecorder()
	r := httptest.NewRequest(http.MethodGet, "/api/v1/di7d-revival-v1/playerProfiles/retrieveFriends", nil)
	if !h.Serve(rr, r) || !strings.Contains(rr.Body.String(), "Sam B") {
		t.Fatalf("friends: %s", rr.Body.String())
	}
	rr = httptest.NewRecorder()
	r = httptest.NewRequest(http.MethodGet, "/api/v1/di7d-revival-v1/islands/hasJoined", nil)
	if !h.Serve(rr, r) || !strings.Contains(rr.Body.String(), "island-1") {
		t.Fatalf("hasJoined: %s", rr.Body.String())
	}
}

func TestAchievements(t *testing.T) {
	data := t.TempDir()
	saves := t.TempDir()
	_ = os.WriteFile(data+"/achievements_data.json", []byte(`[{"configId":"abc"},{"configId":"def"}]`), 0o644)
	_ = os.WriteFile(saves+"/achievements_state.json", []byte(`{"abc":{"tracker":5,"fulfilled":1,"collected":0}}`), 0o644)
	h := &Handler{Base: "http://127.0.0.1:8080", DataDir: data, SavesDir: saves}
	rr := httptest.NewRecorder()
	r := httptest.NewRequest(http.MethodGet, "/api/v1/di7d-revival-v1/achievements/my", nil)
	if !h.Serve(rr, r) || !strings.Contains(rr.Body.String(), "abc") {
		t.Fatalf("body=%s", rr.Body.String())
	}
}

func TestAchievementUpdate(t *testing.T) {
	data := t.TempDir()
	saves := t.TempDir()
	_ = os.WriteFile(data+"/achievements_data.json", []byte(`[{"configId":"abc","tiers":[{"threshold":5},{"threshold":10}]}]`), 0o644)
	h := &Handler{Base: "http://127.0.0.1:8080", DataDir: data, SavesDir: saves}
	body := `{"achievements":[{"achievementConfigId":"abc","newTrackerCount":7,"lastKnownTrackerCount":0}]}`
	rr := httptest.NewRecorder()
	r := httptest.NewRequest(http.MethodPost, "/api/v1/di7d-revival-v1/achievements/updateMyProgress", strings.NewReader(body))
	if !h.Serve(rr, r) || !strings.Contains(rr.Body.String(), "tierFulfilledCount\":1") {
		t.Fatalf("body=%s", rr.Body.String())
	}
	raw, _ := os.ReadFile(saves + "/achievements_state.json")
	if !strings.Contains(string(raw), "\"tracker\":7") {
		t.Fatalf("state=%s", raw)
	}
}

// TestHandlerSerialisesRequests 验证请求确实被串行化：
// 锁被占用时发起的请求，在释放锁之前不得完成。
func TestHandlerSerialisesRequests(t *testing.T) {
	h := &Handler{Base: "http://127.0.0.1:8080"}
	h.mu.Lock()

	done := make(chan struct{})
	go func() {
		defer close(done)
		rr := httptest.NewRecorder()
		h.Serve(rr, httptest.NewRequest(http.MethodGet, "/version", nil))
	}()

	select {
	case <-done:
		t.Fatal("request completed while the state lock was held")
	case <-time.After(150 * time.Millisecond):
	}

	h.mu.Unlock()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("request did not resume after the lock was released")
	}
}

// TestEventStreamDoesNotBlockRequests：SSE 连接的生命周期是整个会话，
// 因此它不能持有状态锁（否则其他接口全被堵死）。
func TestEventStreamDoesNotBlockRequests(t *testing.T) {
	h := &Handler{Base: "http://127.0.0.1:8080"}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	stream := httptest.NewRequest(http.MethodGet, "/api/v1/di7d-revival-v1/playerProfiles/registerForServerSentEvents/", nil).WithContext(ctx)
	go func() { h.Serve(httptest.NewRecorder(), stream) }()
	time.Sleep(100 * time.Millisecond) // let the stream enter its wait loop

	done := make(chan struct{})
	go func() {
		defer close(done)
		h.Serve(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/version", nil))
	}()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("plain request blocked by the open event stream")
	}
}

// TestConcurrentPollsSettleRaidOnce 用多个 goroutine 并发打 /islands/my，
// 要求每股尸群只结算一次：不丢更新，也不重复扣人。
func TestConcurrentPollsSettleRaidOnce(t *testing.T) {
	root := "../../../server"
	if _, err := os.Stat(root); err != nil {
		t.Skip("workspace server data not available")
	}
	saves := t.TempDir()
	now := time.Now().UTC()

	progress := map[string]any{
		game.Island1: map[string]any{
			"survivors": 5,
			"raidHordes": []any{
				map[string]any{"id": "h-boss", "kind": "survivor", "targetKind": "player", "target": "",
					"arrivalAt": now.Add(-60 * time.Hour).UnixMilli(), "hordeLevel": 4},
				map[string]any{"id": "h-norm", "kind": "survivor", "targetKind": "player", "target": "",
					"arrivalAt": now.Add(-60 * time.Hour).UnixMilli(), "hordeLevel": 3},
			},
		},
	}
	b, _ := json.Marshal(progress)
	if err := os.WriteFile(filepath.Join(saves, "islands_progress.json"), b, 0o644); err != nil {
		t.Fatal(err)
	}
	cur, _ := json.Marshal(map[string]any{"configId": game.Island1})
	if err := os.WriteFile(filepath.Join(saves, "current_island.json"), cur, 0o644); err != nil {
		t.Fatal(err)
	}

	h := &Handler{Base: "http://127.0.0.1:8080", DataDir: root, SavesDir: saves, Game: game.MustNew(root, saves)}

	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			h.Serve(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/api/v1/di7d-revival-v1/islands/my", nil))
		}()
	}
	wg.Wait()

	raw, err := os.ReadFile(filepath.Join(saves, "islands_progress.json"))
	if err != nil {
		t.Fatal(err)
	}
	var state map[string]any
	if err := json.Unmarshal(raw, &state); err != nil {
		t.Fatal(err)
	}
	island, _ := state[game.Island1].(map[string]any)
	survivors, _ := island["survivors"].(float64)
	// Boss -2、普通 -1，所有并发轮询合计只结算一次。
	if survivors != 2 {
		t.Fatalf("survivors=%v want 2 (one settle of each horde)", survivors)
	}
	for _, v := range island["raidHordes"].([]any) {
		horde, _ := v.(map[string]any)
		if id, _ := horde["id"].(string); id == "h-boss" || id == "h-norm" {
			t.Fatalf("settled horde %s survived: %v", id, horde)
		}
	}
}

// TestWinHordeEndpointCountsKills：win/v3 请求体里的 killedZombies 必须被
// 解析并累加进“僵尸手提箱”进度（ZOMBIES_KILLED），响应里回传新值。
// 回归的 bug：旧实现根本没读 body，计数永远停在旧值。
func TestWinHordeEndpointCountsKills(t *testing.T) {
	data := "../../../server"
	if _, err := os.Stat(data); err != nil {
		t.Skip("workspace server data not available")
	}
	saves := t.TempDir()
	island := "32d076732bc8f2a4ea70fffb3bb9b936"

	progress := map[string]any{island: map[string]any{
		"survivors": 2,
		"raidHordes": []any{map[string]any{
			"id": "h1", "kind": "loot", "targetKind": "other",
			"target":    "a1628036-07fa-480b-b3eb-e87eb1a432bf",
			"spawn":     "54588bb4-f1d7-48bb-8e06-d32b7359c568",
			"arrivalAt": time.Now().Add(time.Hour).UnixMilli(), "hordeLevel": 1,
		}},
	}}
	write := func(name string, v any) {
		b, _ := json.Marshal(v)
		if err := os.WriteFile(filepath.Join(saves, name), b, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("islands_progress.json", progress)
	write("current_island.json", map[string]any{"configId": island})
	write("bonus_box.json", map[string]any{"kills": 100, "openedDay": "2026-10-24", "openedToday": 0})

	h := &Handler{Base: "http://127.0.0.1:8080", DataDir: data, SavesDir: saves, Game: game.MustNew(data, saves)}
	body := `{"killedZombies":7,"killedZombiesByPlayer":5,"killedZombiesByTrap":2,"starRating":3}`
	rr := httptest.NewRecorder()
	r := httptest.NewRequest(http.MethodPost, "/api/v1/di7d-revival-v1/islands/"+island+"/attackHorde/h1/win/v3", strings.NewReader(body))
	if !h.Serve(rr, r) {
		t.Fatal("win route not handled")
	}
	if !strings.Contains(rr.Body.String(), "ZOMBIES_KILLED") {
		t.Fatalf("response without counter: %s", rr.Body.String())
	}
	raw, err := os.ReadFile(filepath.Join(saves, "bonus_box.json"))
	if err != nil {
		t.Fatal(err)
	}
	var bonus map[string]any
	if err := json.Unmarshal(raw, &bonus); err != nil {
		t.Fatal(err)
	}
	if got, _ := bonus["kills"].(float64); int(got) != 107 {
		t.Fatalf("kills=%v want 107 (100 + killedZombies 7)", bonus["kills"])
	}
}

// TestLastPathSegmentIgnoresTrailingSlash 锁定取"路径最后一段"的正确性。
//
// 客户端的开箱路由带尾斜杠（/playerProfiles/startOpenGachaBox/box-xxx/）。
// 旧实现用 p[LastIndex("/")+1:] 会取到空串，于是 StartBox/FinishBox 拿空 itemId
// 比对、永远匹配不到箱子——表现为"点了开箱没反应，箱子还在"。
func TestLastPathSegmentIgnoresTrailingSlash(t *testing.T) {
	cases := map[string]string{
		"/api/v1/di7d-revival-v1/playerProfiles/startOpenGachaBox/box-45a233-1/": "box-45a233-1",
		"/api/v1/di7d-revival-v1/playerProfiles/startOpenGachaBox/box-45a233-1":  "box-45a233-1",
		"/api/v1/di7d-revival-v1/playerProfiles/camp/camp-item-1/sell/":          "sell",
		"/onlyone": "onlyone",
		"/":        "",
	}
	for in, want := range cases {
		if got := lastPathSegment(in); got != want {
			t.Fatalf("lastPathSegment(%q)=%q want %q", in, got, want)
		}
	}
}

// TestInstantlyFinishBoxWithoutGemsIs400 锁定：花宝石立即开箱失败必须回 400。
//
// 客户端只把非 2xx 当失败（onError）。若服务端返回 200 + 空奖励，
// 客户端会认为"开箱成功但没东西"，而此时箱子已 done=true —— 玩家永久丢箱。
// 这正是"立即完成不扣宝石"时期的相邻风险。
func TestInstantlyFinishBoxWithoutGemsIs400(t *testing.T) {
	root := "../../../server"
	if _, err := os.Stat(root); err != nil {
		t.Skip("workspace server data not available")
	}
	saves := t.TempDir()
	h := &Handler{Base: "http://127.0.0.1:8080", DataDir: root, SavesDir: saves, Game: game.MustNew(root, saves)}

	// 造一个「已开始、未完成」的箱子实例，银行宝石为 0。
	if err := os.MkdirAll(saves, 0o755); err != nil {
		t.Fatal(err)
	}
	boxes := `{"instances":[{"configId":"ada0c85e89e59c34e807174089095248","done":false,"islandIndex":0,"itemId":"box-x-1","level":0,"startedAt":1}],"seq":1}`
	if err := os.WriteFile(filepath.Join(saves, "boxes.json"), []byte(boxes), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(saves, "shop_bank.json"), []byte(`{"coins":0,"gems":0}`), 0o644); err != nil {
		t.Fatal(err)
	}

	req := httptest.NewRequest(http.MethodPost,
		"/api/v1/di7d-revival-v1/playerProfiles/instantlyFinishOpenGachaBox/box-x-1/", nil)
	rr := httptest.NewRecorder()
	if !h.Serve(rr, req) {
		t.Fatal("路由未命中")
	}
	if rr.Code != http.StatusBadRequest {
		t.Fatalf("宝石不足应立即开箱失败（400），实际 %d：%s", rr.Code, rr.Body.String())
	}
	var body map[string]any
	if err := json.Unmarshal(rr.Body.Bytes(), &body); err != nil {
		t.Fatalf("响应不是 JSON：%v", err)
	}
	if body["error"] != "NotAffordable" {
		t.Fatalf("error=%v，应 NotAffordable", body["error"])
	}
	// 箱子必须保持未完成：否则玩家既没扣宝石也没了箱子。
	raw, err := os.ReadFile(filepath.Join(saves, "boxes.json"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(raw), `"done":false`) {
		t.Fatalf("开箱失败后箱子不应被标记完成：%s", raw)
	}
}

// TestFinishThenCreateJoinGrantsStartMetal 锁住真实客户端时序下起始钢材必须到账。
//
// 事故（2026-12-01 22:25 日志）：教程通关后客户端先 POST islands/finish/v2，
// 拿到下一座岛的 islandResponse 做信息面板预览；4 秒后才 createJoin 真正进岛。
// finish/v2 当时用 IslandFor 取预览，processWorld 顺手把 Island_1 的
// sideMissions / eventAnchorAt 写进了 islands_progress，于是 createJoin 里
// grantStartMetalIfFirst 认为「已经来过」，3500 钢材一颗没发。
//
// 这条用例必须走 HTTP 层：单位测试直接调 JoinIsland 会绕开 finish/v2 那一行，
// 正是它让这个 bug 躲过了既有回归。
func TestFinishThenCreateJoinGrantsStartMetal(t *testing.T) {
	data := "../../../server"
	if _, err := os.Stat(data); err != nil {
		t.Skip("workspace server data not available")
	}
	saves := t.TempDir()
	write := func(name string, v any) {
		b, _ := json.Marshal(v)
		if err := os.WriteFile(filepath.Join(saves, name), b, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	// 站在教程岛、已通关（finish/v2 会从教程岛硬编码跳 Island_1）。
	write("current_island.json", map[string]any{"configId": game.TutorialIsland})
	write("island_finished.json", map[string]any{"finished": true})

	h := &Handler{Base: "http://127.0.0.1:8080", DataDir: data, SavesDir: saves, Game: game.MustNew(data, saves)}

	rr := httptest.NewRecorder()
	if !h.Serve(rr, httptest.NewRequest(http.MethodPost, "/api/v1/di7d-revival-v1/islands/finish/v2", nil)) {
		t.Fatal("finish/v2 路由未命中")
	}
	if rr.Code != http.StatusOK {
		t.Fatalf("finish/v2 status=%d body=%s", rr.Code, rr.Body.String())
	}
	// 预览不能消耗「首次进入」：此时 Island_1 还不该有进度条目。
	progress := map[string]any{}
	if raw, err := os.ReadFile(filepath.Join(saves, "islands_progress.json")); err == nil {
		if err := json.Unmarshal(raw, &progress); err != nil {
			t.Fatal(err)
		}
	}
	if _, exists := progress[game.Island1]; exists {
		t.Fatalf("finish/v2 预览写了 Island_1 的进度：%v", progress[game.Island1])
	}

	rr = httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/api/v1/di7d-revival-v1/islands/createJoin/v2/"+game.Island1, nil)
	if !h.Serve(rr, req) {
		t.Fatal("createJoin 路由未命中")
	}
	if rr.Code != http.StatusOK {
		t.Fatalf("createJoin status=%d body=%s", rr.Code, rr.Body.String())
	}
	raw, err := os.ReadFile(filepath.Join(saves, "islands_progress.json"))
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(raw, &progress); err != nil {
		t.Fatal(err)
	}
	island, _ := progress[game.Island1].(map[string]any)
	metal, _ := island["metal"].(float64)
	if int(metal) != 3500 {
		t.Fatalf("Island_1 起始钢材=%v want 3500（finish/v2 预览后 createJoin 必须仍发放）", island["metal"])
	}
}

// TestIslandsMyGrantsStartMetalWithoutCreateJoin 锁住 islands/my 这条兜底路径。
//
// 客户端 Island.Client.Config 已有值时根本不发 createJoin（见 .memory/MEMORY.md），
// 那种情况下服务端只能从 islands/my 察觉「玩家已经在这座岛上了」。
// 判据与 createJoin 完全一致：只有存档里还没有该岛条目才发，重复轮询不会叠加。
func TestIslandsMyGrantsStartMetalWithoutCreateJoin(t *testing.T) {
	data := "../../../server"
	if _, err := os.Stat(data); err != nil {
		t.Skip("workspace server data not available")
	}
	saves := t.TempDir()
	write := func(name string, v any) {
		b, _ := json.Marshal(v)
		if err := os.WriteFile(filepath.Join(saves, name), b, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	// 当前岛已是 Island_1，但进度里还没有它的条目（模拟外部工具切岛/客户端未发 createJoin）。
	write("current_island.json", map[string]any{"configId": game.Island1})
	write("islands_progress.json", map[string]any{})

	h := &Handler{Base: "http://127.0.0.1:8080", DataDir: data, SavesDir: saves, Game: game.MustNew(data, saves)}
	for i := 0; i < 3; i++ {
		rr := httptest.NewRecorder()
		if !h.Serve(rr, httptest.NewRequest(http.MethodGet, "/api/v1/di7d-revival-v1/islands/my", nil)) {
			t.Fatal("islands/my 路由未命中")
		}
	}

	raw, err := os.ReadFile(filepath.Join(saves, "islands_progress.json"))
	if err != nil {
		t.Fatal(err)
	}
	var progress map[string]any
	if err := json.Unmarshal(raw, &progress); err != nil {
		t.Fatal(err)
	}
	island, _ := progress[game.Island1].(map[string]any)
	metal, _ := island["metal"].(float64)
	if int(metal) != 3500 {
		t.Fatalf("islands/my 起始钢材=%v want 3500（三轮轮询也不该叠加）", island["metal"])
	}
}
