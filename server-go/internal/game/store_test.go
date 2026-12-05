// 本文件覆盖存档版本与迁移：旧存档读取时必须被就地升级，且不丢任何已有数据。
package game

import (
	"path/filepath"
	"testing"
)

// TestMigrateStampsVersion：v0 存档（无 schemaVersion）读入后带上当前版本。
func TestMigrateStampsVersion(t *testing.T) {
	p := map[string]any{"survivors": 3.0, "metal": 100.0, "raidHordes": []any{}}
	migrateIslandProgress(p)
	if got := num(p["schemaVersion"]); got != saveSchemaVersion {
		t.Fatalf("schemaVersion=%d want %d", got, saveSchemaVersion)
	}
}

// TestMigrateKeepsExistingData：升级不能改动业务数据。
func TestMigrateKeepsExistingData(t *testing.T) {
	horde := map[string]any{"id": "h1", "kind": "loot", "arrivalAt": 123.0}
	p := map[string]any{"survivors": 7.0, "metal": 42.0, "raidHordes": []any{horde}}
	migrateIslandProgress(p)
	if num(p["survivors"]) != 7 || num(p["metal"]) != 42 {
		t.Fatalf("升级改动了数值: %v", p)
	}
	list := arr(p["raidHordes"])
	if len(list) != 1 || str(obj(list[0])["id"]) != "h1" {
		t.Fatalf("升级改动了尸群列表: %v", p["raidHordes"])
	}
}

// TestMigrateFillsMissingFields：v0 缺字段时补默认值，不留下“字段不存在”的歧义。
// 空对象（未开始游戏的岛）不盖章，因此这里用一个已有其他字段的旧档。
func TestMigrateFillsMissingFields(t *testing.T) {
	p := map[string]any{"questStage": 2.0}
	migrateIslandProgress(p)
	if _, ok := p["survivors"]; !ok {
		t.Fatal("survivors 未补齐")
	}
	if _, ok := p["raidHordes"].([]any); !ok {
		t.Fatalf("raidHordes 类型=%T want []any", p["raidHordes"])
	}
}

// TestMigrateLeavesEmptyProgressUntouched：空对象代表"该岛还没开始"，
// 不能在读的时候凭空写进一个只有版本的骨架子，否则会被误判为已开局。
func TestMigrateLeavesEmptyProgressUntouched(t *testing.T) {
	p := map[string]any{}
	migrateIslandProgress(p)
	if len(p) != 0 {
		t.Fatalf("空存档被写入了字段: %v", p)
	}
}

// TestMigrateIsIdempotent：连续升级两次结果一致。
func TestMigrateIsIdempotent(t *testing.T) {
	p := map[string]any{"survivors": 1.0}
	migrateIslandProgress(p)
	first := len(p)
	migrateIslandProgress(p)
	if len(p) != first {
		t.Fatalf("重复升级改变了字段数量: %d -> %d", first, len(p))
	}
}

// TestSaveStampsVersion：写回时统一盖章，新档也带版本号。
func TestSaveStampsVersion(t *testing.T) {
	g := MustNew(t.TempDir(), t.TempDir())
	g.saveIslandProgress(Island1, map[string]any{"survivors": 2.0})

	raw := obj(g.save("islands_progress.json")[Island1])
	if got := num(raw["schemaVersion"]); got != saveSchemaVersion {
		t.Fatalf("落盘后的 schemaVersion=%d want %d", got, saveSchemaVersion)
	}
	if num(raw["survivors"]) != 2 {
		t.Fatalf("survivors=%v want 2", raw["survivors"])
	}
}

// TestLoadUpgradesLegacySave：从磁盘读旧档时，返回的对象已是当前版本。
func TestLoadUpgradesLegacySave(t *testing.T) {
	g := MustNew(t.TempDir(), t.TempDir())
	if err := writeMap(filepath.Join(g.SavesDir, "islands_progress.json"), map[string]any{
		Island1: map[string]any{"survivors": 5.0},
	}); err != nil {
		t.Fatal(err)
	}
	p := g.loadIslandProgress(Island1)
	if got := num(p["schemaVersion"]); got != saveSchemaVersion {
		t.Fatalf("schemaVersion=%d want %d", got, saveSchemaVersion)
	}
	if num(p["survivors"]) != 5 {
		t.Fatalf("survivors=%v want 5", p["survivors"])
	}
}

// TestLegacyCombinedDataStillLoads：拆分前只有 islands_data.json 的目录
// （例如旧备份、旧部署）仍能直接启动——data() 会就地拆分。
func TestLegacyCombinedDataStillLoads(t *testing.T) {
	dir := t.TempDir()
	if err := writeMap(filepath.Join(dir, "islands_data.json"), map[string]any{
		"raidHours": 12.0,
		"islands": map[string]any{
			Island1: map[string]any{"name": "Island_1"},
		},
	}); err != nil {
		t.Fatal(err)
	}
	g := MustNew(dir, t.TempDir())
	if got := g.config().RaidHours; got != 12 {
		t.Fatalf("raidHours=%d want 12（应从合并版读取）", got)
	}
	if got := str(obj(g.islandDefs()[Island1])["name"]); got != "Island_1" {
		t.Fatalf("islands 定义=%q want Island_1", got)
	}
}

// TestSplitFilesTakePrecedence：拆分后的文件存在时优先使用它们。
func TestSplitFilesTakePrecedence(t *testing.T) {
	dir := t.TempDir()
	if err := writeMap(filepath.Join(dir, "islands_data.json"), map[string]any{"raidHours": 12.0, "islands": map[string]any{}}); err != nil {
		t.Fatal(err)
	}
	if err := writeMap(filepath.Join(dir, "islands_config.json"), map[string]any{"raidHours": 48.0}); err != nil {
		t.Fatal(err)
	}
	g := MustNew(dir, t.TempDir())
	if got := g.config().RaidHours; got != 48 {
		t.Fatalf("raidHours=%d want 48（新文件优先）", got)
	}
}
