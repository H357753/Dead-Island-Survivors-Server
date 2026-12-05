package game

import (
	"path/filepath"
	"testing"
)

// 本文件覆盖岛屿进度宝箱（campLevelRewardsToCollect / collectMyCampLevelReward）。
//
// 事故：Go 版把 campLevelRewardsToCollect 写死成 []，领取路由回空奖励 ——
// 客户端进度条上的箱子永远点不开（第 2 个箱子看起来可领、点了没反应）。

// progressStore 用真实数据 + 固定幸存者数建一个当前在 Island_1 的 Store。
func progressStore(t *testing.T, survivors int) *Store {
	t.Helper()
	g := shopTestStore(t)
	if err := writeMap(filepath.Join(g.SavesDir, "islands_progress.json"), map[string]any{
		Island1: map[string]any{"metal": 3500, "survivors": survivors, "coins": 0},
	}); err != nil {
		t.Fatal(err)
	}
	return g
}

// TestCampRewardsToCollectGating 门槛是“下一阶段的 survivorsNeeded”。
func TestCampRewardsToCollectGating(t *testing.T) {
	cases := []struct {
		survivors int
		want      []string
	}{
		{0, nil},
		{1, nil},
		{2, []string{"clr-1-0-tier"}},
		{3, []string{"clr-1-0-tier"}},
		{4, []string{"clr-1-0-tier", "clr-1-1-tier"}},
	}
	for _, c := range cases {
		g := progressStore(t, c.survivors)
		got := []string{}
		for _, id := range g.newProfileView().campRewardsToCollect() {
			got = append(got, str(id))
		}
		if len(got) != len(c.want) {
			t.Fatalf("survivors=%d 待领=%v want %v", c.survivors, got, c.want)
		}
		for i := range c.want {
			if got[i] != c.want[i] {
				t.Fatalf("survivors=%d 待领=%v want %v", c.survivors, got, c.want)
			}
		}
	}
}

// TestCampRewardsCollectGrantsStage 领取一次性发完该阶段奖励，且过滤未解锁岛的卡。
func TestCampRewardsCollectGrantsStage(t *testing.T) {
	g := progressStore(t, 3)

	// 档案里要能看到待领 id，客户端才会自动领。
	prof := g.Profile()
	ids := arr(prof["campLevelRewardsToCollect"])
	if len(ids) != 1 || str(ids[0]) != "clr-1-0-tier" {
		t.Fatalf("profile.campLevelRewardsToCollect=%v", ids)
	}

	// 资产 stage0 的两条奖励都要发：Weapon_Blade_02 卡 x1 + 手雷卡 x4。
	// （曾经按 box_data.islandCards 过滤掉武器卡，箱子内容因此不全。）
	const blade = "ea25ce931e9a55b4a9f35a17d7a0a7fd"
	resp := g.CollectCampReward("clr-1-0-tier")
	if e := str(resp["error"]); e != "" {
		t.Fatalf("领取失败: %s", e)
	}
	rewards := arr(obj(resp["itemRewardResponse"])["rewardItems"])
	if len(rewards) != 2 {
		t.Fatalf("rewardItems=%v want 2 条（武器卡+手雷卡）", rewards)
	}
	got := map[string]int{}
	for _, rv := range rewards {
		e := obj(rv)
		got[str(e["itemConfigId"])] = num(e["numCards"])
	}
	if got[blade] != 1 || got[GrenadeGUID] != 4 {
		t.Fatalf("奖励不符: %v", got)
	}
	bank := obj(g.save("shop_bank.json")["items"])
	if cards := num(obj(bank[blade])["cards"]); cards != 1 {
		t.Fatalf("武器卡未入库: %d", cards)
	}
	if cards := num(obj(bank[GrenadeGUID])["cards"]); cards != 4 {
		t.Fatalf("手雷卡未入库: %d", cards)
	}
	// 领取后从待领列表消失，重复领取被拒。
	if after := arr(g.Profile()["campLevelRewardsToCollect"]); len(after) != 0 {
		t.Fatalf("领取后仍在待领列表: %v", after)
	}
	if e := str(g.CollectCampReward("clr-1-0-tier")["error"]); e == "" {
		t.Fatal("重复领取应报错")
	}
}

// TestCampRewardsSurviveRaid 被打死幸存者后，已解锁的箱子不能回锁，营地等级也不倒退。
func TestCampRewardsSurviveRaid(t *testing.T) {
	g := progressStore(t, 4)
	if err := writeMap(filepath.Join(g.SavesDir, "islands_progress.json"), map[string]any{
		Island1: map[string]any{"metal": 3500, "survivors": 2, "survivorsPeak": 4, "coins": 0},
	}); err != nil {
		t.Fatal(err)
	}
	ids := []string{}
	for _, id := range g.newProfileView().campRewardsToCollect() {
		ids = append(ids, str(id))
	}
	if len(ids) != 2 {
		t.Fatalf("袭击减员后待领=%v，应为两条（按达到过的最高人数）", ids)
	}
	if lv := g.newProfileView().campLevel(); lv != 3 {
		t.Fatalf("袭击减员后 campLevel=%d，应保持 3", lv)
	}
	if e := str(g.CollectCampReward("clr-1-1-tier")["error"]); e != "" {
		t.Fatalf("减员后仍应能领第 2 档: %s", e)
	}
}

// TestProcessWorldBumpsSurvivorsPeak 老存档没有 survivorsPeak 时，islands/my 会自动补记。
func TestProcessWorldBumpsSurvivorsPeak(t *testing.T) {
	g := progressStore(t, 3)
	g.Island()
	p := obj(g.save("islands_progress.json")[Island1])
	if got := num(p["survivorsPeak"]); got != 3 {
		t.Fatalf("survivorsPeak=%d want 3", got)
	}
}

// TestCampRewardsRejectUngatedAndForeign 未达成/别的岛/乱写的 id 一律拒绝。
func TestCampRewardsRejectUngatedAndForeign(t *testing.T) {
	g := progressStore(t, 3)
	for _, id := range []string{"clr-1-1-tier", "clr-0-0-tier", "clr-1-0-guid", "nonsense"} {
		if e := str(g.CollectCampReward(id)["error"]); e == "" {
			t.Fatalf("%s 应被拒绝", id)
		}
	}
	if len(arr(g.save("shop_bank.json")["items"])) != 0 {
		// 夹具里没有银行物品：被拒绝的领取不能写任何东西。
		t.Log("bank items:", g.save("shop_bank.json")["items"])
	}
}
