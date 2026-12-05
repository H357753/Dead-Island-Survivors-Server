package panel

import (
	"os"
	"path/filepath"
	"testing"
)

// TestCurrentIslandDefaultsToTutorial 锁定「当前岛」缺省值必须与服务端一致。
//
// 事故（2026-11-29 用户截图）：全新账号或刚重置存档时，存档里没有
// current_island.json，面板 side bar 把「死亡岛」(Island_1) 标成「当前」，
// 而玩家其实站在教程岛（新希望）——游戏端 game.Store.CurrentIsland() 在
// 文件缺失时回落到 TutorialIsland，面板却回落到了 island1。
//
// 「当前岛」是配置表选中页、档案页、存档编辑、商店账本共同的锚点，
// 这里错一个默认值，上面每一页都会对着错误的岛显示数据。
func TestCurrentIslandDefaultsToTutorial(t *testing.T) {
	root := t.TempDir()
	saves := filepath.Join(root, "server", "saves")
	if err := os.MkdirAll(saves, 0o755); err != nil {
		t.Fatal(err)
	}
	// 故意不建 current_island.json：模拟全新账号 / 刚清空存档。
	s := &Server{Root: root}

	if got := s.currentIslandID(); got != tutorialIsland {
		t.Fatalf("缺省当前岛=%q want 教程岛 %q（必须与 game.CurrentIsland 同口径）",
			got, tutorialIsland)
	}

	// 有文件时以文件为准，且教程岛/普通岛都要能读出来。
	for _, want := range []string{tutorialIsland, island1} {
		if err := os.WriteFile(filepath.Join(saves, "current_island.json"),
			[]byte(`{"configId":"`+want+`"}`), 0o644); err != nil {
			t.Fatal(err)
		}
		if got := s.currentIslandID(); got != want {
			t.Fatalf("当前岛=%q want %q", got, want)
		}
	}
}

// TestIslandConfigMarksTutorialAsCurrent 锁定配置表页在缺省情况下
// 把教程岛标为「当前」，而不是 Island_1。
func TestIslandConfigMarksTutorialAsCurrent(t *testing.T) {
	srv, root := islandConfigFixture(t)
	// 删掉夹具里的 current_island.json，回到"全新账号"状态。
	if err := os.Remove(filepath.Join(root, "server/saves/current_island.json")); err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}

	view, apiErr := srv.islandConfigViewOf(tutorialIsland)
	if apiErr != nil {
		t.Fatalf("读取教程岛配置失败：%s", apiErr.message)
	}
	if view.Current != tutorialIsland {
		t.Fatalf("视图 current=%q want 教程岛", view.Current)
	}
	if view.Island == nil || !view.Island.Current {
		t.Fatal("教程岛应被标为当前岛")
	}
	// 侧边栏里除教程岛外，其他岛都不能被标「当前」。
	for _, row := range view.Islands {
		if row.Current && row.ConfigID != tutorialIsland {
			t.Fatalf("%s 被误标为当前岛", row.Name)
		}
	}
}
