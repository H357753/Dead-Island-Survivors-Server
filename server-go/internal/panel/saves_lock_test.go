package panel

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestTutorialStateSavesAreReadOnly 锁定「控制台不改教程岛状态」。
//
// island_state.stage 是教程阶段机的唯一输入（game/tutorial_horde.go）：它决定
// 岛上该打哪一场尸群，也决定教程岛折算几个幸存者。允许通用存档编辑器直接改，
// 会造出 stage 与箱子/幸存者互相矛盾的存档，客户端表现为教程卡住无法推进。
func TestTutorialStateSavesAreReadOnly(t *testing.T) {
	for _, name := range []string{"island_state.json", "island_finished.json"} {
		root := t.TempDir()
		saves := filepath.Join(root, "server", "saves")
		if err := os.MkdirAll(saves, 0o755); err != nil {
			t.Fatal(err)
		}
		// 先放一份合法内容，确认拒绝不是因为文件缺失。
		if err := os.WriteFile(filepath.Join(saves, name), []byte(`{"stage":0}`), 0o644); err != nil {
			t.Fatal(err)
		}

		s := &Server{Root: root}
		mux := http.NewServeMux()
		mux.HandleFunc("PUT /api/saves/{name}", s.handleSaveWrite)

		body := strings.NewReader(`{"content":"{\"stage\":7}"}`)
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, httptest.NewRequest(http.MethodPut, "/api/saves/"+name, body))

		if rec.Code != http.StatusBadRequest {
			t.Fatalf("%s 应拒绝写入，实际 %d：%s", name, rec.Code, rec.Body.String())
		}
		// 拒绝后文件必须原样保留。
		raw, err := os.ReadFile(filepath.Join(saves, name))
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(string(raw), `"stage":0`) {
			t.Fatalf("%s 被改动了：%s", name, raw)
		}
	}
}

// TestOtherSavesStillWritable 确认锁只覆盖教程状态：
// 普通存档（如 islands_progress.json）必须仍可写，否则面板就废了。
func TestOtherSavesStillWritable(t *testing.T) {
	root := t.TempDir()
	saves := filepath.Join(root, "server", "saves")
	if err := os.MkdirAll(saves, 0o755); err != nil {
		t.Fatal(err)
	}
	s := &Server{Root: root}
	mux := http.NewServeMux()
	mux.HandleFunc("PUT /api/saves/{name}", s.handleSaveWrite)

	body := strings.NewReader(`{"content":"{\"island-1\":{\"survivors\":2}}"}`)
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodPut, "/api/saves/islands_progress.json", body))

	if rec.Code != http.StatusOK {
		t.Fatalf("普通存档应可写，实际 %d：%s", rec.Code, rec.Body.String())
	}
}
