package game

import (
	"os"
	"path/filepath"
	"testing"

	"di7d/server/internal/jsonfile"
)

// 存档视图要能用真实岛屿定义把进度对上号，并且不因为读视图就触发迁移。
func TestIslandProgressViews(t *testing.T) {
	root := "../../../server"
	if _, err := os.Stat(filepath.Join(root, "islands.json")); err != nil {
		t.Skip("workspace server data not available")
	}
	saves := t.TempDir()
	write := func(name string, v any) {
		if err := jsonfile.Write(filepath.Join(saves, name), v); err != nil {
			t.Fatal(err)
		}
	}
	write("current_island.json", map[string]any{"configId": Island1})
	write("islands_progress.json", map[string]any{
		Island1: map[string]any{
			"survivors": 5.0, "survivorsPeak": 7.0, "metal": 300.0,
			"schemaVersion": 5.0, "raidHordes": []any{},
			"eventLog": []any{map[string]any{"id": "e1"}},
		},
	})
	write("shop_bank.json", map[string]any{"coins": 10.0, "gems": 2.0, "items": map[string]any{
		SurvivorsGUID: map[string]any{"amount": 5.0},
		HeroGUID:      map[string]any{"amount": 0.0, "cards": 12.0, "level": 2.0},
	}})

	s := MustNew(root, saves)
	views := s.IslandProgressViews()
	if len(views) != len(s.Data.Islands) {
		t.Fatalf("岛屿数 %d，期望 %d", len(views), len(s.Data.Islands))
	}
	for i := 1; i < len(views); i++ {
		if views[i-1].Index > views[i].Index {
			t.Fatalf("没有按岛序排列：%d 在 %d 前", views[i-1].Index, views[i].Index)
		}
	}

	var island1 *IslandProgressView
	for i := range views {
		if views[i].ConfigID == Island1 {
			island1 = &views[i]
		}
	}
	if island1 == nil {
		t.Fatal("找不到 Island_1")
	}
	if island1.Name != "Island_1" || island1.Survivors != 5 || island1.Metal != 300 {
		t.Fatalf("视图字段不对：%+v", island1)
	}
	// 读视图不能顺手升级存档版本
	if island1.SchemaVersion != 5 {
		t.Fatalf("schemaVersion 被改成 %d，读视图不应触发迁移", island1.SchemaVersion)
	}
	if island1.EventCount != 1 {
		t.Fatalf("事件数 %d，期望 1", island1.EventCount)
	}

	bank := s.Bank()
	if bank.Coins != 10 || bank.Gems != 2 {
		t.Fatalf("货币不对：%+v", bank)
	}
	var survivors, hero *BankItemView
	for i := range bank.Items {
		switch bank.Items[i].GUID {
		case SurvivorsGUID:
			survivors = &bank.Items[i]
		case HeroGUID:
			hero = &bank.Items[i]
		}
	}
	if survivors == nil || survivors.Name != "Currency_Survivors" || survivors.Kind != "货币" {
		t.Fatalf("幸存者库存条目不对：%+v", survivors)
	}
	if hero == nil || hero.Name != "Hero_SamB" || hero.Kind != "英雄" || hero.Cards != 12 {
		t.Fatalf("英雄条目不对：%+v", hero)
	}
}
