// Command di7d-panel 启动本机控制面板。
//
// 面板是服务端的旁路进程：只读 server/、写 server/saves/，以及按需拉起
// dead-island-server.exe。它退出不影响服务端，服务端也不感知它的存在。
package main

import (
	"flag"
	"log"
	"net/http"
	"os/exec"
	"runtime"
	"strings"
	"time"

	"di7d/server/internal/panel"
)

func main() {
	addr := flag.String("addr", "127.0.0.1:8090", "面板监听地址，只建议回环地址")
	root := flag.String("root", ".", "项目根目录（其下有 server/、server-go/）")
	engineAddr := flag.String("engine", ":8080", "服务端监听地址，传给 -addr")
	base := flag.String("base", "http://127.0.0.1:8080", "服务端对外基址，传给 -base")
	exe := flag.String("exe", "", "服务端可执行文件，默认 <root>/server-go/dead-island-server.exe")
	open := flag.Bool("open", true, "启动后自动打开浏览器")
	killOthers := flag.Bool("single", true, "启动时结束已在运行的旧面板实例（不动游戏服务端）")
	flag.Parse()

	// 先清掉旧面板：端口被占时 ListenAndServe 会直接 Fatal 退出，
	// 用户看到的是"窗口一闪而过、面板没起来"，很难联想到是上一个实例还活着。
	// 只按面板自己的进程名清理，绝不动 dead-island-server.exe——
	// 那个进程承载着玩家在线状态，误杀等于把人踢下线。
	if *killOthers {
		killOtherPanels()
	}

	srv := panel.New(*root)
	srv.Engine.Addr = *engineAddr
	srv.Engine.Base = *base
	if *exe != "" {
		srv.Engine.Exe = *exe
	}

	url := "http://" + *addr
	if strings.HasPrefix(*addr, ":") {
		url = "http://127.0.0.1" + *addr
	}
	log.Printf("DI7D 控制面板 %s（root=%s）", url, srv.Root)
	// 数据文件一变就自动构建并推送；默认开启，可在平衡页或 PUT /api/gamedata/auto 关掉。
	srv.StartGamedataWatcher()
	if *open {
		go openBrowser(url)
	}
	if err := http.ListenAndServe(*addr, srv.Handler()); err != nil {
		log.Fatal(err)
	}
}

// openBrowser 延迟一点再开：浏览器往往比监听先就绪，过早打开会拿到连接拒绝。
func openBrowser(url string) {
	time.Sleep(300 * time.Millisecond)
	switch runtime.GOOS {
	case "windows":
		openWindows(url)
	case "darwin":
		_ = exec.Command("open", url).Start()
	default:
		_ = exec.Command("xdg-open", url).Start()
	}
}

// openWindows 优先交给 explorer.exe 转发，而不是 rundll32/ShellExecute。
//
// 面板可能被以管理员身份启动：那时进程完整性级别高于浏览器，直接递 URL
// 会被浏览器的单实例机制拒绝，Edge 会弹"现有实例以提升权限运行，是否用普通权限重启"。
// explorer.exe 固定跑在登录会话的普通权限里，由它转发就不会触发这个冲突。
// explorer 缺失或被策略禁用时再退回 rundll32。
func openWindows(url string) {
	if err := exec.Command("explorer.exe", url).Start(); err != nil {
		// 静默失败最难排查：启动脚本已改为自己开浏览器，这里只留退回路径与日志。
		log.Printf("explorer 转发失败（%v），改用 rundll32", err)
		if err := exec.Command("rundll32", "url.dll,FileProtocolHandler", url).Start(); err != nil {
			log.Printf("打开浏览器失败：%v，请手动访问 %s", err, url)
		}
	}
}
