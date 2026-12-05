// 本文件锁定营地尸群「组成合法性」的判定口径。
//
// 判定原本只藏在 EnsureRaidHordeCount 内部，面板看不到；暴露成
// RaidHordeLegality 之后规则就有了第二个调用者，必须用测试钉住：
// 面板说「合法」而服务端下一轮把尸群推翻重排，是这次改动最容易出的事故。
//
// 两个夹具上的坑（都是实测踩到的）：
//   - 发行版 raidProtectionHours=0，用真实配置永远进不了保护期分支，
//     所以保护态必须走 storeWithProtection 改写配置。
//   - newRaidHorde 有夜间免袭击（23:00~08:00，本地时区），用真实时钟会在夜里
//     整片失败（补齐一只都生成不出来），所以统一用 storeWithProtection 的固定时钟。
//   - Island_1 除玩家营地外只有 2 个营地，构造 4 股时目标必须循环取：
//     判定只看目标是不是玩家营地，不要求目标彼此不同。
package game

import (
	"path/filepath"
	"testing"
	"time"
)

// hordeAt 造一条最小可用的尸群进度条目。
func hordeAt(id, kind, target string) map[string]any {
	return map[string]any{
		"id": id, "kind": kind, "spawn": "s", "target": target,
		"targetKind": "other", "hordeLevel": 1,
		"departureAt": 1000, "arrivalAt": 9999999999999,
	}
}

// hordesOf 把条目列表包成存档里的 raidHordes 数组。
func hordesOf(list ...map[string]any) []any {
	out := make([]any, 0, len(list))
	for _, h := range list {
		out = append(out, h)
	}
	return out
}

// legalityTarget 返回第 i 个「非玩家营地」目标（不够时循环）。
func legalityTarget(def map[string]any, i int) string {
	others := otherCamps(def)
	if len(others) == 0 {
		return ""
	}
	return others[i%len(others)]
}

// TestRaidHordeLegalityStates 覆盖非保护期的六种判定结果。
//
// Island_1 的 campHordeMaximumCount = 4，所以合法区间是 [2,4]。
func TestRaidHordeLegalityStates(t *testing.T) {
	g, _, _ := storeWithProtection(t, 0)
	def := islandDef(t, g)
	at := func(i int) string { return legalityTarget(def, i) }
	if at(0) == "" {
		t.Fatal("Island_1 没有其它营地，无法构造非玩家营地目标")
	}

	cases := []struct {
		name    string
		hordes  []map[string]any
		legal   bool
		issue   HordeLegalityIssue
		missing []string
		loot    int
		surv    int
	}{
		{
			name: "2 loot + 1 survivor 合法",
			hordes: []map[string]any{
				hordeAt("a", "loot", at(0)), hordeAt("b", "loot", at(1)),
				hordeAt("c", "survivor", at(2)),
			},
			legal: true, loot: 2, surv: 1,
		},
		{
			name: "2 loot + 2 survivor 合法",
			hordes: []map[string]any{
				hordeAt("a", "loot", at(0)), hordeAt("b", "loot", at(1)),
				hordeAt("c", "survivor", at(2)), hordeAt("d", "survivor", at(3)),
			},
			legal: true, loot: 2, surv: 2,
		},
		{
			name: "4 股全 loot：数量合法但缺 survivor",
			hordes: []map[string]any{
				hordeAt("a", "loot", at(0)), hordeAt("b", "loot", at(1)),
				hordeAt("c", "loot", at(2)), hordeAt("d", "loot", at(3)),
			},
			issue: HordeMissingKind, missing: []string{"survivor"}, loot: 4,
		},
		{
			name: "4 股全 survivor：缺 loot",
			hordes: []map[string]any{
				hordeAt("a", "survivor", at(0)), hordeAt("b", "survivor", at(1)),
				hordeAt("c", "survivor", at(2)), hordeAt("d", "survivor", at(3)),
			},
			issue: HordeMissingKind, missing: []string{"loot"}, surv: 4,
		},
		{
			name:   "剩 1 股：低于下限 2",
			hordes: []map[string]any{hordeAt("a", "loot", at(0))},
			issue:  HordeTooFew, loot: 1,
		},
		{
			name:   "一股都没有：低于下限",
			hordes: nil,
			issue:  HordeTooFew,
		},
		{
			name: "5 股：超过上限 4",
			hordes: []map[string]any{
				hordeAt("a", "loot", at(0)), hordeAt("b", "loot", at(1)),
				hordeAt("c", "survivor", at(2)), hordeAt("d", "survivor", at(3)),
				hordeAt("e", "survivor", at(0)),
			},
			issue: HordeTooMany, loot: 2, surv: 3,
		},
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			p := map[string]any{"raidHordes": hordesOf(c.hordes...)}

			got := g.RaidHordeLegality(Island1, p)
			if !got.Applicable {
				t.Fatal("Island_1 应适用营地尸群规则")
			}
			if got.Legal != c.legal {
				t.Fatalf("legal=%v want %v（issue=%q）", got.Legal, c.legal, got.Issue)
			}
			if got.Issue != c.issue {
				t.Fatalf("issue=%q want %q", got.Issue, c.issue)
			}
			if got.Count != len(c.hordes) || got.Loot != c.loot || got.Survivor != c.surv {
				t.Fatalf("count/loot/survivor=%d/%d/%d want %d/%d/%d",
					got.Count, got.Loot, got.Survivor, len(c.hordes), c.loot, c.surv)
			}
			if got.Minimum != 2 || got.Maximum != 4 {
				t.Fatalf("区间应为 [2,4]，实际 [%d,%d]", got.Minimum, got.Maximum)
			}
			if got.Protected {
				t.Fatal("raidProtectionHours=0 时不应判成保护期")
			}
			if len(got.MissingKinds) != len(c.missing) {
				t.Fatalf("missing=%v want %v", got.MissingKinds, c.missing)
			}
			for i := range c.missing {
				if got.MissingKinds[i] != c.missing[i] {
					t.Fatalf("missing=%v want %v", got.MissingKinds, c.missing)
				}
			}
		})
	}
}

// TestRaidHordeLegalityProtection 保护期内只认「恰好 1 股不攻打自己营地的 loot」。
//
// 保护期长短由 islands_config.json 决定（storeWithProtection 改写），
// 判定本身只看进度里的 raidBlockedUntil，所以可以直接构造保护态。
func TestRaidHordeLegalityProtection(t *testing.T) {
	g, _, now := storeWithProtection(t, 12)
	def := islandDef(t, g)
	ownCamp := str(def["campLocation"])
	at := func(i int) string { return legalityTarget(def, i) }

	// 保护期内 1 股 loot 且目标不是玩家营地：合法。
	p := map[string]any{
		"raidBlockedUntil": now.Add(6 * time.Hour).UnixMilli(),
		"raidHordes":       hordesOf(hordeAt("a", "loot", at(0))),
	}
	got := g.RaidHordeLegality(Island1, p)
	if !got.Protected {
		t.Fatal("raidBlockedUntil 在将来时应判为保护期")
	}
	if !got.Legal {
		t.Fatalf("保护期 1 股 loot 应合法，实际 issue=%q", got.Issue)
	}

	// 保护期内 1 股 loot 但目标就是玩家营地：非法。
	p["raidHordes"] = hordesOf(hordeAt("a", "loot", ownCamp))
	if got := g.RaidHordeLegality(Island1, p); got.Legal || got.Issue != HordeProtectedIllegal {
		t.Fatalf("保护期内攻打自己营地应判非法，实际 legal=%v issue=%q", got.Legal, got.Issue)
	}

	// 保护期内 2 股：非法（保护期只允许 1 股）。
	p["raidHordes"] = hordesOf(hordeAt("a", "loot", at(0)), hordeAt("b", "loot", at(1)))
	if got := g.RaidHordeLegality(Island1, p); got.Legal || got.Issue != HordeProtectedIllegal {
		t.Fatalf("保护期内 2 股应判非法，实际 legal=%v issue=%q", got.Legal, got.Issue)
	}
}

// TestRaidHordeLegalityTutorialNotApplicable 教程岛不套用营地尸群规则。
//
// 教程岛的尸群由 tutorialHordeStage 随任务推进，EnsureRaidHordeCount 本身
// 也会跳过它；判成「非法」只会让面板给出一个玩家无从下手的提示。
func TestRaidHordeLegalityTutorialNotApplicable(t *testing.T) {
	g, _, _ := storeWithProtection(t, 0)
	if _, ok := g.islandDefs()[TutorialIsland]; !ok {
		t.Skip("教程岛不在 islands.json 里")
	}
	got := g.RaidHordeLegality(TutorialIsland, map[string]any{})
	if got.Applicable {
		t.Fatal("教程岛应标记为不适用")
	}
	if !got.Legal {
		t.Fatal("不适用的岛不应被判成非法")
	}
}

// TestRaidHordeLegalityMatchesEnsure 判定与进岛检查同源：判定说非法时
// EnsureRaidHordeCount 必须真的去修，说合法时必须一股都不动。
//
// 这是本文件最重要的约束——两套规则各写一份，迟早给出相反结论。
func TestRaidHordeLegalityMatchesEnsure(t *testing.T) {
	g, _, now := storeWithProtection(t, 0)
	def := islandDef(t, g)
	at := func(i int) string { return legalityTarget(def, i) }
	future := now.Add(3 * time.Hour).UnixMilli()
	// 在途尸群（arrivalAt 在未来）：不会被到达处理删掉，数量只由补齐逻辑决定。
	atFuture := func(id, kind, target string) map[string]any {
		h := hordeAt(id, kind, target)
		h["arrivalAt"] = future
		h["departureAt"] = now.UnixMilli()
		return h
	}

	// 非法：只剩 1 股 loot。
	p := map[string]any{
		"survivors":  3,
		"raidHordes": hordesOf(atFuture("a", "loot", at(0))),
	}
	if err := writeMap(filepath.Join(g.SavesDir, "islands_progress.json"),
		map[string]any{Island1: p}); err != nil {
		t.Fatal(err)
	}
	if got := g.RaidHordeLegality(Island1, p); got.Legal {
		t.Fatalf("1 股应判非法，实际 issue=%q", got.Issue)
	}
	g.EnsureRaidHordeCount()
	after := obj(g.save("islands_progress.json")[Island1])
	if n := len(arr(after["raidHordes"])); n < 2 {
		t.Fatalf("进岛检查应把非法数量补齐到下限 2，实际 %d 股", n)
	}

	// 合法：2 loot + 1 survivor，进岛检查不得改动任何一条。
	ok := map[string]any{
		"survivors": 3,
		"raidHordes": hordesOf(
			atFuture("l1", "loot", at(0)),
			atFuture("l2", "loot", at(1)),
			atFuture("s1", "survivor", at(2)),
		),
	}
	if err := writeMap(filepath.Join(g.SavesDir, "islands_progress.json"),
		map[string]any{Island1: ok}); err != nil {
		t.Fatal(err)
	}
	if got := g.RaidHordeLegality(Island1, ok); !got.Legal {
		t.Fatalf("2+1 应判合法，实际 issue=%q", got.Issue)
	}
	g.EnsureRaidHordeCount()
	afterLegal := obj(g.save("islands_progress.json")[Island1])
	got := []string{}
	for _, v := range arr(afterLegal["raidHordes"]) {
		got = append(got, str(obj(v)["id"]))
	}
	want := []string{"l1", "l2", "s1"}
	if len(got) != len(want) {
		t.Fatalf("合法组成不应被改写，实际 %v want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("合法组成不应被改写，实际 %v want %v", got, want)
		}
	}
}
