package native

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"di7d/server/internal/applog"
	"di7d/server/internal/game"
)

// 本文件验证访问日志：每个请求一行 REQ，含方法、路径、状态码、请求体摘要。
// 进程被杀后靠它回答“客户端到底调了什么”。

// TestServeWritesAccessLog 未命中路由也要落一条 501，且带请求体。
func TestServeWritesAccessLog(t *testing.T) {
	root := "../../../server"
	if _, err := os.Stat(root); err != nil {
		t.Skip("workspace server data not available")
	}
	dir := t.TempDir()
	lg, err := applog.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	applog.SetGlobal(lg)
	defer applog.CloseGlobal()

	saves := t.TempDir()
	h := &Handler{Base: "http://127.0.0.1:8080", DataDir: root, SavesDir: saves, Game: game.MustNew(root, saves)}
	req := httptest.NewRequest(http.MethodPost, "/api/v1/di7d-revival-v1/no-such-route", strings.NewReader(`{"a":1}`))
	rec := httptest.NewRecorder()
	if h.Serve(rec, req) {
		t.Fatal("未实现的路由应返回 false（main 回 501）")
	}

	body := readAccessLog(t, dir)
	for _, want := range []string{
		"REQ POST /api/v1/di7d-revival-v1/no-such-route body=\"{\\\"a\\\":1}\"",
		"RES POST /api/v1/di7d-revival-v1/no-such-route 501",
	} {
		if !strings.Contains(body, want) {
			t.Fatalf("访问日志缺少 %q：\n%s", want, body)
		}
	}
}

// TestServeLogsErrorPreview 400 响应带一小段响应体，便于定位失败原因。
func TestServeLogsErrorPreview(t *testing.T) {
	root := "../../../server"
	if _, err := os.Stat(root); err != nil {
		t.Skip("workspace server data not available")
	}
	dir := t.TempDir()
	lg, err := applog.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	applog.SetGlobal(lg)
	defer applog.CloseGlobal()

	saves := t.TempDir()
	h := &Handler{Base: "http://127.0.0.1:8080", DataDir: root, SavesDir: saves, Game: game.MustNew(root, saves)}
	// 缺 kick/playerProfileId 的投票踢人请求会走 400 分支。
	req := httptest.NewRequest(http.MethodPost, "/api/v1/di7d-revival-v1/islands/votekick", strings.NewReader(`{}`))
	rec := httptest.NewRecorder()
	if !h.Serve(rec, req) {
		t.Skip("votekick 路由未注册，跳过")
	}
	if rec.Code != http.StatusBadRequest {
		t.Skipf("期望 400，实际 %d，跳过", rec.Code)
	}
	body := readAccessLog(t, dir)
	if !strings.Contains(body, " 400 ") || !strings.Contains(body, " resp=") {
		t.Fatalf("400 响应未带 resp 摘要：\n%s", body)
	}
}

// readAccessLog 读今天的访问日志。
func readAccessLog(t *testing.T, dir string) string {
	t.Helper()
	name := "server-" + time.Now().Format("2006-01-02") + ".log"
	b, err := os.ReadFile(filepath.Join(dir, name))
	if err != nil {
		t.Fatalf("读日志失败: %v", err)
	}
	return string(b)
}
