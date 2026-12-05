package panel

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"di7d/server/internal/game"
)

// 日志解析要能认出四类标记，否则前端按级别过滤会失效。
func TestParseLine(t *testing.T) {
	cases := []struct {
		in    string
		level string
		time  string
		text  string
	}{
		{"2026-11-05T21:22:30.123+08:00 REQ  GET /version", "REQ", "21:22:30.123", "GET /version"},
		{"2026-11-05T21:22:31.500+08:00 SAVE shop_bank.json 1173B diff=\"gems: 1->2\"", "SAVE", "21:22:31.500", "shop_bank.json 1173B diff=\"gems: 1->2\""},
		{"2026-11-05T21:22:32.000+08:00 EVT  survivors.stock from=4 to=3", "EVT", "21:22:32.000", "survivors.stock from=4 to=3"},
		{"2026-11-05T21:22:33.010+08:00 RES  POST /api/v1/x 200 4ms 3588B", "RES", "21:22:33.010", "POST /api/v1/x 200 4ms 3588B"},
		{"UNHANDLED GET /nope", "ERR", "", "UNHANDLED GET /nope"},
		{"", "SYS", "", ""},
	}
	for _, c := range cases {
		got := parseLine(c.in)
		if got.Level != c.level || got.Time != c.time || got.Text != c.text {
			t.Errorf("parseLine(%q) = %+v，期望 level=%s time=%s text=%s", c.in, got, c.level, c.time, c.text)
		}
	}
}

// 存档名必须挡住路径穿越：面板只应改 server/saves 下的文件。
func TestSaveNameValidation(t *testing.T) {
	ok := []string{"shop_bank.json", "islands_progress.json", "a-b_c.1.json"}
	bad := []string{"../server/islands.json", "..\\x.json", "shop_bank", "a/b.json", "x.JSON", ""}
	for _, n := range ok {
		if !saveNameRe.MatchString(n) {
			t.Errorf("%q 应被接受", n)
		}
	}
	for _, n := range bad {
		if saveNameRe.MatchString(n) {
			t.Errorf("%q 应被拒绝", n)
		}
	}
}

// 改幸存者必须同时落两本账：岛屿进度与 Currency_Survivors 库存。
func TestValuesWriteKeepsBothLedgers(t *testing.T) {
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
	write("server/islands.json", `{"island-1":{"name":"Island_1","index":1}}`)
	write("server/saves/current_island.json", `{"configId":"island-1"}`)
	write("server/saves/islands_progress.json", `{"island-1":{"survivors":1,"metal":10,"schemaVersion":6}}`)
	write("server/saves/shop_bank.json", `{"gems":5,"coins":6,"items":{"`+survivorsGUID+`":{"amount":1}}}`)

	srv := New(root)
	body := []byte(`{"gems":7,"metal":99,"survivors":4}`)
	req := httptest.NewRequest(http.MethodPut, "/api/values", bytes.NewReader(body))
	rec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("写入返回 %d：%s", rec.Code, rec.Body.String())
	}

	var snap valueSnapshot
	// 写接口回 {changed, backup, restart, data}，快照在 data 字段里。
	decodeWriteData(t, rec.Body.Bytes(), &snap)
	if snap.Gems != 7 || snap.Metal != 99 || snap.Survivors != 4 {
		t.Fatalf("响应快照不符：%+v", snap)
	}

	var progress map[string]map[string]any
	read := func(rel string, v any) {
		raw, err := os.ReadFile(filepath.Join(root, rel))
		if err != nil {
			t.Fatal(err)
		}
		if err := json.Unmarshal(raw, v); err != nil {
			t.Fatal(err)
		}
	}
	read("server/saves/islands_progress.json", &progress)
	var bank struct {
		Gems  int `json:"gems"`
		Coins int `json:"coins"`
		Items map[string]struct {
			Amount int `json:"amount"`
		} `json:"items"`
	}
	read("server/saves/shop_bank.json", &bank)

	ip := progress["island-1"]
	if ip["survivors"] != float64(4) || ip["metal"] != float64(99) {
		t.Fatalf("岛屿进度不符：%+v", ip)
	}
	if bank.Gems != 7 || bank.Coins != 6 {
		t.Fatalf("银行货币不符：%+v", bank)
	}
	if bank.Items[survivorsGUID].Amount != 4 {
		t.Fatalf("Currency_Survivors 库存 %d，期望 4", bank.Items[survivorsGUID].Amount)
	}
	// schemaVersion 不能被面板抹掉，否则服务端下次读档会重跑迁移。
	if ip["schemaVersion"] != float64(6) {
		t.Fatalf("schemaVersion 被改动：%v", ip["schemaVersion"])
	}
}

// 岛屿解锁视图：unlock 取自 card_unlocks.json（0=教程岛，与客户端同口径），
// 表里没有的物品必须是 -1。缺表时若退成 0，箱子和次级货币会被错标成「教程岛解锁」。
func TestItemUnlockIslandIndex(t *testing.T) {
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
	write("server/item_catalog.json", `{"items":{
		"card-a":{"name":"Weapon_Blade_01_Kris","zh":"刀","kind":"武器"},
		"box-a":{"name":"GachaBox_Test","zh":"测试箱","kind":"箱子","box":true}}}`)
	write("server/card_unlocks.json", `{"cards":{"card-a":3}}`)
	write("server/localization.json", `{"Island_03":{"zh":"死亡之港","en":"Dead Port","ct":""}}`)
	write("server/saves/current_island.json", `{"configId":"island-1"}`)
	write("server/saves/islands_progress.json", `{"island-1":{"survivors":0,"metal":10}}`)
	write("server/saves/shop_bank.json", `{"gems":5,"coins":6,"items":{}}`)

	srv := New(root) // 测试目录没有 11 张表，Game 为 nil；物品库不依赖它
	req := httptest.NewRequest(http.MethodGet, "/api/items", nil)
	rec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, req)

	var resp itemListView
	decodeData(t, rec.Body.Bytes(), &resp)
	got := map[string]itemView{}
	for _, it := range resp.Items {
		got[it.GUID] = it
	}
	if c := got["card-a"]; c.Unlock != 3 || c.UnlockName != "死亡之港" {
		t.Fatalf("卡牌解锁岛不符：%+v", c)
	}
	if b := got["box-a"]; b.Unlock != -1 || b.UnlockName != "" {
		t.Fatalf("未登记物品应保持 -1：%+v", b)
	}
}

// 银行页的等级与卡数必须与游戏一致：等级来自 upgrades.json（账本），
// 卡数是扣掉 spentCards 后的剩余值；写入时再换算回银行字段与账本。
// 只读 shop_bank 会显示「全是 1 级、卡数偏多」，这正是本次修复的回归点。
func TestItemLevelMergesUpgradeLedger(t *testing.T) {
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
	write("server/item_catalog.json", `{"items":{"item-a":{"name":"Weapon_Test","zh":"测试武器","kind":"武器"}}}`)
	// 与嗞嗞同构：升到 4 级累计 2+6+12=20 卡，与账本里的 spentCards 一致。
	write("server/upgrade_costs.json", `{"items":{"item-a":{"levels":[
		{"cards":1,"coins":0},{"cards":2,"coins":60},{"cards":6,"coins":190},
		{"cards":12,"coins":420},{"cards":25,"coins":960}]}}}`)
	write("server/saves/current_island.json", `{"configId":"island-1"}`)
	write("server/saves/islands_progress.json", `{"island-1":{"survivors":0,"metal":10}}`)
	write("server/saves/shop_bank.json", `{"gems":5,"coins":6,"items":{"item-a":{"amount":0,"cards":26,"level":1}}}`)
	write("server/saves/upgrades.json", `{"item-a":{"level":4,"spentCards":20,"spentCoins":670}}`)

	srv := New(root)
	type item = itemView
	// 读取走 GET（data 是 itemListView），发放走 POST（data 是 writeResult，
	// 新快照在它的 data 字段里）——两条路取 items 的方式不同，分开处理。
	findIn := func(items []itemView) item {
		for _, it := range items {
			if it.GUID == "item-a" {
				return it
			}
		}
		t.Fatalf("响应里没有 item-a：%+v", items)
		return item{}
	}
	find := func(body []byte) item {
		var resp itemListView
		decodeData(t, body, &resp)
		return findIn(resp.Items)
	}
	findWrite := func(body []byte) item {
		var res writeResult
		decodeData(t, body, &res)
		raw, err := json.Marshal(res.Data)
		if err != nil {
			t.Fatal(err)
		}
		var view itemListView
		if err := json.Unmarshal(raw, &view); err != nil {
			t.Fatalf("写响应内层 data 不是物品列表：%v；%.300s", err, raw)
		}
		return findIn(view.Items)
	}
	get := func() item {
		req := httptest.NewRequest(http.MethodGet, "/api/items", nil)
		rec := httptest.NewRecorder()
		srv.Handler().ServeHTTP(rec, req)
		return find(rec.Body.Bytes())
	}
	grant := func(body string) item {
		req := httptest.NewRequest(http.MethodPost, "/api/items/grant", bytes.NewReader([]byte(body)))
		rec := httptest.NewRecorder()
		srv.Handler().ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("写入失败 %d：%s", rec.Code, rec.Body.String())
		}
		return findWrite(rec.Body.Bytes())
	}

	if it := get(); it.Level != 4 || it.Cards != 6 || it.LedgerLevel != 4 || it.SpentCards != 20 || it.SpentCoins != 670 {
		t.Fatalf("读视图没有合并升级账本：%+v", it)
	}
	// 剩余卡数 30 → 银行要存 30+20，游戏里才是 30。
	if it := grant(`{"guid":"item-a","cards":30}`); it.Cards != 30 {
		t.Fatalf("改剩余卡数后回读不符：%+v", it)
	}
	var bank struct {
		Items map[string]struct {
			Cards int `json:"cards"`
			Level int `json:"level"`
		} `json:"items"`
	}
	raw, err := os.ReadFile(filepath.Join(root, "server/saves/shop_bank.json"))
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(raw, &bank); err != nil {
		t.Fatal(err)
	}
	if c := bank.Items["item-a"].Cards; c != 50 {
		t.Fatalf("银行 cards 应存 30+20=50，实际 %d", c)
	}
	// 升到 5 级：累计 2+6+12+25=45 卡，剩余 50-45=5。
	if it := grant(`{"guid":"item-a","level":5}`); it.Level != 5 || it.Cards != 5 || it.SpentCards != 45 {
		t.Fatalf("改等级后回读不符：%+v", it)
	}
	var upgrades map[string]struct {
		Level      int `json:"level"`
		SpentCards int `json:"spentCards"`
		SpentCoins int `json:"spentCoins"`
	}
	raw, err = os.ReadFile(filepath.Join(root, "server/saves/upgrades.json"))
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(raw, &upgrades); err != nil {
		t.Fatal(err)
	}
	if u := upgrades["item-a"]; u.Level != 5 || u.SpentCards != 45 || u.SpentCoins != 670 {
		t.Fatalf("账本写入不符（金币不应被动）：%+v", u)
	}
	// 降级必须能压下来：银行侧的旧等级不能盖住账本。
	if it := grant(`{"guid":"item-a","level":0}`); it.Level != 0 || it.Cards != 50 {
		t.Fatalf("降级后回读不符：%+v", it)
	}
}

// 发放物品必须按 guid 分流：普通物品进银行，货币写它真正所在的字段。
// 这条测试锁住「面板说发了、游戏里没变」这个最容易回归的坑。
func TestItemGrantRoutesByGUID(t *testing.T) {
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
	write("server/item_catalog.json", `{"items":{
		"item-a":{"name":"Consumable_Test","zh":"测试物品","kind":"消耗品"},
		"box-a":{"name":"GachaBox_Test","zh":"测试箱","kind":"箱子","box":true},
		"`+game.WorkerGUID+`":{"name":"Special_Builder","zh":"工人","kind":"特殊"}}}`)
	write("server/saves/current_island.json", `{"configId":"island-1"}`)
	write("server/saves/islands_progress.json", `{"island-1":{"survivors":0,"metal":10}}`)
	write("server/saves/shop_bank.json", `{"gems":5,"coins":6,"items":{}}`)

	srv := New(root) // 测试目录没有 11 张表，Game 为 nil；物品库不依赖它
	send := func(body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodPost, "/api/items/grant", bytes.NewReader([]byte(body)))
		rec := httptest.NewRecorder()
		srv.Handler().ServeHTTP(rec, req)
		return rec
	}

	if rec := send(`{"guid":"box-a","amount":1}`); rec.Code != http.StatusBadRequest {
		t.Fatalf("箱子应被拒绝，实际 %d：%s", rec.Code, rec.Body.String())
	}
	// 工人不存放在银行：可用工人由 workers.json 决定。
	if rec := send(`{"guid":"` + game.WorkerGUID + `","amount":3}`); rec.Code != http.StatusBadRequest {
		t.Fatalf("工人应被拒绝，实际 %d：%s", rec.Code, rec.Body.String())
	}
	listReq := httptest.NewRequest(http.MethodGet, "/api/items", nil)
	listRec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(listRec, listReq)
	if strings.Contains(listRec.Body.String(), "工人") {
		t.Fatal("银行物品列表不应包含工人")
	}
	if rec := send(`{"guid":"item-a","amount":5,"cards":2,"level":3}`); rec.Code != http.StatusOK {
		t.Fatalf("写入物品失败 %d：%s", rec.Code, rec.Body.String())
	}
	if rec := send(`{"guid":"` + game.CoinGUID + `","amount":42}`); rec.Code != http.StatusOK {
		t.Fatalf("写入金币失败 %d：%s", rec.Code, rec.Body.String())
	}
	if rec := send(`{"guid":"` + game.MetalGUID + `","amount":9}`); rec.Code != http.StatusOK {
		t.Fatalf("写入钢铁失败 %d：%s", rec.Code, rec.Body.String())
	}

	var bank struct {
		Coins int `json:"coins"`
		Items map[string]struct {
			Amount int `json:"amount"`
			Cards  int `json:"cards"`
			Level  int `json:"level"`
		} `json:"items"`
	}
	raw, err := os.ReadFile(filepath.Join(root, "server/saves/shop_bank.json"))
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(raw, &bank); err != nil {
		t.Fatal(err)
	}
	if it := bank.Items["item-a"]; it.Amount != 5 || it.Cards != 2 || it.Level != 3 {
		t.Fatalf("物品落点不符：%+v", it)
	}
	if bank.Coins != 42 {
		t.Fatalf("金币应为 42，实际 %d", bank.Coins)
	}

	var progress map[string]map[string]any
	raw, err = os.ReadFile(filepath.Join(root, "server/saves/islands_progress.json"))
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(raw, &progress); err != nil {
		t.Fatal(err)
	}
	if got := progress["island-1"]["metal"]; got != float64(9) {
		t.Fatalf("钢铁应写进岛屿进度，实际 %v", got)
	}
}

// 任务操作只改存档字段，让服务端引擎下一轮自行推进。
// 这里锁住三个最容易改错的地方：阶段门槛、高水位不回退、尸群数组的删改。
func TestQuestActions(t *testing.T) {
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
	write("server/islands.json", `{"island-1":{"name":"Island_1","index":1,"goal":7,"stages":[
		{"survivorsNeeded":0,"zombieLevel":1},
		{"survivorsNeeded":4,"zombieLevel":2}]}}`)
	write("server/saves/current_island.json", `{"configId":"island-1"}`)
	write("server/saves/islands_progress.json",
		`{"island-1":{"survivors":0,"survivorsPeak":9,"raidHordes":[{"id":"h1","arrivalAt":9999999999999,"departureAt":1}]}}`)
	write("server/saves/shop_bank.json", `{"gems":1,"coins":2,"items":{}}`)

	srv := &Server{Root: root, Game: game.MustNew(filepath.Join(root, "server"), filepath.Join(root, "server/saves"))}
	do := func(body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodPut, "/api/islands/island-1/quests", bytes.NewReader([]byte(body)))
		req.SetPathValue("configId", "island-1")
		rec := httptest.NewRecorder()
		srv.Handler().ServeHTTP(rec, req)
		return rec
	}
	readProgress := func() map[string]any {
		raw, err := os.ReadFile(filepath.Join(root, "server/saves/islands_progress.json"))
		if err != nil {
			t.Fatal(err)
		}
		var all map[string]any
		if err := json.Unmarshal(raw, &all); err != nil {
			t.Fatal(err)
		}
		m, _ := all["island-1"].(map[string]any)
		return m
	}

	if rec := do(`{"action":"stage","stage":1}`); rec.Code != http.StatusOK {
		t.Fatalf("跳阶段失败 %d：%s", rec.Code, rec.Body.String())
	}
	p := readProgress()
	// 阶段判定只看「达到过的最高幸存者数」：设置阶段只抬水位，
	// 当前存活人数必须保持原样，否则在面板点一下就会改掉玩家幸存者。
	if p["survivors"] != float64(0) {
		t.Fatalf("survivors 不应被改写，实际 %v", p["survivors"])
	}
	// 高水位不能回退：阶段奖励的门槛判定读它。
	if p["survivorsPeak"] != float64(9) {
		t.Fatalf("survivorsPeak 不应被压低，实际 %v", p["survivorsPeak"])
	}

	if rec := do(`{"action":"horde-arrive","id":"h1"}`); rec.Code != http.StatusOK {
		t.Fatalf("立即抵达失败 %d：%s", rec.Code, rec.Body.String())
	}
	hordes, _ := readProgress()["raidHordes"].([]any)
	if len(hordes) != 1 {
		t.Fatalf("尸群数量应为 1，实际 %d", len(hordes))
	}
	h, _ := hordes[0].(map[string]any)
	if int64(h["arrivalAt"].(float64)) > time.Now().UnixMilli() {
		t.Fatalf("arrivalAt 应被拨到过去，实际 %v", h["arrivalAt"])
	}

	if rec := do(`{"action":"horde-remove","id":"h1"}`); rec.Code != http.StatusOK {
		t.Fatalf("移除尸群失败 %d：%s", rec.Code, rec.Body.String())
	}
	if hordes, _ := readProgress()["raidHordes"].([]any); len(hordes) != 0 {
		t.Fatalf("尸群应已清空，实际 %d", len(hordes))
	}

	if rec := do(`{"action":"stage","stage":9}`); rec.Code != http.StatusBadRequest {
		t.Fatalf("越界阶段应被拒绝，实际 %d", rec.Code)
	}
	if rec := do(`{"action":"nope"}`); rec.Code != http.StatusBadRequest {
		t.Fatalf("未知动作应被拒绝，实际 %d", rec.Code)
	}

	// 手动增删动作：数据不满足生成条件时要有明确错误码，不能 500，也不能半截改写。
	for _, body := range []string{
		`{"action":"horde-add","kind":"loot"}`,
		`{"action":"side-add","mode":4}`,
	} {
		if rec := do(body); rec.Code != http.StatusConflict {
			t.Fatalf("%s 应返回 409，实际 %d：%s", body, rec.Code, rec.Body.String())
		}
	}
	if rec := do(`{"action":"side-remove","slot":99}`); rec.Code != http.StatusNotFound {
		t.Fatalf("删除不存在的侧任务应 404，实际 %d", rec.Code)
	}
	if rec := do(`{"action":"event-remove"}`); rec.Code != http.StatusNotFound {
		t.Fatalf("没有事件时删除应 404，实际 %d", rec.Code)
	}

	// 峰值低于目标门槛时抬到门槛；当前存活人数仍不动。
	write("server/saves/islands_progress.json",
		`{"island-1":{"survivors":1,"survivorsPeak":0,"raidHordes":[]}}`)
	if rec := do(`{"action":"stage","stage":1}`); rec.Code != http.StatusOK {
		t.Fatalf("抬阶段失败 %d：%s", rec.Code, rec.Body.String())
	}
	p = readProgress()
	if p["survivorsPeak"] != float64(4) {
		t.Fatalf("survivorsPeak 应抬到门槛 4，实际 %v", p["survivorsPeak"])
	}
	if p["survivors"] != float64(1) {
		t.Fatalf("survivors 不应被改写，实际 %v", p["survivors"])
	}
}

// 保存奖励表只能改被点到的格子：同一行其他档位、同一组其他物品都要原样保留。
// 这条锁定的是「前端只提交改动格」的契约，别再退化成整表覆盖。
func TestIslandRewardsWriteOnlyTouchesGivenCell(t *testing.T) {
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
	write("server/islands.json", `{"island-1":{"name":"Island_1","index":1,"goal":7,
		"rewards":{"CampMission":[
			{"item":"Currency_Coins","guid":"coin-guid","easy":35,"medium":125,"hard":100,"boss":3000,"level":0},
			{"item":"Currency_Metal","guid":"metal-guid","easy":900,"medium":0,"hard":900,"boss":0,"level":0}]},
		"stages":[{"survivorsNeeded":0,"zombieLevel":1}]}}`)
	write("server/saves/current_island.json", `{"configId":"island-1"}`)
	write("server/saves/islands_progress.json", `{"island-1":{"survivors":0}}`)
	write("server/saves/shop_bank.json", `{"gems":0,"coins":0,"items":{}}`)

	srv := &Server{Root: root, Game: game.MustNew(filepath.Join(root, "server"), filepath.Join(root, "server/saves"))}
	do := func(body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodPut, "/api/islands/island-1/rewards", bytes.NewReader([]byte(body)))
		req.SetPathValue("configId", "island-1")
		rec := httptest.NewRecorder()
		srv.Handler().ServeHTTP(rec, req)
		return rec
	}
	readCoins := func() map[string]any {
		raw, err := os.ReadFile(filepath.Join(root, "server/islands.json"))
		if err != nil {
			t.Fatal(err)
		}
		var all map[string]any
		if err := json.Unmarshal(raw, &all); err != nil {
			t.Fatal(err)
		}
		rows := all["island-1"].(map[string]any)["rewards"].(map[string]any)["CampMission"].([]any)
		return rows[0].(map[string]any)
	}

	if rec := do(`{"items":[{"kind":"CampMission","guid":"coin-guid","tier":"easy","value":100}]}`); rec.Code != http.StatusOK {
		t.Fatalf("保存失败 %d：%s", rec.Code, rec.Body.String())
	}
	coins := readCoins()
	if coins["easy"] != float64(100) {
		t.Fatalf("easy 应写成 100，实际 %v", coins["easy"])
	}
	if coins["medium"] != float64(125) || coins["hard"] != float64(100) || coins["boss"] != float64(3000) {
		t.Fatalf("未提交的档位被改动：%v", coins)
	}

	// 越界、未知档位、未知物品都必须拒绝，且不能留下半截写入。
	for _, body := range []string{
		`{"items":[{"kind":"CampMission","guid":"coin-guid","tier":"easy","value":-1}]}`,
		`{"items":[{"kind":"CampMission","guid":"coin-guid","tier":"nightmare","value":1}]}`,
		`{"items":[{"kind":"CampMission","guid":"nope","tier":"easy","value":1}]}`,
		`{"items":[]}`,
	} {
		if rec := do(body); rec.Code != http.StatusBadRequest {
			t.Fatalf("%s 应被拒绝，实际 %d", body, rec.Code)
		}
	}
}

// 拖拽模式的追加/删除必须只动目标数组：已有 guid 累加、新 guid 追加四档为 0 的
// 条目、删除整条；教程岛与目录外 guid 要拒绝，避免写坏结算数据。
func TestIslandRewardsAddRemove(t *testing.T) {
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
	tutorial := game.TutorialIsland
	write("server/islands.json", `{"island-1":{"name":"Island_1","index":1,"goal":7,
		"rewards":{"CampMission":[{"item":"Currency_Coins","guid":"coin-guid","easy":1,"medium":0,"hard":0,"boss":0,"level":0}]},
		"stages":[{"survivorsNeeded":0}]},
		"`+tutorial+`":{"name":"Island_GameEntry","index":0,"goal":3,
		"rewards":{"CampMission":[]},"stages":[{"survivorsNeeded":0}]}}`)
	write("server/item_catalog.json", `{"items":{
		"coin-guid":{"name":"Currency_Coins","zh":"金币","kind":"货币"},
		"gem-guid":{"name":"Currency_Gems","zh":"宝石","kind":"货币"}}}`)
	write("server/saves/current_island.json", `{"configId":"island-1"}`)
	write("server/saves/islands_progress.json", `{"island-1":{"survivors":0}}`)
	write("server/saves/shop_bank.json", `{"gems":0,"coins":0,"items":{}}`)

	srv := &Server{Root: root, Game: game.MustNew(filepath.Join(root, "server"), filepath.Join(root, "server/saves"))}
	do := func(configID, body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodPut, "/api/islands/"+configID+"/rewards", bytes.NewReader([]byte(body)))
		req.SetPathValue("configId", configID)
		rec := httptest.NewRecorder()
		srv.Handler().ServeHTTP(rec, req)
		return rec
	}
	readRows := func() []any {
		raw, err := os.ReadFile(filepath.Join(root, "server/islands.json"))
		if err != nil {
			t.Fatal(err)
		}
		var all map[string]any
		if err := json.Unmarshal(raw, &all); err != nil {
			t.Fatal(err)
		}
		rewards := all["island-1"].(map[string]any)["rewards"].(map[string]any)
		return rewards["CampMission"].([]any)
	}
	findRow := func(rows []any, guid string) map[string]any {
		for _, v := range rows {
			row := v.(map[string]any)
			if row["guid"] == guid {
				return row
			}
		}
		return nil
	}

	// 已有物品：只累加目标档，其他档不动。
	if rec := do("island-1", `{"op":"add","kind":"CampMission","guid":"coin-guid","tier":"easy","amount":2}`); rec.Code != http.StatusOK {
		t.Fatalf("追加已有奖励失败 %d：%s", rec.Code, rec.Body.String())
	}
	rows := readRows()
	if row := findRow(rows, "coin-guid"); row == nil || row["easy"] != float64(3) || row["hard"] != float64(0) {
		t.Fatalf("已有奖励应按目标档累加：%v", rows)
	}

	// 新物品：追加一条四档为 0 的条目，只填目标档与配置名。
	if rec := do("island-1", `{"op":"add","kind":"CampMission","guid":"gem-guid","tier":"hard","amount":5}`); rec.Code != http.StatusOK {
		t.Fatalf("追加新奖励失败 %d：%s", rec.Code, rec.Body.String())
	}
	rows = readRows()
	if len(rows) != 2 {
		t.Fatalf("应追加成 2 条，实际 %d", len(rows))
	}
	gem := findRow(rows, "gem-guid")
	if gem == nil || gem["hard"] != float64(5) || gem["easy"] != float64(0) || gem["level"] != float64(0) || gem["item"] != "Currency_Gems" {
		t.Fatalf("新条目字段不对：%v", gem)
	}

	// 按档位移除：四档互不影响，删一格只该清掉那一格。
	//
	// 用 gem-guid 验证：它在 hard=5、其余三档为 0。先删 easy，
	// 整条必须还在（不能因为「删的那格本来就是 0」就消失），
	// 且 hard=5 原样保留——这是本轮修正的核心（早先会整条删除）。
	if rec := do("island-1", `{"op":"remove","kind":"CampMission","guid":"gem-guid","tier":"easy"}`); rec.Code != http.StatusOK {
		t.Fatalf("按档位移除失败 %d：%s", rec.Code, rec.Body.String())
	}
	rows = readRows()
	gem = findRow(rows, "gem-guid")
	if gem == nil {
		t.Fatalf("删一个本来就为 0 的档位不该让整条消失：%v", rows)
	}
	if gem["hard"] != float64(5) {
		t.Fatalf("删 easy 不该动 hard：%v", gem)
	}

	// 表格模式的逐格改值仍然兼容。
	if rec := do("island-1", `{"items":[{"kind":"CampMission","guid":"gem-guid","tier":"hard","value":9}]}`); rec.Code != http.StatusOK {
		t.Fatalf("表格模式保存失败 %d：%s", rec.Code, rec.Body.String())
	}
	if row := findRow(readRows(), "gem-guid"); row == nil || row["hard"] != float64(9) {
		t.Fatalf("表格模式应能改单格：%v", row)
	}

	// 删掉真正有值的那一档：条目消失（四档已全 0，留着只是空壳）。
	if rec := do("island-1", `{"op":"remove","kind":"CampMission","guid":"gem-guid","tier":"hard"}`); rec.Code != http.StatusOK {
		t.Fatalf("移除 hard 失败 %d：%s", rec.Code, rec.Body.String())
	}
	rows = readRows()
	if findRow(rows, "gem-guid") != nil {
		t.Fatalf("四档全为 0 后应整条删除：%v", rows)
	}
	if findRow(rows, "coin-guid") == nil {
		t.Fatalf("不该动到别的条目：%v", rows)
	}

	// 目录外 guid、非法档位、教程岛都必须拒绝。
	// 未知物品/未知档位是「参数本身不成立」（400），
	// 删除一个不存在的奖励是「对象不存在」（404）——两种语义分开断言。
	for _, body := range []string{
		`{"op":"add","kind":"CampMission","guid":"gem-guid","tier":"nightmare"}`,
		// remove 必须指明档位：不知道删哪一格时，宁可变红也不要猜一个默认值。
		`{"op":"remove","kind":"CampMission","guid":"gem-guid"}`,
	} {
		if rec := do("island-1", body); rec.Code != http.StatusBadRequest {
			t.Fatalf("%s 应被拒绝，实际 %d", body, rec.Code)
		}
	}
	for _, body := range []string{
		`{"op":"add","kind":"CampMission","guid":"nope","tier":"easy"}`,
		`{"op":"remove","kind":"CampMission","guid":"nope","tier":"easy"}`,
	} {
		if rec := do("island-1", body); rec.Code != http.StatusNotFound {
			t.Fatalf("%s 应报对象不存在，实际 %d", body, rec.Code)
		}
	}
	if rec := do(tutorial, `{"op":"add","kind":"CampMission","guid":"gem-guid","tier":"easy","amount":1}`); rec.Code != http.StatusBadRequest {
		t.Fatalf("教程岛应拒绝写奖励，实际 %d：%s", rec.Code, rec.Body.String())
	}
}

// 奖励池默认只给货币与正式箱子：教程/剧情/特殊礼盒不能进池子，
// 单件物品（武器等）要带 primary=false 让前端默认隐藏。
func TestRewardPoolFiltersTutorialBoxes(t *testing.T) {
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
	write("server/islands.json", `{"island-1":{"name":"Island_1","index":1,"goal":7,
		"rewards":{"CampMission":[]},"stages":[{"survivorsNeeded":0}]}}`)
	write("server/item_catalog.json", `{"items":{
		"coin-guid":{"name":"Currency_Coins","zh":"金币","kind":"货币"},
		"shopbox-guid":{"name":"GachaBox_Shop_Legendary","zh":"传说手提箱","kind":"箱子","box":true},
		"tutbox-guid":{"name":"GachaBox_GameEntry_S01","zh":"教程剧情奖励箱 01","kind":"箱子","box":true},
		"special-guid":{"name":"GachaBox_Special_SkipTutorial","zh":"跳过教程礼包","kind":"箱子","box":true},
		"weapon-guid":{"name":"Weapon_Test","zh":"测试武器","kind":"武器"}}}`)
	write("server/saves/current_island.json", `{"configId":"island-1"}`)
	write("server/saves/islands_progress.json", `{"island-1":{"survivors":0}}`)
	write("server/saves/shop_bank.json", `{"gems":0,"coins":0,"items":{}}`)

	srv := &Server{Root: root, Game: game.MustNew(filepath.Join(root, "server"), filepath.Join(root, "server/saves"))}
	req := httptest.NewRequest(http.MethodGet, "/api/islands/island-1/rewards", nil)
	req.SetPathValue("configId", "island-1")
	rec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("读取奖励池失败 %d：%s", rec.Code, rec.Body.String())
	}
	var view struct {
		Pool []struct {
			GUID    string `json:"guid"`
			Primary bool   `json:"primary"`
		} `json:"pool"`
	}
	decodeData(t, rec.Body.Bytes(), &view)
	primary := map[string]bool{}
	for _, it := range view.Pool {
		primary[it.GUID] = it.Primary
	}
	if _, ok := primary["tutbox-guid"]; ok {
		t.Fatalf("教程剧情箱不应出现在奖励池：%v", primary)
	}
	if _, ok := primary["special-guid"]; ok {
		t.Fatalf("特殊礼盒不应出现在奖励池：%v", primary)
	}
	if !primary["coin-guid"] || !primary["shopbox-guid"] {
		t.Fatalf("货币与正式箱子应默认可见（primary）：%v", primary)
	}
	if p, ok := primary["weapon-guid"]; !ok || p {
		t.Fatalf("单件物品应存在且 primary=false：%v", primary)
	}
}

// 船部件、营地设施这类物品的等级只记在 upgrades.json，shop_bank 里从来没有
// 它们的条目（客户端快照里的 ConfirmedItemLevels 是原样镜像，服务端不读）。
// 写接口必须认这种「目录里有、银行里没有」的物品，否则收集品页读得到、写不进去，
// 现象就是「改了没反应」——这正是本次修复的回归点。
func TestBankWriteCreatesLedgerOnlyItem(t *testing.T) {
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
	// ship-a 是船部件：目录与升级表里都有，但银行和账本里都没有记录。
	write("server/item_catalog.json", `{"items":{
		"ship-a":{"name":"Ship_Fence","zh":"电围栏","kind":"陷阱"},
		"weapon-a":{"name":"Weapon_Test","zh":"测试武器","kind":"武器"}}}`)
	write("server/upgrade_costs.json", `{"items":{"ship-a":{"levels":[
		{"cards":1,"coins":0},{"cards":2,"coins":100},{"cards":4,"coins":300}]}}}`)
	write("server/saves/current_island.json", `{"configId":"island-1"}`)
	write("server/saves/islands_progress.json", `{"island-1":{"survivors":0,"metal":10}}`)
	write("server/saves/shop_bank.json", `{"gems":0,"coins":0,"items":{}}`)
	write("server/saves/upgrades.json", `{}`)

	srv := &Server{Root: root, Game: game.MustNew(filepath.Join(root, "server"), filepath.Join(root, "server/saves"))}
	put := func(body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodPut, "/api/bank", bytes.NewReader([]byte(body)))
		rec := httptest.NewRecorder()
		srv.Handler().ServeHTTP(rec, req)
		return rec
	}

	// 升级表里有定义 → 走账本路径，等级落到 upgrades.json。
	if rec := put(`{"guid":"ship-a","level":3}`); rec.Code != http.StatusOK {
		t.Fatalf("银行无条目的船部件应可写，实际 %d：%s", rec.Code, rec.Body.String())
	}
	raw, err := os.ReadFile(filepath.Join(root, "server/saves/upgrades.json"))
	if err != nil {
		t.Fatal(err)
	}
	var ledger map[string]struct {
		Level      int `json:"level"`
		SpentCards int `json:"spentCards"`
	}
	if err := json.Unmarshal(raw, &ledger); err != nil {
		t.Fatal(err)
	}
	if row, ok := ledger["ship-a"]; !ok || row.Level != 3 {
		t.Fatalf("等级应写入 upgrades.json 的 3 级：%+v", ledger)
	}
	// 升到 3 级累计花 6 张（levels[1]+levels[2]=2+4，levels[0] 从未被消耗），
	// 与 upgradeCostAt 的既有口径一致。
	if ledger["ship-a"].SpentCards != 6 {
		t.Fatalf("按花费表反算 spentCards 应为 6，实际 %+v", ledger["ship-a"])
	}

	// 目录外的 guid 仍然拒绝：凭空塞一个客户端不认识的配置。
	if rec := put(`{"guid":"no-such-item","level":1}`); rec.Code != http.StatusNotFound {
		t.Fatalf("目录外物品应 404，实际 %d：%s", rec.Code, rec.Body.String())
	}
}

// 「移除」尸群后必须回报新的组成合法性：删一条很容易删到非法状态
// （低于下限、或只剩一种 kind），而面板不能替玩家猜「现在到底合不合规」。
//
// 这里锁三件事：
//  1. 删到不合法时 changed.hordesLegal 如实给出 issue；
//  2. 视图里的 runtime.hordesLegal 与 changed 里的那份一致；
//  3. 判定是只读的——删完之后存档里就是剩下的那几只，面板不偷偷补员。
func TestQuestHordeRemoveReportsLegality(t *testing.T) {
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
	// campHordeMaximumCount=4 → 合法区间 [2,4]；两个目标都不是玩家营地。
	write("server/islands.json", `{"island-1":{"name":"Island_1","index":1,"goal":7,
		"campLocation":"camp-self","allCamps":["camp-self","camp-a","camp-b"],
		"stages":[{"survivorsNeeded":0,"zombieLevel":1}]}}`)
	write("server/saves/current_island.json", `{"configId":"island-1"}`)
	write("server/saves/islands_progress.json", `{"island-1":{"survivors":0,"raidHordes":[
		{"id":"h1","kind":"loot","target":"camp-a","targetKind":"other","arrivalAt":9999999999999},
		{"id":"h2","kind":"loot","target":"camp-b","targetKind":"other","arrivalAt":9999999999999},
		{"id":"h3","kind":"survivor","target":"camp-a","targetKind":"other","arrivalAt":9999999999999}]}}`)
	write("server/saves/shop_bank.json", `{"gems":0,"coins":0,"items":{}}`)

	srv := &Server{Root: root, Game: game.MustNew(filepath.Join(root, "server"), filepath.Join(root, "server/saves"))}
	do := func(body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodPut, "/api/islands/island-1/quests", bytes.NewReader([]byte(body)))
		req.SetPathValue("configId", "island-1")
		rec := httptest.NewRecorder()
		srv.Handler().ServeHTTP(rec, req)
		return rec
	}
	// changed.hordesLegal 从统一信封里取出来。
	legalityOf := func(rec *httptest.ResponseRecorder) map[string]any {
		var env struct {
			OK   bool `json:"ok"`
			Data struct {
				Changed struct {
					HordesLegal map[string]any `json:"hordesLegal"`
				} `json:"changed"`
				Data struct {
					Runtime struct {
						HordesLegal map[string]any `json:"hordesLegal"`
					} `json:"runtime"`
				} `json:"data"`
			} `json:"data"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &env); err != nil {
			t.Fatalf("响应不是合法 JSON：%v", err)
		}
		if !env.OK {
			t.Fatalf("写操作应成功：%s", rec.Body.String())
		}
		inChanged := env.Data.Changed.HordesLegal
		inView := env.Data.Data.Runtime.HordesLegal
		if len(inChanged) == 0 || len(inView) == 0 {
			t.Fatalf("changed 与视图都应带 hordesLegal：%s", rec.Body.String())
		}
		if inChanged["legal"] != inView["legal"] || inChanged["issue"] != inView["issue"] {
			t.Fatalf("changed 与视图结论不一致：%v vs %v", inChanged, inView)
		}
		return inChanged
	}

	// 删掉 survivor：剩 2 股全 loot，数量合法但缺 survivor。
	rec := do(`{"action":"horde-remove","id":"h3"}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("移除尸群失败 %d：%s", rec.Code, rec.Body.String())
	}
	got := legalityOf(rec)
	if got["legal"] != false {
		t.Fatalf("只剩全 loot 时应判不合法：%v", got)
	}
	if got["issue"] != "missing_kind" {
		t.Fatalf("issue 应为 missing_kind，实际 %v", got["issue"])
	}
	if got["count"] != float64(2) || got["loot"] != float64(2) || got["survivor"] != float64(0) {
		t.Fatalf("组成统计不符：%v", got)
	}

	// 再删一只：剩 1 股，低于下限。
	rec = do(`{"action":"horde-remove","id":"h2"}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("移除尸群失败 %d：%s", rec.Code, rec.Body.String())
	}
	got = legalityOf(rec)
	if got["issue"] != "too_few" {
		t.Fatalf("剩 1 股时 issue 应为 too_few，实际 %v", got["issue"])
	}

	// 面板不补员：存档里就是剩下的那 1 只。
	raw, err := os.ReadFile(filepath.Join(root, "server/saves/islands_progress.json"))
	if err != nil {
		t.Fatal(err)
	}
	var all map[string]map[string]any
	if err := json.Unmarshal(raw, &all); err != nil {
		t.Fatal(err)
	}
	if n := len(all["island-1"]["raidHordes"].([]any)); n != 1 {
		t.Fatalf("移除后应只剩 1 股（面板不自动补），实际 %d 股", n)
	}
}
