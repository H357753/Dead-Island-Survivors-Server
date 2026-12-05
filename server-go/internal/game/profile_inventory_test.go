package game

import (
	"encoding/json"
	"os"
	"testing"
)

// 本文件给 Profile 的账本逻辑补直接单测。
//
// 这些规则以前埋在 333 行的组装函数里，只能靠 HTTP 层间接覆盖；
// 拆成纯函数后可以在这里逐条断言，黄金样本继续负责“输出形状不变”。

func TestMissionCoinsThrough(t *testing.T) {
	cases := []struct {
		stage int
		want  int
	}{
		// 只结算“已完成阶段”的奖励，且阶段 1 本身没有金币奖励。
		{0, 0}, {1, 0}, {2, 0}, {3, 50},
		{5, 150},  // 50+50+50
		{7, 290},  // 再加 65+75
		{10, 365}, // 阶段 7 的 75 也算已完成
	}
	for _, c := range cases {
		if got := missionCoinsThrough(c.stage); got != c.want {
			t.Errorf("missionCoinsThrough(%d)=%d want %d", c.stage, got, c.want)
		}
	}
}

func TestCoinSourcesTotal(t *testing.T) {
	cases := []struct {
		name string
		in   coinSources
		want int
	}{
		{
			name: "教程岛无基础金币",
			in:   coinSources{Tutorial: true, BoxCoins: 75, IslandCoins: 10, BankCoins: 100},
			want: 185,
		},
		{
			name: "非教程岛有基础 50",
			in:   coinSources{BoxCoins: 75, IslandCoins: 10, BankCoins: 100},
			want: 235,
		},
		{
			// 金币**不按 stage 折算**：WinTutorial 已通过 grantRewards 把任务金币
			// 写进 shop_bank.coins，再折算一次就是发两遍。
			// 这里 145+10+100-40 = 215，不再额外加 missionCoinsThrough(7)=290。
			name: "任务奖励已在 bank 里，不重复折算",
			in:   coinSources{Tutorial: true, Stage: 7, BoxCoins: 145, IslandCoins: 10, BankCoins: 100, UpgradeSpent: 40},
			want: 215,
		},
		{
			name: "升级花费可以花光余额",
			in:   coinSources{BankCoins: 30, UpgradeSpent: 100},
			want: 0,
		},
		{
			name: "负余额夹到 0",
			in:   coinSources{Tutorial: true, BankCoins: -20},
			want: 0,
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := c.in.total(); got != c.want {
				t.Fatalf("total()=%d want %d", got, c.want)
			}
		})
	}
}

func TestInventoryMerge(t *testing.T) {
	inv := newInventory()
	inv.add("a", 1, 2, 1)
	inv.add("a", 3, 4, 5) // 等级取最大，数量/卡牌累加
	inv.add("", 9, 9, 9)  // 空 guid 忽略

	st, ok := inv.stack("a")
	if !ok {
		t.Fatal("缺少物品 a")
	}
	if st.level != 3 || st.amount != 6 || st.cards != 6 {
		t.Fatalf("a=%+v want level3 amount6 cards6", st)
	}

	// 升级只提升等级；扣卡牌下限为 0。
	inv.levelUp("a", 5)
	inv.levelUp("a", 2)
	inv.spendCards("a", 4)
	inv.spendCards("a", 99)
	st, _ = inv.stack("a")
	if st.level != 5 || st.cards != 0 {
		t.Fatalf("升级后 a=%+v want level5 cards0", st)
	}

	// 升级记录可以创建原本不存在的条目。
	inv.levelUp("b", 2)
	if st, ok := inv.stack("b"); !ok || st.level != 2 || st.amount != 0 {
		t.Fatalf("b=%+v ok=%v", st, ok)
	}

	// setAmount 只覆盖已存在条目，不凭空创建。
	inv.setAmount("a", 42)
	inv.setAmount("missing", 1)
	if st, _ := inv.stack("a"); st.amount != 42 {
		t.Fatalf("a.amount=%d want 42", st.amount)
	}
	if _, ok := inv.stack("missing"); ok {
		t.Fatal("setAmount 不应创建新条目")
	}
}

func TestInventoryList(t *testing.T) {
	inv := newInventory()
	inv.add("b", 0, 3, 0) // 等级 0 有卡牌？没有卡牌 → 保持 0
	inv.add("a", 0, 0, 2) // 有卡牌无等级 → 展示为 1 级
	inv.add("c", 2, 0, 0)

	got := inv.list()
	if len(got) != 3 {
		t.Fatalf("len=%d want 3", len(got))
	}
	order := []string{"a", "b", "c"}
	for i, want := range order {
		e := obj(got[i])
		if str(e["configId"]) != want {
			t.Fatalf("第 %d 项=%s want %s（应按 configId 排序）", i, str(e["configId"]), want)
		}
		if str(e["itemId"]) != want {
			t.Fatalf("itemId 应与 configId 相同: %v", e)
		}
	}
	if lv := num(obj(got[0])["level"]); lv != 1 {
		t.Fatalf("有卡牌无等级应展示为 1，得到 %d", lv)
	}
	if lv := num(obj(got[1])["level"]); lv != 0 {
		t.Fatalf("无卡牌无等级应保持 0，得到 %d", lv)
	}
	if c := num(obj(got[0])["cardsAmount"]); c != 2 {
		t.Fatalf("cardsAmount=%d want 2", c)
	}
}

// TestTutorialBoxRewardsRemoved 锁定"教程箱不再有第二本账"。
//
// 旧实现按 box_state.json 的 done 标记、用硬编码 Coin/Extra 往金币账本与背包
// 叠加一份，与 FinishBox 的真实结算重复。那些 Extra（宝石 5 / 喷火器 / 炮塔）
// 在 box_data 里根本不存在，是凭空多出来的物品。
// 现在教程箱的产出全部由 rollBoxRewards 在开箱时结算并入库。
func TestTutorialBoxRewardsRemoved(t *testing.T) {
	v := &profileView{}
	coins, extras := v.tutorialBoxRewards()
	if coins != 0 {
		t.Fatalf("coins=%d want 0（教程箱不再额外补金币）", coins)
	}
	if len(extras) != 0 {
		t.Fatalf("extras=%v want 空（教程箱不再凭空发宝石/卡牌）", extras)
	}
}

func TestTutorialSurvivors(t *testing.T) {
	cases := []struct{ stage, want int }{{0, 0}, {4, 0}, {5, 0}, {6, 1}, {7, 2}, {9, 4}}
	for _, c := range cases {
		v := &profileView{tutorial: true, stage: c.stage}
		if got := v.tutorialSurvivors(); got != c.want {
			t.Errorf("stage=%d survivors=%d want %d", c.stage, got, c.want)
		}
	}
}

func TestCampLevelAndGoal(t *testing.T) {
	def := map[string]any{
		"goal": 10,
		"stages": []any{
			map[string]any{"survivorsNeeded": 0},
			map[string]any{"survivorsNeeded": 2},
			map[string]any{"survivorsNeeded": 4},
		},
	}
	cases := []struct {
		survivors int
		campLevel int
		goal      float64
	}{
		{0, 1, 0},
		{1, 1, 0.1},
		{2, 2, 0.2},
		{4, 3, 0.4},
		{10, 3, 1}, // 目标封顶 1
		{11, 3, 1}, // 超目标仍为 1
		{3, 2, 0.3},
	}
	for _, c := range cases {
		v := &profileView{def: def, curProg: map[string]any{"survivors": c.survivors}}
		if got := v.campLevel(); got != c.campLevel {
			t.Errorf("survivors=%d campLevel=%d want %d", c.survivors, got, c.campLevel)
		}
		if got := v.islandGoalProgress(); got != c.goal {
			t.Errorf("survivors=%d goal=%v want %v", c.survivors, got, c.goal)
		}
	}

	// 教程岛不计算目标进度；campLevel 与原版同口径：
	// 按 tutorialSurvivorsFor(stage) 与 survivorsNeeded 门槛折算。
	// 原版教程岛只有 2 档 SpawnConfig（IslandSpawnConfig1.survivorsNeeded=0、
	// IslandSpawnConfig2.survivorsNeeded=1），所以下面用同样的两档 def。
	// 曾写成 stage>0 就返回 2，导致打完 H01 商店提前解锁
	// （GlobalTutorialConfig.ShopUnlockCampLevel=2）、教程模式在 UI 层被判为已结束。
	tutDef := map[string]any{
		"goal": 3,
		"stages": []any{
			map[string]any{"survivorsNeeded": 0},
			map[string]any{"survivorsNeeded": 1},
		},
	}
	tut := &profileView{tutorial: true, def: tutDef, curProg: map[string]any{"survivors": 99}}
	// 教程岛的进度必须按 tutorialSurvivorsFor(stage) 实算，不能恒为 0：
	// 恒 0 会让 IslandProgressUI 的进度条永远停在 0/3，
	// 即使 H05/H06/H07 各救出 1 人也不动（"胜利后幸存者数量未增加"）。
	// curProg["survivors"]=99 是故意放的干扰值——教程岛不读它。
	tut.stage = 0
	if got := tut.islandGoalProgress(); got != 0 {
		t.Fatalf("教程岛 stage=0 goal=%v want 0", got)
	}
	if got := tut.campLevel(); got != 1 {
		t.Fatalf("教程岛初始 campLevel=%d want 1", got)
	}
	// stage 1–5 还没救到人（tutorialSurvivorsFor 从 stage 5 之后才 +1），
	// campLevel 必须停在 1：商店与营地入口全程锁着，才是教程模式。
	for _, st := range []int{1, 2, 3, 4, 5} {
		tut.stage = st
		if got := tut.campLevel(); got != 1 {
			t.Fatalf("教程岛 stage=%d campLevel=%d want 1（救人前不该解锁商店）", st, got)
		}
		if got := tut.islandGoalProgress(); got != 0 {
			t.Fatalf("教程岛 stage=%d goal=%v want 0（还没救人）", st, got)
		}
	}
	// stage 6 起 tutorialSurvivorsFor 给 1 人，跨过第二档门槛 → 2 级；
	// 进度同步变成 1/3。
	for _, c := range []struct {
		stage int
		level int
		goal  float64
	}{
		{6, 2, 1.0 / 3.0},
		{7, 2, 2.0 / 3.0},
		{8, 2, 1.0}, // 3/3 封顶
	} {
		tut.stage = c.stage
		if got := tut.campLevel(); got != c.level {
			t.Fatalf("教程岛 stage=%d campLevel=%d want %d（已救人，第二档解锁）", c.stage, got, c.level)
		}
		if got := tut.islandGoalProgress(); got != c.goal {
			t.Fatalf("教程岛 stage=%d goal=%v want %v", c.stage, got, c.goal)
		}
	}
}

// TestProfileInventoryMatchesProfile 证明 profileInventory 与 Profile 的
// inventoryItems 完全同形——商店/营地改用它读取余额后，口径仍与档案一致。
func TestProfileInventoryMatchesProfile(t *testing.T) {
	root := "../../../server"
	if _, err := os.Stat(root); err != nil {
		t.Skip("workspace server data not available")
	}
	g := MustNew(root, goldenSaves(t))
	prof := g.Profile()
	inv := g.profileInventory()

	items := arr(prof["inventoryItems"])
	if len(items) != len(inv.byGUID) {
		t.Fatalf("档案 %d 项，账本 %d 项", len(items), len(inv.byGUID))
	}
	fields := []string{"level", "boostLevel", "configId", "itemId", "amount", "cardsAmount"}
	for _, v := range items {
		want := obj(v)
		guid := str(want["configId"])
		got := inv.itemMap(guid)
		if got == nil {
			t.Fatalf("账本缺少 %s", guid)
		}
		for _, key := range fields {
			if got[key] != want[key] {
				t.Fatalf("%s.%s=%v want %v", guid, key, got[key], want[key])
			}
		}
	}
}

// TestInventoryListIsJSONStable 确认背包条目能被客户端按字段名解析。
func TestInventoryListIsJSONStable(t *testing.T) {
	inv := newInventory()
	inv.add(CoinGUID, 0, 7, 0)
	b, err := json.Marshal(inv.list())
	if err != nil {
		t.Fatal(err)
	}
	var out []map[string]any
	if err := json.Unmarshal(b, &out); err != nil {
		t.Fatal(err)
	}
	if len(out) != 1 {
		t.Fatalf("len=%d", len(out))
	}
	for _, key := range []string{"level", "boostLevel", "configId", "itemId", "amount", "cardsAmount"} {
		if _, ok := out[0][key]; !ok {
			t.Fatalf("缺少字段 %s: %v", key, out[0])
		}
	}
}
