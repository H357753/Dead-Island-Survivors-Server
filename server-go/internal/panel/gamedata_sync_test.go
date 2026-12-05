// 同步链路的单元测试只覆盖纯判定逻辑：变更识别、脚本编排、首次基线。
// 真正的构建与 adb 推送要靠设备与 UnityPy，放进手工验证，不塞进 go test。
package panel

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func newSyncTestServer(t *testing.T) *Server {
	t.Helper()
	root := t.TempDir()
	s := &Server{Root: root}
	s.gdata = newGamedataSync(s)
	return s
}

func writeSyncTestFile(t *testing.T, root, rel, body string) {
	t.Helper()
	p := filepath.Join(root, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatalf("建目录失败：%v", err)
	}
	if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
		t.Fatalf("写文件失败：%v", err)
	}
}

// 首次运行不构建：否则面板一启动就会重建 15MB 产物、推送并踢掉客户端。
func TestFirstRunRecordsBaselineWithoutBuilding(t *testing.T) {
	s := newSyncTestServer(t)
	writeSyncTestFile(t, s.Root, "server/islands.json", `{"island1":{"startMetal":3500}}`)

	res, err := s.runGamedataSync(gamedataSyncRequest{
		Build: boolPtr(false), Push: boolPtr(false),
		Restart: boolPtr(false), ColdStart: boolPtr(false),
	})
	if err != nil {
		t.Fatalf("首次运行不应报错：%v", err)
	}
	if !res.Skipped {
		t.Fatalf("首次运行应跳过构建，得到 %+v", res)
	}
	if s.gdata.snapshot().At == "" {
		t.Fatal("首次运行必须写回基线时间，否则下一轮会再次全量构建")
	}
}

func TestDetectGamedataChangesNoOp(t *testing.T) {
	s := newSyncTestServer(t)
	writeSyncTestFile(t, s.Root, "server/islands.json", `{"island1":{"startMetal":3500}}`)
	writeSyncTestFile(t, s.Root, "gamedata/src/camp2.json", `{"base":{}}`)
	s.gdata.recordAfterRun(defaultSyncTargets(), fileSig{}, nil)

	build, server, names := s.detectGamedataChanges(s.gdata.snapshot(), nil, false)
	if len(build) != 0 || len(server) != 0 || len(names) != 0 {
		t.Fatalf("内容未变时不应识别出改动：build=%v server=%v names=%v", build, server, names)
	}
}

func TestDetectGamedataChangesBuildTable(t *testing.T) {
	s := newSyncTestServer(t)
	writeSyncTestFile(t, s.Root, "server/islands.json", `{"island1":{"startMetal":3500}}`)
	s.gdata.recordAfterRun(defaultSyncTargets(), fileSig{}, nil)

	writeSyncTestFile(t, s.Root, "server/islands.json", `{"island1":{"startMetal":35000}}`)

	build, _, names := s.detectGamedataChanges(s.gdata.snapshot(), nil, false)
	if len(build) != 1 || build[0].Path != "server/islands.json" {
		t.Fatalf("应识别出 islands.json 需要进客户端资产：build=%v", build)
	}
	if len(names) != 1 || names[0] != "server/islands.json" {
		t.Fatalf("变更清单不对：%v", names)
	}
}

// mtime 被触碰但内容没变（编辑器保存、备份脚本）不该触发一次 15MB 重建。
func TestDetectGamedataChangesIgnoresTouchOnly(t *testing.T) {
	s := newSyncTestServer(t)
	writeSyncTestFile(t, s.Root, "server/islands.json", `{"island1":{"startMetal":3500}}`)
	s.gdata.recordAfterRun(defaultSyncTargets(), fileSig{}, nil)

	// 只改 mtime，不动内容。
	p := filepath.Join(s.Root, "server", "islands.json")
	fi, err := os.Stat(p)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(p, fi.ModTime().Add(3_000_000_000), fi.ModTime().Add(3_000_000_000)); err != nil {
		t.Fatal(err)
	}

	build, _, names := s.detectGamedataChanges(s.gdata.snapshot(), nil, false)
	if len(build) != 0 || len(names) != 0 {
		t.Fatalf("只触碰 mtime 不应识别出改动：build=%v names=%v", build, names)
	}
}

func TestDetectGamedataChangesServerOnly(t *testing.T) {
	s := newSyncTestServer(t)
	writeSyncTestFile(t, s.Root, "server/islands_config.json", `{"raidHours":6}`)
	s.gdata.recordAfterRun(defaultSyncTargets(), fileSig{}, nil)

	writeSyncTestFile(t, s.Root, "server/islands_config.json", `{"raidHours":12}`)

	build, server, _ := s.detectGamedataChanges(s.gdata.snapshot(), nil, false)
	if len(build) != 0 {
		t.Fatalf("纯服务端表不该进客户端资产：%v", build)
	}
	if len(server) != 1 || server[0].Path != "server/islands_config.json" {
		t.Fatalf("应识别出只重启服务端的表：%v", server)
	}
}

// allExists 是「所有源文件都在」的存在性回调。
func allExists(string) bool { return true }

// TestPlanBuildScriptsRebuildOrder 校验「整包重建要按 Stage 重跑全部补丁」这条规则。
//
// 现状：defaultSyncTargets() 里**没有** Stage 0（camp2.json 已移除，整包重建方案停用），
// 所以即使传入一个 Stage 0 目标，重跑集合里也不含 build_gamedata.py——
// 这正是想要的行为：绝不能因为某个陈旧登记而重新执行整包重建。
// 这里锁定两点：① 补丁按 Stage 1 顺序全部重跑；② 不含已停用的整包重建脚本。
func TestPlanBuildScriptsRebuildOrder(t *testing.T) {
	got := planBuildScripts([]gamedataTarget{
		{Path: "gamedata/src/anything.json", Script: "tools/build_gamedata.py", Stage: 0},
	}, allExists)
	want := []string{
		"tools/patch_gamedata_start_metal.py",
		"tools/patch_gamedata_upgrade_costs.py",
	}
	if len(got) != len(want) {
		t.Fatalf("整包重建触发时应重跑全部补丁，得到 %v", got)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("脚本顺序不对：得到 %v，期望 %v", got, want)
		}
	}
	for _, s := range got {
		if s == "tools/build_gamedata.py" {
			t.Fatal("整包重建已停用（源文件 camp2.json 已删除），不能出现在构建计划里")
		}
	}
}

// TestPlanBuildScriptsSkipsMissingSource 锁定：源文件不存在的数据表不进构建计划。
//
// 事故（2026-11-29 用户反馈"同步到游戏失败"）：
// `gamedata/src/camp2.json` 已被移除，但 defaultSyncTargets() 仍把它登记为 Stage 0。
// 面板按钮传的是 {force: true}，force 会把它当成"变更"→ 执行 build_gamedata.py →
// 脚本第一行 json.load 该文件 → FileNotFoundError，整次同步失败。
// 普通同步因文件不存在被跳过，反而不报错，所以只有点按钮才会暴露。
//
// 双重防护：① 该目标已从 defaultSyncTargets() 移除；② 存在性检查兜住任何同类登记。
func TestPlanBuildScriptsSkipsMissingSource(t *testing.T) {
	changed := []gamedataTarget{
		{Path: "gamedata/src/camp2.json", Script: "tools/build_gamedata.py", Stage: 0},
	}
	// camp2.json 缺失，其余补丁源都在。
	exists := func(p string) bool { return p != "gamedata/src/camp2.json" }

	got := planBuildScripts(changed, exists)
	for _, s := range got {
		if s == "tools/build_gamedata.py" {
			t.Fatalf("源文件缺失时不能跑整包重建（脚本会 FileNotFoundError）：%v", got)
		}
	}
	// Stage 1 的补丁源都在，必须保留（整包重建触发时会重跑全部补丁）。
	if len(got) != 2 {
		t.Fatalf("应只保留两个补丁脚本，得到 %v", got)
	}
}

// TestDefaultSyncTargetsHasNoMissingSource 锁定：登记项里不能有已删除的源文件。
//
// 这是上面那条事故的第一重防护：`gamedata/src/camp2.json` 已随整包重建方案移除，
// 若有人把它加回来，面板的强制同步会立刻坏掉。
func TestDefaultSyncTargetsHasNoMissingSource(t *testing.T) {
	for _, tg := range defaultSyncTargets() {
		if tg.Path == "gamedata/src/camp2.json" {
			t.Fatal("camp2.json 已删除，不能再登记为同步目标（force 同步会 FileNotFoundError）")
		}
	}
}

func TestPlanBuildScriptsPatchOnly(t *testing.T) {
	got := planBuildScripts([]gamedataTarget{
		{Path: "server/upgrade_costs.json", Script: "tools/patch_gamedata_upgrade_costs.py", Stage: 1},
	}, allExists)
	if len(got) != 1 || got[0] != "tools/patch_gamedata_upgrade_costs.py" {
		t.Fatalf("只改升级花费时不该跑整包重建：%v", got)
	}
}

func TestTargetMatches(t *testing.T) {
	target := gamedataTarget{Path: "server/islands.json"}
	cases := []struct {
		only []string
		want bool
	}{
		{[]string{"server/islands.json"}, true},
		{[]string{"islands.json"}, true},
		{[]string{" server/islands.json "}, true},
		{[]string{"upgrade_costs.json"}, false},
		{nil, true},
	}
	for _, c := range cases {
		if got := len(c.only) == 0 || targetMatches(target, c.only); got != c.want {
			t.Fatalf("targetMatches(%v)=%v，期望 %v", c.only, got, c.want)
		}
	}
}

// 设备探测必须带缓存：/api/gamedata/status 被每个配置表页面在 enter() 里 await，
// 每次真跑 adb 会让「打开页面」等上两秒（实测 2175ms）。
// 这里锁定两点：命中缓存不重复探测、force 时一定重新探测。
func TestDeviceProbeIsCached(t *testing.T) {
	s := newSyncTestServer(t)

	// 伪造一次已完成的探测结果，模拟「刚探测过」。
	s.gdata.deviceMu.Lock()
	s.gdata.deviceView = gamedataDeviceView{Path: deviceGamedataPath, Size: 12345, InSync: true}
	s.gdata.deviceAt = time.Now()
	s.gdata.deviceMu.Unlock()

	// 缓存有效期内不得再跑 adb：把 adb 路径指到一个不存在的文件，
	// 真去探测的话 Error 会变成「找不到 adb」。
	// tempdir 里天然没有 tools/platform-tools/adb.exe，探测必然失败

	got := s.gamedataDeviceViewCached(false)
	if got.Size != 12345 || !got.InSync {
		t.Fatalf("命中缓存时应返回缓存值，实际 %+v", got)
	}
	if got.Error != "" {
		t.Fatalf("命中缓存时不该重新探测（Error 非空说明又跑了 adb）：%+v", got)
	}

	// force=true 必须绕过缓存，重新探测（此时会失败，因为 adb 不存在）。
	forced := s.gamedataDeviceViewCached(true)
	if forced.Error == "" {
		t.Fatalf("force 时应重新探测，实际仍拿到缓存：%+v", forced)
	}
}

// 缓存过期后必须重新探测，否则设备插上后界面一直显示「未连接」。
func TestDeviceProbeExpires(t *testing.T) {
	s := newSyncTestServer(t)
	s.gdata.deviceMu.Lock()
	s.gdata.deviceView = gamedataDeviceView{Path: deviceGamedataPath, Size: 99}
	s.gdata.deviceAt = time.Now().Add(-2 * deviceProbeTTL)
	s.gdata.deviceMu.Unlock()
	// tempdir 里天然没有 tools/platform-tools/adb.exe，探测必然失败

	got := s.gamedataDeviceViewCached(false)
	if got.Size != 0 || got.Error == "" {
		t.Fatalf("缓存过期后应重新探测并失败，实际 %+v", got)
	}
}
