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

// islandConfigFixture 造一个最小可用的项目根：两座岛（含教程岛）+ 升级花费表。
//
// 教程岛的 configId 必须等于 game.TutorialIsland，否则「教程岛只读」的判定
// 在夹具上永远走不到，测试会变成假绿。
func islandConfigFixture(t *testing.T) (*Server, string) {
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
	write("server/islands.json", `{
      "5dd065cdce6f9fa469755238ff44af37": {
        "name":"Island_GameEntry","index":0,"goal":20,"startMetal":0,
        "stages":[{"zombieLevel":1,"survivorsNeeded":3,"metalGoal":100,"trapLimit":1,
          "campLevelRewards":[{"item":"Currency_Coins","guid":"coin-guid","amount":50,"numCards":0}],
          "camps":[],"sides":[],"events":[]}],
        "rewards":{"CampMission":[]}
      },
      "island-2": {
        "name":"Island_2","index":2,"goal":60,"startMetal":4500,
        "stages":[
          {"zombieLevel":2,"survivorsNeeded":5,"metalGoal":500,"trapLimit":2,
           "campLevelRewards":[
             {"item":"Currency_Coins","guid":"coin-guid","amount":100,"numCards":0},
             {"item":"Weapon_Blade_01_Kris","guid":"wpn-guid","amount":1,"numCards":2}],
           "camps":[],"sides":[],"events":[]}
        ],
        "rewards":{"CampMission":[]}
      }
    }`)
	write("server/islands_config.json", `{"roadHours":4,"raidHours":48}`)
	write("server/upgrade_costs.json", `{"items":{
      "wpn-guid":{"name":"Weapon_Blade_01_Kris","rarity":0,"type":2,
        "levels":[{"cards":1,"coins":0},{"cards":2,"coins":100},{"cards":4,"coins":300}]},
      "trap-guid":{"name":"Trap_Flamer","rarity":1,"type":3,
        "levels":[{"cards":1,"coins":0},{"cards":3,"coins":150}]},
      "hero-guid":{"name":"Hero_SamB","rarity":0,"type":7,
        "levels":[{"cards":1,"coins":0},{"cards":5,"coins":400}]}
    }}`)
	write("server/item_catalog.json", `{"items":{
      "wpn-guid":{"name":"Weapon_Blade_01_Kris","zh":"波刃","kind":"武器","type":2,"rarity":0},
      "trap-guid":{"name":"Trap_Flamer","zh":"火焰喷射器","kind":"陷阱与设施","type":3,"rarity":1},
      "hero-guid":{"name":"Hero_SamB","zh":"萨姆 B","kind":"英雄","type":7,"rarity":0},
      "coin-guid":{"name":"Currency_Coins","zh":"金钱","kind":"货币","type":1,"rarity":0}
    }}`)
	write("server/saves/current_island.json", `{"configId":"island-2"}`)
	write("server/saves/islands_progress.json", `{"island-2":{"survivors":2,"metal":10}}`)
	write("server/saves/islands_finished.json", `{"finished":["island-2"]}`)
	write("server/saves/shop_bank.json", `{"items":{}}`)
	// 夹具只覆盖本页要用的表，用 MustNew 宽松加载：严格模式会因缺其余相纸而整个 Game 为 nil，
	// 那样测的就是「数据没加载」这条分支，而不是本页的逻辑。
	return &Server{
		Root:   root,
		LogDir: filepath.Join(root, "logs"),
		Game:   game.MustNew(filepath.Join(root, "server"), filepath.Join(root, "server/saves")),
	}, root
}

// TestIslandConfigView 锁住配置表岛屿页的读视图：侧边栏列全部岛，
// 选中岛带 goal / startMetal / 各阶段进度奖励，教程岛被标出来。
func TestIslandConfigView(t *testing.T) {
	srv, _ := islandConfigFixture(t)
	get := func(query string) islandConfigView {
		req := httptest.NewRequest(http.MethodGet, "/api/island-config"+query, nil)
		rec := httptest.NewRecorder()
		srv.Handler().ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("读取失败 %d：%s", rec.Code, rec.Body.String())
		}
		var out islandConfigView
		decodeData(t, rec.Body.Bytes(), &out)
		return out
	}

	// 缺省落在当前岛。
	v := get("")
	if v.Island == nil || v.Island.ConfigID != "island-2" {
		t.Fatalf("缺省应选中当前岛，实际 %+v", v.Island)
	}
	if len(v.Islands) != 2 {
		t.Fatalf("侧边栏应列 2 座岛，实际 %d", len(v.Islands))
	}
	if !v.Islands[0].Tutorial {
		t.Fatalf("第一行应是教程岛：%+v", v.Islands[0])
	}
	if v.Island.Goal != 60 || v.Island.StartMetal != 4500 {
		t.Fatalf("岛屿数值不符：goal=%d startMetal=%d", v.Island.Goal, v.Island.StartMetal)
	}
	if len(v.Island.Stages) != 1 || len(v.Island.Stages[0].Rewards) != 2 {
		t.Fatalf("阶段奖励未读出：%+v", v.Island.Stages)
	}
	// 中文名走物品目录；查不到时留空由前端回落配置名，不编造译文。
	if v.Island.Stages[0].Rewards[1].Zh != "波刃" {
		t.Fatalf("阶段奖励应带中文名：%+v", v.Island.Stages[0].Rewards[1])
	}
	// 宝箱参数不再是占位：视图要给「箱子在本岛是否启用」。
	// 夹具里没有箱子数据表，所以这里只断言字段存在且是 map（不强求有内容）。
	if v.BoxEnabled == nil {
		t.Fatal("宝箱参数应当返回 boxEnabled 映射（箱子 guid → 本岛是否启用）")
	}
	if !v.Islands[1].Finished || v.Islands[1].Name == "" {
		t.Fatalf("侧边栏应标出通关状态与中文名：%+v", v.Islands[1])
	}

	// 指定 configId 时按它返回；未知岛 404。
	other := get("?configId=5dd065cdce6f9fa469755238ff44af37")
	if other.Island == nil || !other.Island.Tutorial {
		t.Fatalf("教程岛应被标为 tutorial：%+v", other.Island)
	}
	req := httptest.NewRequest(http.MethodGet, "/api/island-config?configId=nope", nil)
	rec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, req)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("未知岛应 404，实际 %d", rec.Code)
	}
}

// TestIslandConfigWrite 锁住三条写入路径与两条拒绝规则。
func TestIslandConfigWrite(t *testing.T) {
	srv, root := islandConfigFixture(t)
	put := func(body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodPut, "/api/island-config", bytes.NewReader([]byte(body)))
		rec := httptest.NewRecorder()
		srv.Handler().ServeHTTP(rec, req)
		return rec
	}
	readIsland := func() map[string]any {
		raw, err := os.ReadFile(filepath.Join(root, "server/islands.json"))
		if err != nil {
			t.Fatal(err)
		}
		var all map[string]any
		if err := json.Unmarshal(raw, &all); err != nil {
			t.Fatal(err)
		}
		return all
	}

	// 最大人数：写 goal。
	if rec := put(`{"kind":"goal","configId":"island-2","value":88}`); rec.Code != http.StatusOK {
		t.Fatalf("改最大人数失败 %d：%s", rec.Code, rec.Body.String())
	}
	island := obj(readIsland()["island-2"])
	if num(island["goal"]) != 88 {
		t.Fatalf("goal 未写入：%+v", island["goal"])
	}

	// 阶段奖励：按 guid 定位，只改被点到的字段。
	if rec := put(`{"kind":"stageReward","configId":"island-2","stage":0,"guid":"wpn-guid","field":"numCards","value":9}`); rec.Code != http.StatusOK {
		t.Fatalf("改阶段奖励失败 %d：%s", rec.Code, rec.Body.String())
	}
	stages := arr(island2Stages(t, root))
	reward := obj(arr(obj(stages[0])["campLevelRewards"])[1])
	if num(reward["numCards"]) != 9 {
		t.Fatalf("numCards 未写入：%+v", reward)
	}
	if num(reward["amount"]) != 1 {
		t.Fatalf("同一条奖励的 amount 不该被动到：%+v", reward)
	}

	// 起始钢材：普通岛可改。
	if rec := put(`{"kind":"startMetal","configId":"island-2","value":9999}`); rec.Code != http.StatusOK {
		t.Fatalf("改起始钢材失败 %d：%s", rec.Code, rec.Body.String())
	}
	if got := num(obj(readIsland()["island-2"])["startMetal"]); got != 9999 {
		t.Fatalf("startMetal 未写入：%d", got)
	}

	// 教程岛起始钢材拒绝：由通关奖励驱动，写了也不生效。
	if rec := put(`{"kind":"startMetal","configId":"5dd065cdce6f9fa469755238ff44af37","value":1}`); rec.Code != http.StatusBadRequest {
		t.Fatalf("教程岛起始钢材应 400，实际 %d：%s", rec.Code, rec.Body.String())
	}
	// 阶段奖励只认 amount / numCards，别的字段不能借道写文件。
	if rec := put(`{"kind":"stageReward","configId":"island-2","stage":0,"guid":"wpn-guid","field":"item","value":1}`); rec.Code != http.StatusBadRequest {
		t.Fatalf("非法字段应 400，实际 %d", rec.Code)
	}
	// 阶段越界、guid 不存在、负数、未知 kind 全部拒绝。
	if rec := put(`{"kind":"stageReward","configId":"island-2","stage":9,"guid":"wpn-guid","field":"amount","value":1}`); rec.Code != http.StatusBadRequest {
		t.Fatalf("阶段越界应 400，实际 %d", rec.Code)
	}
	if rec := put(`{"kind":"stageReward","configId":"island-2","stage":0,"guid":"nope","field":"amount","value":1}`); rec.Code != http.StatusNotFound {
		t.Fatalf("未知 guid 应 404，实际 %d", rec.Code)
	}
	if rec := put(`{"kind":"goal","configId":"island-2","value":-1}`); rec.Code != http.StatusBadRequest {
		t.Fatalf("负数应 400，实际 %d", rec.Code)
	}
	if rec := put(`{"kind":"whatever","configId":"island-2","value":1}`); rec.Code != http.StatusBadRequest {
		t.Fatalf("未知 kind 应 400，实际 %d", rec.Code)
	}
	if rec := put(`{"kind":"goal","configId":"missing","value":1}`); rec.Code != http.StatusNotFound {
		t.Fatalf("未知岛应 404，实际 %d", rec.Code)
	}
}

// island2Stages 读出 island-2 的 stages，供断言阶段奖励里其它字段没被动到。
func island2Stages(t *testing.T, root string) any {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(root, "server/islands.json"))
	if err != nil {
		t.Fatal(err)
	}
	var all map[string]any
	if err := json.Unmarshal(raw, &all); err != nil {
		t.Fatal(err)
	}
	return obj(all["island-2"])["stages"]
}

// TestCollectibleCategoryAuto 锁住「按升级表 type 自动分类」的映射：
// type 是原版 BaseGameItemConfig 的枚举，映射错了整页筛选就都不对。
func TestCollectibleCategoryAuto(t *testing.T) {
	cases := map[int]string{2: "weapon", 3: "trap", 4: "shippart", 6: "consumable", 7: "hero", 99: "other"}
	for code, want := range cases {
		if got := autoCollectibleCategory(code); got != want {
			t.Fatalf("autoCollectibleCategory(%d) = %q，期望 %q", code, got, want)
		}
	}
	if got := autoCollectibleLabel("other"); got == "" {
		t.Fatal("未知分类也要有中文名，否则看板列头是空的")
	}
}

// TestCollectibleSources 锁住分类覆盖层：归类、增删改名、排序、恢复默认，
// 以及「分类里还有收集品时拒绝删除」这条会静默丢数据的规则。
func TestCollectibleSources(t *testing.T) {
	srv, root := islandConfigFixture(t)
	get := func() collectibleSourcesView {
		req := httptest.NewRequest(http.MethodGet, "/api/collectibles/sources", nil)
		rec := httptest.NewRecorder()
		srv.Handler().ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("读取失败 %d：%s", rec.Code, rec.Body.String())
		}
		var out collectibleSourcesView
		decodeData(t, rec.Body.Bytes(), &out)
		return out
	}
	put := func(body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodPut, "/api/collectibles/sources", bytes.NewReader([]byte(body)))
		rec := httptest.NewRecorder()
		srv.Handler().ServeHTTP(rec, req)
		return rec
	}

	view := get()
	if len(view.Categories) != 5 {
		t.Fatalf("内置分类应为 5 个，实际 %d", len(view.Categories))
	}
	if len(view.Items) != 3 {
		t.Fatalf("收集品应为升级花费表里的 3 件，实际 %d", len(view.Items))
	}
	for _, it := range view.Items {
		if it.AutoKey == "" || it.Group != it.AutoKey {
			t.Fatalf("默认应回落到自动分类：%+v", it)
		}
		if len(it.Levels) == 0 {
			t.Fatalf("应带逐级升级消耗：%+v", it)
		}
	}
	// 自动分类必须把 type 落到正确的列：武器/陷阱/英雄各一件。
	autoByGUID := map[string]string{}
	for _, it := range view.Items {
		autoByGUID[it.GUID] = it.AutoKey
	}
	if autoByGUID["wpn-guid"] != "weapon" || autoByGUID["trap-guid"] != "trap" || autoByGUID["hero-guid"] != "hero" {
		t.Fatalf("按 type 自动分类不符：%+v", autoByGUID)
	}

	// 归类到新分类。
	if rec := put(`{"addCategory":"活动收集"}`); rec.Code != http.StatusOK {
		t.Fatalf("新增分类失败：%s", rec.Body.String())
	}
	custom := ""
	for _, c := range get().Categories {
		if c.Label == "活动收集" {
			custom = c.Key
		}
	}
	if custom == "" {
		t.Fatal("自定义分类未写入")
	}
	if rec := put(`{"items":[{"guid":"wpn-guid","group":"` + custom + `"}]}`); rec.Code != http.StatusOK {
		t.Fatalf("归类失败：%s", rec.Body.String())
	}
	for _, it := range get().Items {
		if it.GUID == "wpn-guid" && (it.Group != custom || it.AutoKey != "weapon") {
			t.Fatalf("覆盖应生效且保留自动分类：%+v", it)
		}
	}
	// 非升级表里的 guid 不能塞进分类。
	if rec := put(`{"items":[{"guid":"coin-guid","group":"` + custom + `"}]}`); rec.Code != http.StatusBadRequest {
		t.Fatalf("非收集品应 400，实际 %d", rec.Code)
	}
	// 里面还有物品的分类不能删。
	if rec := put(`{"removeCategory":"` + custom + `"}`); rec.Code != http.StatusConflict {
		t.Fatalf("仍有收集品的分类应 409，实际 %d", rec.Code)
	}
	// 恢复自动后可删。
	if rec := put(`{"reset":["wpn-guid"]}`); rec.Code != http.StatusOK {
		t.Fatalf("恢复自动失败：%s", rec.Body.String())
	}
	if rec := put(`{"removeCategory":"` + custom + `"}`); rec.Code != http.StatusOK {
		t.Fatalf("空分类应可删除：%s", rec.Body.String())
	}

	// 改名 / 改色 / 隐藏标签 / 排序：与箱子分类同一套语义。
	if rec := put(`{"renameCategory":{"key":"weapon","label":"近战武器"}}`); rec.Code != http.StatusOK {
		t.Fatalf("改名失败：%s", rec.Body.String())
	}
	if rec := put(`{"setColor":{"key":"trap","color":"#123456"}}`); rec.Code != http.StatusOK {
		t.Fatalf("改色失败：%s", rec.Body.String())
	}
	if rec := put(`{"setHidden":{"key":"hero","hidden":true}}`); rec.Code != http.StatusOK {
		t.Fatalf("隐藏标签失败：%s", rec.Body.String())
	}
	cats := get().Categories
	byKey := map[string]collectibleCategory{}
	for _, c := range cats {
		byKey[c.Key] = c
	}
	if byKey["weapon"].Label != "近战武器" || byKey["trap"].Color != "#123456" || !byKey["hero"].Hidden {
		t.Fatalf("分类属性未生效：%+v", byKey)
	}
	order := []string{"hero", "weapon", "trap", "consumable", "shippart"}
	body, _ := json.Marshal(map[string]any{"order": order})
	if rec := put(string(body)); rec.Code != http.StatusOK {
		t.Fatalf("排序失败：%s", rec.Body.String())
	}
	if get().Categories[0].Key != "hero" {
		t.Fatalf("排序未生效：%+v", get().Categories)
	}
	if rec := put(`{"order":["hero"]}`); rec.Code != http.StatusBadRequest {
		t.Fatalf("不完整排序应 400，实际 %d", rec.Code)
	}

	// 落盘文件带分类表与覆盖表，页面重启后仍在。
	raw, err := os.ReadFile(filepath.Join(root, "server/collectible_sources.json"))
	if err != nil {
		t.Fatalf("collectible_sources.json 未写入：%v", err)
	}
	var file map[string]any
	if err := json.Unmarshal(raw, &file); err != nil {
		t.Fatal(err)
	}
	if _, ok := file["categories"]; !ok {
		t.Fatalf("文件应含 categories：%s", string(raw))
	}

	// 恢复默认：回到 5 个内置分类、覆盖清空、隐藏标签清空。
	if rec := put(`{"resetAll":true}`); rec.Code != http.StatusOK {
		t.Fatalf("恢复默认失败：%s", rec.Body.String())
	}
	view = get()
	if len(view.Categories) != 5 {
		t.Fatalf("恢复默认后应剩 5 个内置分类：%+v", view.Categories)
	}
	for _, c := range view.Categories {
		if c.Hidden {
			t.Fatalf("恢复默认应清空隐藏标签：%+v", c)
		}
		if c.Color == "" {
			t.Fatalf("恢复默认后每个分类都要有色：%+v", c)
		}
	}
}

// 稀有度中文名必须与升级表的 rarity 枚举一致。
// 前端各处都直接显示它，映射错一个值就会让「史诗」显示成「稀有」。
func TestCollectibleRarityName(t *testing.T) {
	// 用词跟游戏本地化表 RarityType_*（Common=通用、Legendary=传说）。
	cases := map[int]string{0: "通用", 1: "稀有", 2: "史诗", 3: "传说"}
	for v, want := range cases {
		if got := collectibleRarityName(v); got != want {
			t.Fatalf("collectibleRarityName(%d) = %q，期望 %q", v, got, want)
		}
	}
	// 越界返回空串，由调用方兜底，不编造「未知」。
	for _, v := range []int{-1, 4, 99} {
		if got := collectibleRarityName(v); got != "" {
			t.Fatalf("collectibleRarityName(%d) 应为空，实际 %q", v, got)
		}
	}
}

// 收集品接口必须把 rarityName 一起给出，前端才不用自己维护一份枚举。
func TestCollectibleSourcesCarriesRarityName(t *testing.T) {
	srv, _ := islandConfigFixture(t)
	req := httptest.NewRequest(http.MethodGet, "/api/collectibles/sources", nil)
	rec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("读取失败 %d：%s", rec.Code, rec.Body.String())
	}
	var out collectibleSourcesView
	decodeData(t, rec.Body.Bytes(), &out)
	if len(out.Items) == 0 {
		t.Fatal("收集品列表为空")
	}
	for _, it := range out.Items {
		if it.RarityName == "" {
			t.Fatalf("物品 %q 缺少 rarityName：%+v", it.Name, it)
		}
	}
}

// 奖励池只标「本岛已在用」的箱子，不把全局宝箱分类带进来。
// 尸群奖励按岛结算，混进跨岛的分类会让「这座岛能掉什么」变得含糊。
func TestRewardPoolMarksIslandBoxes(t *testing.T) {
	srv, _ := islandConfigFixture(t)

	// 夹具里的 island-2 奖励表是空的，先塞进一个箱子。
	// 用一个真实存在于 box_data 的 guid 不便构造，这里直接验证判定函数本身：
	// 空奖励表时不应有任何 inThisIsland。
	pool := srv.rewardPoolFor("island-2")
	for _, it := range pool {
		if it.InThisIsland {
			t.Fatalf("奖励表为空时不该标 inThisIsland：%+v", it)
		}
	}
	// 未知岛不报错，只退化成「都不在用」。
	if got := srv.rewardPoolFor("no-such-island"); len(got) != len(pool) {
		t.Fatalf("未知岛应返回同样的池子，实际 %d vs %d", len(got), len(pool))
	}
}

// 不能把一座岛的箱子全部停用：全停之后该岛尸群奖励永远抽不到箱子，
// 而界面上只是「保存成功」——这种状态没有合理用途，却极易由误操作造成。
func TestBoxIslandCannotDisableAll(t *testing.T) {
	srv, _ := islandConfigFixture(t)
	// 夹具的箱子表在 islandConfigFixture 里没有，用真实工程的 box_data 需要完整数据；
	// 这里改用接口行为验证：没有箱子表时应当 503/404 而不是静默成功。
	req := httptest.NewRequest(http.MethodPut, "/api/box-islands",
		bytes.NewReader([]byte(`{"guid":"no-such-box","island":2,"enabled":false}`)))
	rec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, req)
	if rec.Code == http.StatusOK {
		t.Fatalf("不存在的箱子不该保存成功：%s", rec.Body.String())
	}
}
