package native

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"di7d/server/internal/game"
)

// TestServeRunsDailyTick 验证请求入口统一做每日重置：
// 存档里还是“昨天”的奖励箱次数，任何请求（这里是取档案）都应先清零。
func TestServeRunsDailyTick(t *testing.T) {
	root := "../../../server"
	if _, err := os.Stat(root); err != nil {
		t.Skip("workspace server data not available")
	}
	saves := t.TempDir()
	old := map[string]any{"openedDay": "2000-01-01", "openedToday": 3, "kills": 7}
	b, err := json.Marshal(old)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(saves, "bonus_box.json"), b, 0o644); err != nil {
		t.Fatal(err)
	}

	h := &Handler{
		Base: "http://127.0.0.1:8080", DataDir: root, SavesDir: saves,
		Game: game.MustNew(root, saves),
	}
	rr := httptest.NewRecorder()
	r := httptest.NewRequest(http.MethodGet, "/api/v1/di7d-revival-v1/playerProfiles/my", nil)
	if !h.Serve(rr, r) {
		t.Fatal("route not handled")
	}
	if rr.Code != http.StatusOK {
		t.Fatalf("status=%d body=%s", rr.Code, rr.Body.String())
	}

	// 响应里的当日次数应为 0。
	var prof map[string]any
	if err := json.Unmarshal(rr.Body.Bytes(), &prof); err != nil {
		t.Fatal(err)
	}
	if box, ok := prof["bonusBoxState"].(map[string]any); !ok {
		t.Fatalf("缺少 bonusBoxState: %v", prof["bonusBoxState"])
	} else if got, _ := box["numTimesOpened"].(float64); got != 0 {
		t.Fatalf("numTimesOpened=%v want 0", got)
	}

	// 落盘也应是今天，且商店每日状态被初始化。
	var bonus map[string]any
	raw, err := os.ReadFile(filepath.Join(saves, "bonus_box.json"))
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(raw, &bonus); err != nil {
		t.Fatal(err)
	}
	if got, _ := bonus["openedToday"].(float64); got != 0 {
		t.Fatalf("openedToday=%v want 0", got)
	}
	if bonus["openedDay"] == "2000-01-01" {
		t.Fatal("openedDay 未被重置")
	}
	if _, err := os.Stat(filepath.Join(saves, "shop_daily.json")); err != nil {
		t.Fatalf("shop_daily.json 未初始化: %v", err)
	}
}
