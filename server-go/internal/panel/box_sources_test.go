package panel

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"di7d/server/internal/game"
)

// TestAutoBoxCategory 锁定自动分类判定：商店发货清单 → 商店购买；
// 明确无正常渠道的测试/未接入箱 → 无法正常获取；其余按打开方式分需解锁/立即打开。
func TestAutoBoxCategory(t *testing.T) {
	cases := []struct {
		name     string
		openType int
		shop     bool
		want     string
	}{
		{"GachaBox_BoxCycle_Silver", 0, false, "slot"},
		{"GachaBox_BoxCycle_Super", 0, false, "slot"},
		{"GachaBox_Free", 1, false, "instant"},
		{"GachaBox_Shop_Epic", 1, true, "shop"},
		{"GachaBox_Shop_Super.Discounted1", 1, true, "shop"},
		{"GachaBox_Special_ThankYouBox", 1, false, "unreachable"},
		{"GachaBox_Test_InstantOpening", 1, false, "unreachable"},
		{"GachaBox_CardPurchaseDummy", 1, false, "unreachable"},
		{"GachaBox_IslandFinished", 1, false, "unreachable"},
	}
	for _, c := range cases {
		if got := autoBoxCategoryOf(c.name, c.openType, c.shop); got != c.want {
			t.Fatalf("autoBoxCategoryOf(%q, %d, %v) = %q，期望 %q", c.name, c.openType, c.shop, got, c.want)
		}
	}
	labels := map[string]string{
		"slot": "需解锁", "instant": "立即打开", "shop": "商店购买", "unreachable": "无法正常获取",
	}
	for key, want := range labels {
		if got := autoBoxLabel(key); got != want {
			t.Fatalf("autoBoxLabel(%q) = %q，期望 %q", key, got, want)
		}
	}
}

// findBox 按 configId 找条目；找不到返回零值，让断言直接失败在值上而不是 panic。
func findBox(list []boxSourceItem, id string) boxSourceItem {
	for _, b := range list {
		if b.ConfigID == id {
			return b
		}
	}
	return boxSourceItem{}
}

func TestBoxSourceOverrides(t *testing.T) {
	root := boxFixture(t)
	srv := &Server{Root: root, Game: game.MustNew(filepath.Join(root, "server"), filepath.Join(root, "server/saves"))}

	getSources := func() ([]boxSourceCategory, []boxSourceItem) {
		req := httptest.NewRequest(http.MethodGet, "/api/boxes/sources", nil)
		rec := httptest.NewRecorder()
		srv.Handler().ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("读取来源失败 %d：%s", rec.Code, rec.Body.String())
		}
		var out boxSourcesView
		decodeData(t, rec.Body.Bytes(), &out)
		return out.Categories, out.Boxes
	}
	put := func(body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodPut, "/api/boxes/sources", bytes.NewReader([]byte(body)))
		rec := httptest.NewRecorder()
		srv.Handler().ServeHTTP(rec, req)
		return rec
	}
	// 按 configId 查具体箱子而不是取 Catalog[0]：条目顺序遵循「分类顺序 →
	// 分类内自定义顺序 → 中文名」，下标会随分类与排序变化，用下标断言会把
	// 排序改动误报成归类错误（看板那边同理，见上方 cfg-a 的查法）。
	catalogSource := func(configID string) (string, string) {
		req := httptest.NewRequest(http.MethodGet, "/api/boxes", nil)
		rec := httptest.NewRecorder()
		srv.Handler().ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("读取箱子快照失败 %d", rec.Code)
		}
		var snap boxSnapshot
		decodeData(t, rec.Body.Bytes(), &snap)
		for _, it := range snap.Catalog {
			if it.ConfigID == configID {
				return it.SourceKey, it.Source
			}
		}
		t.Fatalf("箱子目录里没有 %q", configID)
		return "", ""
	}

	cats, boxes := getSources()
	if len(cats) != 4 {
		t.Fatalf("内置分类应为 4 个，实际 %d", len(cats))
	}
	// 看板是网页版全局分类：Slot 与 Instant 箱子都要列出来，用 slot 标出是否进栏位。
	if len(boxes) != 2 {
		t.Fatalf("来源看板应含全部箱子（含 Instant），实际 %+v", boxes)
	}
	slotByID := map[string]bool{}
	for _, b := range boxes {
		slotByID[b.ConfigID] = b.Slot
	}
	if !slotByID["cfg-a"] || slotByID["cfg-b"] {
		t.Fatalf("slot 标注不对：%+v", boxes)
	}
	for _, b := range boxes {
		if b.AutoLabel == "" {
			t.Fatalf("自动分类应带中文名：%+v", b)
		}
	}
	// 按 guid 查而不是取 boxes[0]：列表顺序现在遵循「分类顺序 → 分类内自定义顺序 →
	// 中文名」，位置会随分类排序变化，用下标断言会把排序改动误报成归类错误。
	var cfgA *boxSourceItem
	for i := range boxes {
		if boxes[i].ConfigID == "cfg-a" {
			cfgA = &boxes[i]
		}
	}
	if cfgA == nil {
		t.Fatalf("没找到 cfg-a：%+v", boxes)
	}
	if cfgA.AutoGroup != "slot" || cfgA.Group != "slot" {
		t.Fatalf("Slot 型箱子应自动归需解锁：%+v", cfgA)
	}

	// 移动分类：覆盖生效，宝箱目录的来源跟着变。
	if rec := put(`{"items":[{"configId":"cfg-a","group":"shop"}]}`); rec.Code != http.StatusOK {
		t.Fatalf("移动分类失败 %d：%s", rec.Code, rec.Body.String())
	}
	if _, boxes = getSources(); findBox(boxes, "cfg-a").Group != "shop" {
		t.Fatalf("覆盖应生效：%+v", findBox(boxes, "cfg-a"))
	}
	if key, label := catalogSource("cfg-a"); key != "shop" || label != "商店购买" {
		t.Fatalf("宝箱目录应跟随覆盖：%q/%q", key, label)
	}

	// 新增自定义分类并移动过去；仍有箱子的分类不能删。
	if rec := put(`{"addCategory":"活动限定"}`); rec.Code != http.StatusOK {
		t.Fatalf("新增分类失败 %d：%s", rec.Code, rec.Body.String())
	}
	cats, _ = getSources()
	custom := ""
	for _, c := range cats {
		if c.Label == "活动限定" {
			custom = c.Key
		}
	}
	if custom == "" {
		t.Fatalf("自定义分类未写入：%+v", cats)
	}
	if rec := put(`{"items":[{"configId":"cfg-a","group":"` + custom + `"}]}`); rec.Code != http.StatusOK {
		t.Fatalf("移动到自定义分类失败：%s", rec.Body.String())
	}
	if rec := put(`{"removeCategory":"` + custom + `"}`); rec.Code != http.StatusConflict {
		t.Fatalf("仍有箱子的分类应拒绝删除，实际 %d", rec.Code)
	}

	// 恢复自动 → 回落需解锁；空分类可删。
	if rec := put(`{"reset":["cfg-a"]}`); rec.Code != http.StatusOK {
		t.Fatalf("恢复自动失败：%s", rec.Body.String())
	}
	if _, boxes = getSources(); boxes[0].Group != "slot" {
		t.Fatalf("恢复自动后应回落需解锁：%+v", boxes[0])
	}
	if rec := put(`{"removeCategory":"` + custom + `"}`); rec.Code != http.StatusOK {
		t.Fatalf("空分类应可删除：%s", rec.Body.String())
	}

	// 重命名自定义分类；内置分类拒绝重命名。
	if rec := put(`{"addCategory":"活动限定"}`); rec.Code != http.StatusOK {
		t.Fatalf("二次新增分类失败：%s", rec.Body.String())
	}
	cats, _ = getSources()
	custom = ""
	for _, c := range cats {
		if c.Label == "活动限定" {
			custom = c.Key
		}
	}
	if rec := put(`{"renameCategory":{"key":"` + custom + `","label":"活动限时"}}`); rec.Code != http.StatusOK {
		t.Fatalf("重命名失败：%s", rec.Body.String())
	}
	cats, _ = getSources()
	renamed := false
	for _, c := range cats {
		if c.Key == custom && c.Label == "活动限时" {
			renamed = true
		}
	}
	if !renamed {
		t.Fatalf("重命名未生效：%+v", cats)
	}
	if rec := put(`{"renameCategory":{"key":"slot","label":"官方需解锁"}}`); rec.Code != http.StatusOK {
		t.Fatalf("内置分类应可重命名：%s", rec.Body.String())
	}
	cats, _ = getSources()
	builtinRenamed := false
	for _, c := range cats {
		if c.Key == "slot" && c.Label == "官方需解锁" {
			builtinRenamed = true
		}
	}
	if !builtinRenamed {
		t.Fatalf("内置分类改名未生效：%+v", cats)
	}
	if rec := put(`{"renameCategory":{"key":"instant","label":"官方需解锁"}}`); rec.Code != http.StatusBadRequest {
		t.Fatalf("分类重名应 400，实际 %d", rec.Code)
	}

	// 自定义分类选色；内置分类与非法颜色拒绝。
	if rec := put(`{"setColor":{"key":"` + custom + `","color":"#ff9800"}}`); rec.Code != http.StatusOK {
		t.Fatalf("分类配色失败：%s", rec.Body.String())
	}
	cats, _ = getSources()
	colorOK := false
	for _, c := range cats {
		if c.Key == custom && c.Color == "#ff9800" {
			colorOK = true
		}
	}
	if !colorOK {
		t.Fatalf("分类配色未生效：%+v", cats)
	}
	// 分类平等：内置分类也能改色；「恢复默认」会重置回出厂色。
	if rec := put(`{"setColor":{"key":"slot","color":"#ff9800"}}`); rec.Code != http.StatusOK {
		t.Fatalf("内置分类也应可配色：%s", rec.Body.String())
	}
	cats, _ = getSources()
	builtinColor := false
	for _, c := range cats {
		if c.Key == "slot" && c.Color == "#ff9800" {
			builtinColor = true
		}
	}
	if !builtinColor {
		t.Fatalf("内置分类配色未生效：%+v", cats)
	}

	// 任意分类都能打「默认隐藏」标签，也能取消。
	if rec := put(`{"setHidden":{"key":"` + custom + `","hidden":true}}`); rec.Code != http.StatusOK {
		t.Fatalf("隐藏标签设置失败：%s", rec.Body.String())
	}
	if rec := put(`{"setHidden":{"key":"slot","hidden":true}}`); rec.Code != http.StatusOK {
		t.Fatalf("内置分类也应可打隐藏标签：%s", rec.Body.String())
	}
	cats, _ = getSources()
	hiddenOK := map[string]bool{}
	for _, c := range cats {
		hiddenOK[c.Key] = c.Hidden
	}
	if !hiddenOK[custom] || !hiddenOK["slot"] {
		t.Fatalf("隐藏标签未生效：%+v", cats)
	}
	if rec := put(`{"setHidden":{"key":"` + custom + `","hidden":false}}`); rec.Code != http.StatusOK {
		t.Fatalf("取消隐藏失败：%s", rec.Body.String())
	}
	if rec := put(`{"setColor":{"key":"` + custom + `","color":"red"}}`); rec.Code != http.StatusBadRequest {
		t.Fatalf("非法颜色应 400，实际 %d", rec.Code)
	}

	// 排序：把自定义列排到最前（提交全部分类 key）；不完整的排序拒绝。
	order := []string{custom}
	for _, c := range cats {
		if c.Key != custom {
			order = append(order, c.Key)
		}
	}
	orderBody, err := json.Marshal(map[string]any{"order": order})
	if err != nil {
		t.Fatal(err)
	}
	if rec := put(string(orderBody)); rec.Code != http.StatusOK {
		t.Fatalf("排序失败：%s", rec.Body.String())
	}
	cats, _ = getSources()
	if cats[0].Key != custom {
		t.Fatalf("排序未生效：%+v", cats)
	}
	if rec := put(`{"order":["slot"]}`); rec.Code != http.StatusBadRequest {
		t.Fatalf("不完整排序应 400，实际 %d", rec.Code)
	}

	// 一键恢复默认：自定义分类与覆盖一起清空。
	if rec := put(`{"items":[{"configId":"cfg-a","group":"instant"}]}`); rec.Code != http.StatusOK {
		t.Fatalf("移动失败：%s", rec.Body.String())
	}
	if rec := put(`{"resetAll":true}`); rec.Code != http.StatusOK {
		t.Fatalf("恢复默认失败：%s", rec.Body.String())
	}
	cats, boxes = getSources()
	if len(cats) != 4 {
		t.Fatalf("恢复默认后应剩 4 个内置分类：%+v", cats)
	}
	if boxes[0].Group != "slot" {
		t.Fatalf("恢复默认后覆盖应清空：%+v", boxes[0])
	}
	for _, c := range cats {
		if c.Hidden {
			t.Fatalf("恢复默认应清空隐藏标签：%+v", c)
		}
	}

	// 内置分类也可以删除（空分类）；「恢复默认」能重建回 4 类。
	if rec := put(`{"removeCategory":"shop"}`); rec.Code != http.StatusOK {
		t.Fatalf("删除空内置分类失败：%s", rec.Body.String())
	}
	cats, _ = getSources()
	if len(cats) != 3 {
		t.Fatalf("删除内置分类后应剩 3 类：%+v", cats)
	}
	if rec := put(`{"resetAll":true}`); rec.Code != http.StatusOK {
		t.Fatalf("再次恢复默认失败：%s", rec.Body.String())
	}
	cats, _ = getSources()
	if len(cats) != 4 {
		t.Fatalf("恢复默认应重建 4 个内置分类：%+v", cats)
	}

	// 非法分类 / 非配置 id 拒绝；Instant 箱也能归类（网页全局分类）。
	if rec := put(`{"items":[{"configId":"cfg-a","group":"nope"}]}`); rec.Code != http.StatusBadRequest {
		t.Fatalf("未知分类应 400，实际 %d", rec.Code)
	}
	if rec := put(`{"items":[{"configId":"cfg-b","group":"slot"}]}`); rec.Code != http.StatusOK {
		t.Fatalf("Instant 箱也应可归类：%s", rec.Body.String())
	}
	if rec := put(`{"items":[{"configId":"no-such-box","group":"slot"}]}`); rec.Code != http.StatusBadRequest {
		t.Fatalf("非配置 id 应 400，实际 %d", rec.Code)
	}

	// 文件落盘且含分类表。
	raw, err := os.ReadFile(filepath.Join(root, "server/box_sources.json"))
	if err != nil {
		t.Fatalf("box_sources.json 未写入：%v", err)
	}
	var file map[string]any
	if err := json.Unmarshal(raw, &file); err != nil {
		t.Fatal(err)
	}
	if _, ok := file["categories"]; !ok {
		t.Fatalf("文件应含 categories：%s", string(raw))
	}
}

// 分类内箱子顺序：写入后读回必须按给的字面顺序，且没进顺序表的箱子
// 排在已排好的之后（新增箱子不能打乱用户已排的部分）。
func TestBoxOrderRoundTrip(t *testing.T) {
	root := boxFixture(t)
	// 夹具默认只有 cfg-a(slot) 与 cfg-b(instant)，分属不同分类，排不了序。
	// 补一个同属 slot 的 cfg-c，才测得到「同分类内换序」。
	boxPath := filepath.Join(root, "server/box_data.json")
	raw, err := os.ReadFile(boxPath)
	if err != nil {
		t.Fatal(err)
	}
	var doc map[string]any
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatal(err)
	}
	boxMap := doc["boxes"].(map[string]any)
	boxMap["cfg-c"] = map[string]any{
		"name": "GachaBox_C", "openType": 0, "hoursToOpen": 1, "slots": 1,
		"levels": []any{map[string]any{"totalCards": 1, "priceGems": 10}},
	}
	out, err := json.Marshal(doc)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(boxPath, out, 0o644); err != nil {
		t.Fatal(err)
	}

	srv := &Server{Root: root, Game: game.MustNew(filepath.Join(root, "server"), filepath.Join(root, "server/saves"))}

	get := func() ([]boxSourceItem, map[string][]string) {
		req := httptest.NewRequest(http.MethodGet, "/api/boxes/sources", nil)
		rec := httptest.NewRecorder()
		srv.Handler().ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("读取失败 %d", rec.Code)
		}
		var out boxSourcesView
		decodeData(t, rec.Body.Bytes(), &out)
		return out.Boxes, out.BoxOrder
	}

	boxes, _ := get()
	if len(boxes) < 2 {
		t.Skip("夹具箱子不足两个")
	}
	// 取两个真实归属于同一分类的箱子。
	byGroup := map[string][]string{}
	for _, b := range boxes {
		byGroup[b.Group] = append(byGroup[b.Group], b.ConfigID)
	}
	var catKey, ids string
	for k, v := range byGroup {
		if len(v) >= 2 {
			catKey, ids = k, v[0]
			break
		}
	}
	if catKey == "" {
		t.Skip("夹具里没有同分类的两个箱子")
	}
	target := ""
	for _, id := range byGroup[catKey] {
		if id != ids {
			target = id
			break
		}
	}

	// 把第二个排到第一个前面。
	body := `{"boxOrder":{"category":"` + catKey + `","ids":["` + target + `","` + ids + `"]}}`
	req := httptest.NewRequest(http.MethodPut, "/api/boxes/sources", bytes.NewReader([]byte(body)))
	rec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("写顺序失败 %d：%s", rec.Code, rec.Body.String())
	}

	boxes2, order2 := get()
	if got := order2[catKey]; len(got) != 2 || got[0] != target || got[1] != ids {
		t.Fatalf("顺序未落盘：%+v", got)
	}
	// 读回的 boxes 也必须按新顺序排列（前端直接用它渲染）。
	var seen []string
	for _, b := range boxes2 {
		if b.Group == catKey {
			seen = append(seen, b.ConfigID)
		}
	}
	if len(seen) >= 2 && (seen[0] != target || seen[1] != ids) {
		t.Fatalf("boxes 未按新顺序返回：%v", seen)
	}
}

// /api/boxes 的 catalog（「加入手提箱」下拉的数据源）必须与看板同序：
// 拖过分类内顺序后，下拉里同一分类的箱子也要按那个顺序排，
// 否则看板排好的顺序到玩家存档页就退回中文名排序。
func TestBoxCatalogFollowsBoxOrder(t *testing.T) {
	root := boxFixture(t)
	// 补一个同属 slot 的箱子，才排得出「同分类内换序」。
	boxPath := filepath.Join(root, "server/box_data.json")
	raw, err := os.ReadFile(boxPath)
	if err != nil {
		t.Fatal(err)
	}
	var doc map[string]any
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatal(err)
	}
	boxMap := doc["boxes"].(map[string]any)
	boxMap["cfg-c"] = map[string]any{
		"name": "GachaBox_A", "openType": 0, "hoursToOpen": 1, "slots": 1,
		"levels": []any{map[string]any{"totalCards": 1, "priceGems": 10}},
	}
	out, err := json.Marshal(doc)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(boxPath, out, 0o644); err != nil {
		t.Fatal(err)
	}

	srv := &Server{Root: root, Game: game.MustNew(filepath.Join(root, "server"), filepath.Join(root, "server/saves"))}

	// 直接把顺序写进 box_sources.json：这是面板拖拽后落盘的真实形状，
	// 走 PUT 还得先造出同分类的两箱，等于把被测的排序和归类混在一起。
	if err := os.WriteFile(filepath.Join(root, "server/box_sources.json"), []byte(
		`{"categories":[{"key":"slot","label":"需解锁"},{"key":"instant","label":"立即打开"}],`+
			`"assignments":{},"boxOrder":{"slot":["cfg-c","cfg-a"]}}`), 0o644); err != nil {
		t.Fatal(err)
	}

	req := httptest.NewRequest(http.MethodGet, "/api/boxes", nil)
	rec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("读取箱子快照失败 %d", rec.Code)
	}
	var snap boxSnapshot
	decodeData(t, rec.Body.Bytes(), &snap)

	var slotIDs []string
	for _, it := range snap.Catalog {
		if it.SourceKey == "slot" {
			slotIDs = append(slotIDs, it.ConfigID)
		}
	}
	if len(slotIDs) < 2 {
		t.Fatalf("slot 分类应至少两个箱子，实际 %v", slotIDs)
	}
	if slotIDs[0] != "cfg-c" || slotIDs[1] != "cfg-a" {
		t.Fatalf("下拉顺序未跟随 boxOrder：%v", slotIDs)
	}
}

// 排进别的分类的箱子必须被拒绝：否则会出现「排了但看板上看不到」的幽灵条目。
func TestBoxOrderRejectsForeignBox(t *testing.T) {
	root := boxFixture(t)
	srv := &Server{Root: root, Game: game.MustNew(filepath.Join(root, "server"), filepath.Join(root, "server/saves"))}

	body := `{"boxOrder":{"category":"shop","ids":["cfg-a"]}}`
	req := httptest.NewRequest(http.MethodPut, "/api/boxes/sources", bytes.NewReader([]byte(body)))
	rec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, req)
	// cfg-a 是 slot 型箱子，放进 shop 应当 400。
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("跨分类排序应 400，实际 %d：%s", rec.Code, rec.Body.String())
	}
}
