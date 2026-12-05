// 本文件覆盖「配置表 · 岛屿」页新增的教程关卡掉落编辑能力。
//
// 需求（2026-11-29）：教程岛每个关卡（H01–H07）的掉落要能在面板里单独改，
// 布排参考「阶段奖励」。此前这些值硬编码在 game 包的两个 map 里
// （tutorialHordeMetals 与 tutorialFixedRewards），面板无从下手。
//
// 现在真值落在 server/islands.json 的 tutorialStages[]，
// 读视图 → tutorialStages[].rewards，写入 → kind=tutorialStageReward。
package panel

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"di7d/server/internal/game"
)

// writeFile 在测试根目录下写一个文件（自动建父目录）。
func writeFile(t *testing.T, root, rel, body string) {
	t.Helper()
	p := filepath.Join(root, rel)
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

// reloadGame 用改过的数据表重建 Game（islands.json 是启动时读入内存的）。
func reloadGame(t *testing.T, root string) *game.Store {
	t.Helper()
	return game.MustNew(filepath.Join(root, "server"), filepath.Join(root, "server/saves"))
}

// tutorialStageFixture 在最小可用的项目根上补一份带教程关卡的 islands.json。
//
// 复用 islandConfigFixture 的其他表，只把教程岛那段整体换掉——
// 本文件要验的是 tutorialStages 的读写，与升级花费/物品目录无关。
func tutorialStageFixture(t *testing.T) *Server {
	t.Helper()
	srv, root := islandConfigFixture(t)
	writeFile(t, root, "server/islands.json", `{
      "5dd065cdce6f9fa469755238ff44af37": {
        "name":"Island_GameEntry","index":0,"goal":3,"startMetal":4000,
        "campLocation":"camp-loc",
        "spawnLocations":["spawn-1"],
        "stages":[{"zombieLevel":1,"survivorsNeeded":0,"metalGoal":1,"trapLimit":6,
          "campLevelRewards":[{"item":"Currency_Coins","guid":"coin-guid","amount":250,"numCards":0}],
          "camps":[],"sides":[],"events":[]}],
        "tutorialStages":[
          {"horde":"horde-a79b32a4","name":"H01_Combat",
           "missionConfigId":"422d28e4d13f74b49b2323b43f5875ab",
           "roadPos":0.5,"hordeLevel":1,"mutationType":0,"seed":4101,
           "rewards":[{"item":"Currency_Metal","guid":"metal-guid","amount":900,"numCards":0}]},
          {"horde":"horde-h02","name":"H02_BuildAutoTurret",
           "missionConfigId":"a9877afc6c07d46a7a62fb88fbc335c7",
           "roadPos":0.5,"hordeLevel":1,"mutationType":0,"seed":4102,
           "rewards":[{"item":"Currency_Metal","guid":"metal-guid","amount":1000,"numCards":0},
                      {"item":"Currency_Coins","guid":"coin-guid","amount":50,"numCards":0}]},
          {"horde":"horde-h05","name":"H05_HardHorde",
           "missionConfigId":"1896b60a10c184839ae67eb4ba1f7cca",
           "roadPos":0.5,"hordeLevel":3,"mutationType":2,"seed":4105,
           "rewards":[{"item":"Currency_Coins","guid":"coin-guid","amount":65,"numCards":0}]}
        ],
        "rewards":{"CampMission":[]}
      },
      "32d076732bc8f2a4ea70fffb3bb9b936": {
        "name":"Island_1","index":1,"goal":7,"startMetal":3500,
        "stages":[{"zombieLevel":2,"survivorsNeeded":0,"metalGoal":500,"trapLimit":6,
          "campLevelRewards":[{"item":"Currency_Coins","guid":"coin-guid","amount":100,"numCards":0}],
          "camps":[],"sides":[],"events":[]}],
        "rewards":{"CampMission":[]}
      }
    }`)
	// 重载 Game，让新表生效。
	srv.Game = reloadGame(t, root)
	return srv
}

// TestIslandConfigTutorialStages 锁定教程岛视图里出现 H01–H07 的逐关奖励。
func TestIslandConfigTutorialStages(t *testing.T) {
	srv := tutorialStageFixture(t)

	get := func(q string) islandConfigView {
		req := httptest.NewRequest(http.MethodGet, "/api/island-config"+q, nil)
		rec := httptest.NewRecorder()
		srv.Handler().ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("读取失败 %d: %s", rec.Code, rec.Body.String())
		}
		var out islandConfigView
		decodeData(t, rec.Body.Bytes(), &out)
		return out
	}

	v := get("?configId=5dd065cdce6f9fa469755238ff44af37")
	if v.Island == nil || !v.Island.Tutorial {
		t.Fatal("教程岛应带 tutorial 标记")
	}
	if len(v.Island.TutorialStages) != 3 {
		t.Fatalf("教程关卡数=%d want 3（夹具里放了 3 关）", len(v.Island.TutorialStages))
	}
	// H01 只有金属那一条。
	if n := len(v.Island.TutorialStages[0].Rewards); n != 1 {
		t.Fatalf("H01 奖励条数=%d want 1", n)
	}
	if got := v.Island.TutorialStages[0].Horde; got != "horde-a79b32a4" {
		t.Fatalf("H01 horde=%q", got)
	}
	// 普通岛不该有教程关卡。
	v2 := get("?configId=32d076732bc8f2a4ea70fffb3bb9b936")
	if len(v2.Island.TutorialStages) != 0 {
		t.Fatalf("普通岛不该有教程关卡，实际 %d 个", len(v2.Island.TutorialStages))
	}
}

// TestIslandConfigTutorialStageWrite 锁定教程关卡奖励的写回。
func TestIslandConfigTutorialStageWrite(t *testing.T) {
	srv := tutorialStageFixture(t)

	body := `{"kind":"tutorialStageReward","configId":"5dd065cdce6f9fa469755238ff44af37",` +
		`"stage":0,"guid":"metal-guid","field":"amount","value":1234}`
	req := httptest.NewRequest(http.MethodPut, "/api/island-config", strings.NewReader(body))
	rec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("写教程关奖励 状态=%d body=%s", rec.Code, rec.Body.String())
	}

	// 再读一次确认落盘。
	r2 := httptest.NewRequest(http.MethodGet, "/api/island-config?configId=5dd065cdce6f9fa469755238ff44af37", nil)
	w2 := httptest.NewRecorder()
	srv.Handler().ServeHTTP(w2, r2)
	var out islandConfigView
	decodeData(t, w2.Body.Bytes(), &out)
	if got := out.Island.TutorialStages[0].Rewards[0].Amount; got != 1234 {
		t.Fatalf("H01 金属=%d want 1234", got)
	}

	// 非教程岛写教程关奖励必须拒绝。
	bad := `{"kind":"tutorialStageReward","configId":"32d076732bc8f2a4ea70fffb3bb9b936",` +
		`"stage":0,"guid":"metal-guid","field":"amount","value":1}`
	r3 := httptest.NewRequest(http.MethodPut, "/api/island-config", strings.NewReader(bad))
	w3 := httptest.NewRecorder()
	srv.Handler().ServeHTTP(w3, r3)
	if w3.Code != http.StatusBadRequest {
		t.Fatalf("非教程岛写教程关奖励应 400，实际 %d", w3.Code)
	}

	// 关卡越界必须拒绝。
	oob := `{"kind":"tutorialStageReward","configId":"5dd065cdce6f9fa469755238ff44af37",` +
		`"stage":99,"guid":"metal-guid","field":"amount","value":1}`
	r4 := httptest.NewRequest(http.MethodPut, "/api/island-config", strings.NewReader(oob))
	w4 := httptest.NewRecorder()
	srv.Handler().ServeHTTP(w4, r4)
	if w4.Code != http.StatusBadRequest {
		t.Fatalf("关卡越界应 400，实际 %d", w4.Code)
	}
}
