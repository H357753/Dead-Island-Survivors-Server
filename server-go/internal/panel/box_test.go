package panel

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"testing"

	"di7d/server/internal/game"
)

// TestBoxSnapshotJSONFields 锁住箱子页快照的字段名。
//
// 前端 boxes.js 按字段名取数据，struct 改名字不会编译报错，只会让整块区域
// 静默变空（比如槽位、目录），所以用反射把契约钉住。
func TestBoxSnapshotJSONFields(t *testing.T) {
	// slotUsed 是「已占用格数」：slots 现在恒为 4 格（空位是空字符串），
	// 前端不能拿它的长度判断栏位是否已满，必须用这个字段。
	want := []string{"items", "slots", "capacity", "workers", "opening", "slotUsed", "catalog", "categories"}
	got := jsonFieldNames(reflect.TypeOf(boxSnapshot{}))
	sort.Strings(want)
	sort.Strings(got)
	if !reflect.DeepEqual(want, got) {
		t.Fatalf("boxSnapshot 字段变化（前端契约）\n got: %v\nwant: %v", got, want)
	}
}

// boxFixture 造一个只有箱子相关数据的项目根：两个箱子配置、两个工人。
// cfg-a 是 openType=Slot（进栏位），cfg-b 是 openType=Instant（客户端自动打开，不进栏位）。
func boxFixture(t *testing.T) string {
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
	write("server/box_data.json", `{"boxes":{
		"cfg-a":{"name":"GachaBox_A","openType":0,"hoursToOpen":3,"slots":2,"levels":[{"totalCards":4,"priceGems":100}]},
		"cfg-b":{"name":"GachaBox_B","openType":1,"hoursToOpen":12,"slots":1,"levels":[{"totalCards":1,"priceGems":500}]}}}`)
	write("server/islands.json", `{"island-1":{"name":"Island_1","index":1,
		"rewards":{"CampMission":[{"item":"GachaBox_A","guid":"cfg-a","level":0,"easy":1,"medium":1,"hard":1,"boss":1}]}}}`)
	write("server/saves/current_island.json", `{"configId":"island-1"}`)
	write("server/saves/workers.json", `{"count":2}`)
	// 三个实例：一个在开、一个待开、一个已完成。顺序就是客户端的栏位顺序。
	write("server/saves/boxes.json", `{"seq":4,"instances":[
		{"itemId":"box-a","configId":"cfg-a","level":1,"islandIndex":1,"done":false,"startedAt":1700000000000},
		{"itemId":"box-b","configId":"cfg-b","level":1,"islandIndex":1,"done":false},
		{"itemId":"box-c","configId":"cfg-a","level":1,"islandIndex":1,"done":true,"startedAt":1690000000000},
		{"itemId":"box-d","configId":"cfg-a","level":1,"islandIndex":1,"done":false}]}`)
	return root
}

// TestBoxSlotsUseServerModel 锁住箱子页的三条服务端口径：
// 栏位固定 4 格（含还没开始的箱子）、工人只被「在开的箱子」占用、
// 目录只列会进栏位的箱子（只出现在礼包里的不算）。
func TestBoxSlotsUseServerModel(t *testing.T) {
	root := boxFixture(t)
	srv := &Server{Root: root, Game: game.MustNew(filepath.Join(root, "server"), filepath.Join(root, "server/saves"))}

	get := func() boxSnapshot {
		req := httptest.NewRequest(http.MethodGet, "/api/boxes", nil)
		rec := httptest.NewRecorder()
		srv.Handler().ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("读取失败 %d：%s", rec.Code, rec.Body.String())
		}
		var snap boxSnapshot
		decodeData(t, rec.Body.Bytes(), &snap)
		return snap
	}
	send := func(method, path, body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, path, bytes.NewReader([]byte(body)))
		rec := httptest.NewRecorder()
		srv.Handler().ServeHTTP(rec, req)
		return rec
	}

	snap := get()
	if snap.Capacity != 4 {
		t.Fatalf("手提箱栏位应为 4 格，实际 %d", snap.Capacity)
	}
	if snap.Workers != 2 || snap.Opening != 1 {
		t.Fatalf("工人口径不符：workers=%d opening=%d", snap.Workers, snap.Opening)
	}
	// 栏位是固定 4 格：槽位只含 openType=Slot 的未开完箱子，空位写空字符串。
	// box-b 是 Instant 型，客户端不把它排进格子，面板也不能算。
	// 固定长度是刻意的：删掉中间的箱子后要能留出空位，紧凑列表会让后面的箱子
	// 自动前移补位，与用户点的位置对不上。
	if len(snap.Slots) != 4 {
		t.Fatalf("栏位应固定为 4 格，实际 %d：%v", len(snap.Slots), snap.Slots)
	}
	if snap.Slots[0] != "box-a" || snap.Slots[1] != "box-d" {
		t.Fatalf("栏位前两格应含在开的 box-a 与待开的 box-d，实际 %v", snap.Slots)
	}
	if snap.Slots[2] != "" || snap.Slots[3] != "" {
		t.Fatalf("后两格应为空，实际 %v", snap.Slots)
	}
	if snap.SlotUsed != 2 {
		t.Fatalf("已占用格数应为 2，实际 %d", snap.SlotUsed)
	}
	for _, id := range snap.Slots {
		if id == "box-b" {
			t.Fatalf("Instant 型实例不应占栏位：%v", snap.Slots)
		}
	}
	// 目录改为列出全部箱子：cfg-a 是 openType=Slot（进栏位），cfg-b 是 openType=Instant
	// （发放后客户端自动打开，不进 4 格），用 slot 字段区分。
	if len(snap.Catalog) != 2 {
		t.Fatalf("目录应列出全部箱子（含 Instant），实际 %+v", snap.Catalog)
	}
	slotByID := map[string]bool{}
	for _, it := range snap.Catalog {
		slotByID[it.ConfigID] = it.Slot
	}
	if !slotByID["cfg-a"] || slotByID["cfg-b"] {
		t.Fatalf("slot 标注不对：%+v", snap.Catalog)
	}
	// Slot 型、不在商店、也没有测试/未接入标记的箱子，按打开方式归「需解锁」。
	if snap.Catalog[0].Source != "需解锁" || snap.Catalog[0].SourceKey != "slot" {
		t.Fatalf("cfg-a 是 Slot 箱，来源应为需解锁，实际 %q/%q", snap.Catalog[0].SourceKey, snap.Catalog[0].Source)
	}

	// 待开的箱子开始计时：占一个工人，栏位不变。
	if rec := send(http.MethodPut, "/api/boxes", `{"itemId":"box-d","start":true}`); rec.Code != http.StatusOK {
		t.Fatalf("开始开箱失败 %d：%s", rec.Code, rec.Body.String())
	}
	snap = get()
	if snap.Opening != 2 || snap.SlotUsed != 2 {
		t.Fatalf("开始后应占满 2 个工人，已用格数仍 2：opening=%d used=%d slots=%v",
			snap.Opening, snap.SlotUsed, snap.Slots)
	}
	// 重复开始是「当前状态不允许」而不是「参数写错」，所以是 409。
	if rec := send(http.MethodPut, "/api/boxes", `{"itemId":"box-d","start":true}`); rec.Code != http.StatusConflict {
		t.Fatalf("重复开始应被拒绝，实际 %d", rec.Code)
	}

	// 工人满了：加入并开始必须拒绝，但仍可只加入栏位（栏位还空着 2 格）。
	if rec := send(http.MethodPost, "/api/boxes/grant", `{"configId":"cfg-a","start":true}`); rec.Code != http.StatusConflict {
		t.Fatalf("没有空闲工人时应拒绝开始，实际 %d：%s", rec.Code, rec.Body.String())
	}
	if rec := send(http.MethodPost, "/api/boxes/grant", `{"configId":"cfg-a"}`); rec.Code != http.StatusOK {
		t.Fatalf("栏位有空位时应允许只加入，实际 %d：%s", rec.Code, rec.Body.String())
	}
	if snap = get(); snap.SlotUsed != 3 {
		t.Fatalf("只加入后已用格数应为 3，实际 used=%d slots=%v", snap.SlotUsed, snap.Slots)
	}

	// 填满 4 格后第 5 个必须拒绝：客户端只显示 4 个，多出来的开不了。
	if rec := send(http.MethodPost, "/api/boxes/grant", `{"configId":"cfg-a"}`); rec.Code != http.StatusOK {
		t.Fatalf("第 4 格应允许加入，实际 %d", rec.Code)
	}
	// 栏位满属「当前状态不允许」，用 409 而不是 400。
	if rec := send(http.MethodPost, "/api/boxes/grant", `{"configId":"cfg-a"}`); rec.Code != http.StatusConflict {
		t.Fatalf("栏位满时应拒绝加入，实际 %d：%s", rec.Code, rec.Body.String())
	}

	// start 与 open 语义冲突，拒绝而不是二选一。
	if rec := send(http.MethodPost, "/api/boxes/grant", `{"configId":"cfg-a","start":true,"open":true}`); rec.Code != http.StatusBadRequest {
		t.Fatalf("start+open 应被拒绝，实际 %d", rec.Code)
	}

	// 跳过等待只拨开始时间，不释放栏位与工人（要等客户端把箱子领走）。
	if rec := send(http.MethodPut, "/api/boxes", `{"itemId":"box-d","finishNow":true}`); rec.Code != http.StatusOK {
		t.Fatalf("跳过等待失败 %d：%s", rec.Code, rec.Body.String())
	}
	snap = get()
	if snap.SlotUsed != 4 || snap.Opening != 2 {
		t.Fatalf("跳过等待后仍应占栏位与工人：used=%d opening=%d slots=%v",
			snap.SlotUsed, snap.Opening, snap.Slots)
	}
}

// 删除箱子后不要自动补位：删第 2 格，第 3 格仍是第 3 格。
// 客户端按数组顺序紧排，面板若也跟着紧凑，用户看到的就是「第 2 格换了个箱子」。
func TestBoxDeleteKeepsSlotPositions(t *testing.T) {
	root := boxFixture(t)
	srv := &Server{Root: root, Game: game.MustNew(filepath.Join(root, "server"), filepath.Join(root, "server/saves"))}
	get := func() boxSnapshot {
		req := httptest.NewRequest(http.MethodGet, "/api/boxes", nil)
		rec := httptest.NewRecorder()
		srv.Handler().ServeHTTP(rec, req)
		var snap boxSnapshot
		decodeData(t, rec.Body.Bytes(), &snap)
		return snap
	}
	send := func(path, body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodPost, path, bytes.NewReader([]byte(body)))
		rec := httptest.NewRecorder()
		srv.Handler().ServeHTTP(rec, req)
		return rec
	}

	// 夹具里 box-a 在开、box-d 待开；再往第 3 格加一个，凑出「删中间那个」的场景。
	if rec := send("/api/boxes/grant", `{"configId":"cfg-a","slot":2}`); rec.Code != http.StatusOK {
		t.Fatalf("按格号加入失败 %d：%s", rec.Code, rec.Body.String())
	}
	snap := get()
	third := snap.Slots[2]
	if third == "" {
		t.Fatalf("第 3 格应有箱子，实际 %v", snap.Slots)
	}

	// 删掉第 2 格（box-d）：第 3 格的那个箱子必须原地不动。
	if rec := send("/api/boxes/delete", `{"itemId":"box-d"}`); rec.Code != http.StatusOK {
		t.Fatalf("删除失败 %d：%s", rec.Code, rec.Body.String())
	}
	snap = get()
	if snap.Slots[1] != "" {
		t.Fatalf("第 2 格应变成空位，实际 %v", snap.Slots)
	}
	if snap.Slots[2] != third {
		t.Fatalf("第 3 格不该被前移补位：期望 %q，实际 %v", third, snap.Slots)
	}
	if snap.SlotUsed != 2 {
		t.Fatalf("删一个后已用格数应为 2，实际 %d（slots=%v）", snap.SlotUsed, snap.Slots)
	}

	// 往空出来的第 2 格再放一个：要落在第 2 格而不是追加到末尾。
	if rec := send("/api/boxes/grant", `{"configId":"cfg-a","slot":1}`); rec.Code != http.StatusOK {
		t.Fatalf("往空位加入失败 %d：%s", rec.Code, rec.Body.String())
	}
	if snap = get(); snap.Slots[1] == "" || snap.Slots[2] != third {
		t.Fatalf("新箱子应落在第 2 格且第 3 格不动，实际 %v", snap.Slots)
	}

	// 占用已有箱子���格子要拒绝：否则原来的箱子会失去显示位置。
	if rec := send("/api/boxes/grant", `{"configId":"cfg-a","slot":2}`); rec.Code != http.StatusConflict {
		t.Fatalf("往已占用的格子加箱子应 409，实际 %d", rec.Code)
	}
	// 越界格号是参数错误。
	if rec := send("/api/boxes/grant", `{"configId":"cfg-a","slot":9}`); rec.Code != http.StatusBadRequest {
		t.Fatalf("越界格号应 400，实际 %d", rec.Code)
	}
	// 正在开箱的箱子不允许直接删：它占着工人，静默删掉会让工人数对不上。
	if rec := send("/api/boxes/delete", `{"itemId":"box-a"}`); rec.Code != http.StatusConflict {
		t.Fatalf("删开箱中的箱子应 409，实际 %d：%s", rec.Code, rec.Body.String())
	}
}
