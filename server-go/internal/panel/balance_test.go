package panel

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
)

// balanceFixture 造一个只有升级花费表的项目根。
func balanceFixture(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	body := `{"_说明":"测试表","items":{
		"item-a":{"name":"Item_A","rarity":1,"type":2,"levels":[
			{"cards":1,"coins":0},{"cards":2,"coins":100},{"cards":4,"coins":300}]},
		"item-b":{"name":"Item_B","rarity":3,"type":7,"levels":[
			{"cards":1,"coins":0},{"cards":2,"coins":500}]}}}`
	p := filepath.Join(root, "server", "upgrade_costs.json")
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	return root
}

// TestBalanceBulkWrite 锁住批量改升级花费的行为：
// 一次写多格、只动提交的格子、路径不存在时拒绝且不落盘。
func TestBalanceBulkWrite(t *testing.T) {
	root := balanceFixture(t)
	srv := &Server{Root: root}
	do := func(body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodPut, "/api/balance", bytes.NewReader([]byte(body)))
		rec := httptest.NewRecorder()
		srv.Handler().ServeHTTP(rec, req)
		return rec
	}
	type level struct {
		Cards int `json:"cards"`
		Coins int `json:"coins"`
	}
	read := func() map[string]struct {
		Levels []level `json:"levels"`
	} {
		raw, err := os.ReadFile(filepath.Join(root, "server", "upgrade_costs.json"))
		if err != nil {
			t.Fatal(err)
		}
		var doc struct {
			Items map[string]struct {
				Levels []level `json:"levels"`
			} `json:"items"`
		}
		if err := json.Unmarshal(raw, &doc); err != nil {
			t.Fatal(err)
		}
		return doc.Items
	}

	// 两格一起写：只动提交的两格，其他级与 cards 保持原样。
	body := `{"kind":"upgradeBulk","cells":[` +
		`{"guid":"item-a","level":1,"coins":999},` +
		`{"guid":"item-b","level":1,"coins":7}]}`
	if rec := do(body); rec.Code != http.StatusOK {
		t.Fatalf("批量写入失败 %d：%s", rec.Code, rec.Body.String())
	}
	items := read()
	if items["item-a"].Levels[1].Coins != 999 {
		t.Fatalf("item-a 1 级金币应写成 999，实际 %d", items["item-a"].Levels[1].Coins)
	}
	if items["item-b"].Levels[1].Coins != 7 {
		t.Fatalf("item-b 1 级金币应写成 7，实际 %d", items["item-b"].Levels[1].Coins)
	}
	if items["item-a"].Levels[2].Coins != 300 {
		t.Fatalf("未提交的 2 级被改动：%d", items["item-a"].Levels[2].Coins)
	}
	if items["item-a"].Levels[1].Cards != 2 {
		t.Fatalf("卡数不应被批量改动：%d", items["item-a"].Levels[1].Cards)
	}

	// 非法请求必须整体拒绝，且不能留下半截写入。
	for _, bad := range []string{
		`{"kind":"upgradeBulk","cells":[]}`,
		`{"kind":"upgradeBulk","cells":[{"guid":"nope","level":1,"coins":1}]}`,
		`{"kind":"upgradeBulk","cells":[{"guid":"item-a","level":9,"coins":1}]}`,
		`{"kind":"upgradeBulk","cells":[{"guid":"","level":1,"coins":1}]}`,
		`{"kind":"upgradeBulk","cells":[{"guid":"item-a","level":1,"coins":-1}]}`,
	} {
		if rec := do(bad); rec.Code != http.StatusBadRequest {
			t.Fatalf("%s 应被拒绝，实际 %d：%s", bad, rec.Code, rec.Body.String())
		}
	}
	if got := read()["item-a"].Levels[1].Coins; got != 999 {
		t.Fatalf("被拒绝的请求改动了文件：item-a 1 级 = %d", got)
	}
}

// balanceBoxFixture 造一个只有宝箱表的项目根：box-a 有 2 档、box-b 是单档测试箱。
func balanceBoxFixture(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	body := `{"_说明":"测试表","boxes":{
		"box-a":{"name":"GachaBox_BoxCycle_Silver","openType":0,"hoursToOpen":3,"slots":2,"cardType":0,"levels":[
			{"totalCards":6,"priceGems":9999,"rarities":[{"rarity":1,"pct":0.2,"min":1,"max":2}],
			 "resources":[{"item":"Currency_Coins","guid":"coin-guid","min":340,"max":420}]},
			{"totalCards":8,"priceGems":9999,"rarities":[{"rarity":2,"pct":0.03,"min":1,"max":1}],
			 "resources":[{"item":"Currency_Coins","guid":"coin-guid","min":420,"max":520}]}]},
		"box-b":{"name":"GachaBox_Test_InstantOpening","openType":1,"hoursToOpen":0,"slots":1,"cardType":0,"levels":[
			{"totalCards":3,"priceGems":0,"rarities":[],"resources":[]}]}}}`
	p := filepath.Join(root, "server", "box_data.json")
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	return root
}

// boxDoc 是测试里读回 box_data.json 的最小结构。
type boxDoc struct {
	Boxes map[string]struct {
		Levels []struct {
			TotalCards int `json:"totalCards"`
			PriceGems  int `json:"priceGems"`
			Rarities   []struct {
				Pct float64 `json:"pct"`
				Max int     `json:"max"`
			} `json:"rarities"`
			Resources []struct {
				Min int `json:"min"`
				Max int `json:"max"`
			} `json:"resources"`
		} `json:"levels"`
	} `json:"boxes"`
}

func readBoxDoc(t *testing.T, root string) boxDoc {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(root, "server", "box_data.json"))
	if err != nil {
		t.Fatal(err)
	}
	var doc boxDoc
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatal(err)
	}
	return doc
}

// TestBalanceBoxRead 锁住读接口的矩阵形状：档位数、分组、测试条目标记。
func TestBalanceBoxRead(t *testing.T) {
	root := balanceBoxFixture(t)
	srv := &Server{Root: root}
	rec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/balance", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("读取失败 %d：%s", rec.Code, rec.Body.String())
	}
	var resp struct {
		Boxes []struct {
			GUID   string `json:"guid"`
			Name   string `json:"name"`
			Group  string `json:"group"`
			Noise  bool   `json:"noise"`
			Levels []struct {
				TotalCards int `json:"totalCards"`
				Resources  []struct {
					Max int `json:"max"`
				} `json:"resources"`
			} `json:"levels"`
		} `json:"boxes"`
	}
	decodeData(t, rec.Body.Bytes(), &resp)
	if len(resp.Boxes) != 2 {
		t.Fatalf("应返回 2 个箱子，实际 %d", len(resp.Boxes))
	}
	// 顺序由服务端定死：同组按配置名排，box-a 在 box-b 之前。
	if resp.Boxes[0].GUID != "box-a" || resp.Boxes[1].GUID != "box-b" {
		t.Fatalf("箱子顺序不对：%s, %s", resp.Boxes[0].GUID, resp.Boxes[1].GUID)
	}
	if got := len(resp.Boxes[0].Levels); got != 2 {
		t.Fatalf("box-a 应有 2 档，实际 %d", got)
	}
	if got := resp.Boxes[0].Levels[1].Resources[0].Max; got != 520 {
		t.Fatalf("box-a 第 1 档金币上限应为 520，实际 %d", got)
	}
	if resp.Boxes[0].Group != "循环箱" {
		t.Fatalf("box-a 分组应为循环箱，实际 %q", resp.Boxes[0].Group)
	}
	if !resp.Boxes[1].Noise {
		t.Fatal("GachaBox_Test_* 应标记为测试条目")
	}
}

// TestBalanceBoxCells 锁住宝箱数字的写入：只动提交的格子、整数与概率各自校验、
// 任何一格不合法都整体拒绝且不落盘。
func TestBalanceBoxCells(t *testing.T) {
	root := balanceBoxFixture(t)
	srv := &Server{Root: root}
	do := func(body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodPut, "/api/balance", bytes.NewReader([]byte(body)))
		rec := httptest.NewRecorder()
		srv.Handler().ServeHTTP(rec, req)
		return rec
	}

	body := `{"kind":"boxCellBulk","boxCells":[` +
		`{"guid":"box-a","level":1,"field":"totalCards","value":12},` +
		`{"guid":"box-a","level":1,"field":"resources.0.max","value":999},` +
		`{"guid":"box-a","level":1,"field":"rarities.0.pct","value":0.05}]}`
	if rec := do(body); rec.Code != http.StatusOK {
		t.Fatalf("写入失败 %d：%s", rec.Code, rec.Body.String())
	}
	doc := readBoxDoc(t, root)
	lv := doc.Boxes["box-a"].Levels[1]
	if lv.TotalCards != 12 {
		t.Fatalf("卡数应写成 12，实际 %d", lv.TotalCards)
	}
	if lv.Resources[0].Max != 999 {
		t.Fatalf("金币上限应写成 999，实际 %d", lv.Resources[0].Max)
	}
	if lv.Rarities[0].Pct != 0.05 {
		t.Fatalf("概率应写成 0.05，实际 %v", lv.Rarities[0].Pct)
	}
	// 未提交的字段与档位必须原样保留。
	if lv.Resources[0].Min != 420 {
		t.Fatalf("未提交的金币下限被改动：%d", lv.Resources[0].Min)
	}
	if doc.Boxes["box-a"].Levels[0].TotalCards != 6 {
		t.Fatalf("未提交的第 0 档被改动：%d", doc.Boxes["box-a"].Levels[0].TotalCards)
	}
	if doc.Boxes["box-b"].Levels[0].TotalCards != 3 {
		t.Fatalf("未提交的箱子被改动：%d", doc.Boxes["box-b"].Levels[0].TotalCards)
	}

	// 非法请求整体拒绝，文件保持上一次成功写入的状态。
	for _, bad := range []string{
		`{"kind":"boxCellBulk","boxCells":[]}`,
		`{"kind":"boxCellBulk","boxCells":[{"guid":"","level":0,"field":"totalCards","value":1}]}`,
		`{"kind":"boxCellBulk","boxCells":[{"guid":"box-a","level":-1,"field":"totalCards","value":1}]}`,
		`{"kind":"boxCellBulk","boxCells":[{"guid":"box-a","level":9,"field":"totalCards","value":1}]}`,
		`{"kind":"boxCellBulk","boxCells":[{"guid":"box-a","level":0,"field":"totalCards","value":8.5}]}`,
		`{"kind":"boxCellBulk","boxCells":[{"guid":"box-a","level":0,"field":"pools.0","value":1}]}`,
		`{"kind":"boxCellBulk","boxCells":[{"guid":"box-a","level":0,"field":"rarities.0.xxx","value":1}]}`,
		`{"kind":"boxCellBulk","boxCells":[{"guid":"box-a","level":0,"field":"rarities.0.pct","value":5}]}`,
		`{"kind":"boxCellBulk","boxCells":[{"guid":"box-a","level":0,"field":"resources.0.pct","value":0.5}]}`,
		`{"kind":"boxCellBulk","boxCells":[{"guid":"box-a","level":0,"field":"resources.9.min","value":1}]}`,
	} {
		if rec := do(bad); rec.Code != http.StatusBadRequest {
			t.Fatalf("%s 应被拒绝，实际 %d：%s", bad, rec.Code, rec.Body.String())
		}
	}
	if got := readBoxDoc(t, root).Boxes["box-a"].Levels[0].TotalCards; got != 6 {
		t.Fatalf("被拒绝的请求改动了文件：box-a 第 0 档卡数 = %d", got)
	}
}
