// Command di7d-server 是 Dead Island 复刻服务端的入口。
//
// 只做三件事：解析启动参数、把数据/存档目录装配成 game.Store、挂上唯一的
// HTTP 处理函数。所有业务规则在 internal/game，协议细节在 internal/native。
//
// 常用启动方式（日常从根目录的 启动控制面板.bat 起，面板会带上同样的参数）：
//
//	dead-island-server.exe -addr :8080 -root . -base http://127.0.0.1:8080
package main

import (
	"flag"
	"log"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"

	"di7d/server/internal/applog"
	"di7d/server/internal/game"
	"di7d/server/internal/native"
)

// main 解析参数并启动 HTTP 服务。
//
// 客户端固定访问 127.0.0.1:8080（真机通过 adb reverse 转发），
// 所以 -addr 一般不需要改；-root 指向包含 server/ 的项目根目录。
func main() {
	addr := flag.String("addr", ":8080", "监听地址")
	root := flag.String("root", ".", "项目根目录（其下需有 server/）")
	base := flag.String("base", "http://127.0.0.1:8080", "对外基址（用于下发回调/资源 URL）")
	logDir := flag.String("log", "", "日志目录（默认 <root>/logs）")
	flag.Parse()

	// 相对路径在 http.ListenAndServe 之后会被工作目录影响，
	// 这里先转成绝对路径并切过去，保证数据/存档路径稳定。
	absRoot, err := filepath.Abs(*root)
	if err != nil {
		log.Fatal(err)
	}
	if err := os.Chdir(absRoot); err != nil {
		log.Fatal(err)
	}

	// 日志先就位：之后的启动信息、请求记录、存档 diff 都落到同一个文件。
	dir := *logDir
	if dir == "" {
		dir = filepath.Join(absRoot, "logs")
	}
	if lg, err := applog.Open(dir); err != nil {
		log.Printf("日志目录不可用（仅输出到控制台）: %v", err)
	} else {
		applog.SetGlobal(lg)
		defer applog.CloseGlobal()
	}
	applog.Event("server.start", "addr", *addr, "root", absRoot, "log", dir, "pid", os.Getpid())

	// Ctrl+C / SIGTERM：留一条 server.stop，便于区分“正常停止”和“被强杀”。
	go func() {
		ch := make(chan os.Signal, 1)
		signal.Notify(ch, os.Interrupt, syscall.SIGTERM)
		<-ch
		applog.Event("server.stop", "reason", "signal")
		applog.CloseGlobal()
		os.Exit(0)
	}()

	// server/ 下是只读游戏数据，server/saves/ 下是运行时存档。
	// 账号固定为 1001（单账号模式）：凭据文件不存在时自动生成一份，
	// 旧扁平布局的存档会被迁进 saves/accounts/1001/。
	serverDir := filepath.Join(absRoot, "server")
	savesDir := filepath.Join(serverDir, "saves")
	accounts, err := game.OpenAccounts(serverDir, savesDir)
	if err != nil {
		log.Fatalf("账号表加载失败: %v", err)
	}
	h := &native.Handler{Base: *base, DataDir: serverDir, SavesDir: savesDir, Game: accounts.DefaultStore(), Accounts: accounts}

	// 只有一个入口：命中则由 native 层返回响应，未命中回 501 并打日志，
	// 便于定位客户端调用了尚未实现的接口。
	http.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		if h.Serve(w, r) {
			return
		}
		log.Printf("UNHANDLED %s %s", r.Method, r.URL.Path)
		http.Error(w, "not implemented natively", http.StatusNotImplemented)
	})

	log.Printf("DI7D native Go server listening on %s (root=%s)", *addr, absRoot)
	if err := http.ListenAndServe(*addr, nil); err != nil {
		log.Fatal(err)
	}
}
