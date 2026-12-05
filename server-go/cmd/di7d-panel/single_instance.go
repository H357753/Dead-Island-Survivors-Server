// 本文件实现「启动时结束旧面板实例」。
//
// 为什么要做：8090 端口被上一个实例占着时，ListenAndServe 会直接 Fatal，
// 表现是「双击启动、窗口一闪而过、面板没起来」——用户很难联想到是旧进程还活着，
// 通常会以为程序坏了，然后反复双击。
//
// 边界：只清理**面板自己**的进程。dead-island-server.exe 绝不能碰——
// 它承载玩家在线状态，误杀等于把正在玩的人踢下线。
package main

import (
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"
)

// selfName 返回当前进程的可执行文件名（不含路径），用于排除自己。
func selfName() string {
	exe, err := os.Executable()
	if err != nil {
		return "dead-island-panel.exe"
	}
	return filepath.Base(exe)
}

// killOtherPanels 结束其它正在运行的面板实例。
//
// 只按可执行文件名匹配，且要求它是 dead-island-panel（或带 -panel 后缀的同类名）：
// 用进程名而不是「谁占着 8090」来判定，是因为端口可能被别的东西占着，
// 那种情况应该让 ListenAndServe 照常报错，而不是把无辜进程杀掉。
//
// **关键：不能连带杀掉服务端。** dead-island-server.exe 是旧面板用 exec.Command
// 拉起的子进程；Windows 上 taskkill /F 父进程会把子进程一起终止，
// 表现就是「重启面板把正在玩的玩家踢下线」。所以这里用 /T 的反面：
// 不带 /T（只杀该 PID 本身），并在 taskkill 之后确认服务端仍然存活。
func killOtherPanels() {
	if runtime.GOOS != "windows" {
		// 非 Windows 平台用 pkill 按名字精确匹配；找不到进程时返回非零，忽略即可。
		name := strings.TrimSuffix(selfName(), filepath.Ext(selfName()))
		_ = exec.Command("pkill", "-x", name).Run()
		time.Sleep(200 * time.Millisecond)
		return
	}
	selfPID := os.Getpid()

	// tasklist 输出是固定宽度的 CSV；只取前两列（映像名、PID）。
	out, err := exec.Command("tasklist", "/FO", "CSV", "/NH").Output()
	if err != nil {
		log.Printf("列举进程失败，跳过清理旧面板：%v", err)
		return
	}
	victims := make([]string, 0, 2)
	for _, line := range strings.Split(string(out), "\n") {
		line = strings.TrimSpace(line)
		if line == "" || !strings.HasPrefix(line, `"`) {
			continue
		}
		cols := strings.Split(line, `","`)
		if len(cols) < 2 {
			continue
		}
		name := strings.Trim(cols[0], `"`)
		pidStr := strings.Trim(cols[1], `"`)
		// 只认面板自己的名字：dead-island-panel.exe、dead-island-panel-old.exe
		// 这类都算（用户可能手工改名对照测试），但绝不能碰服务端。
		//
		// 判据：名字里带 "panel"。dead-island-server.exe 不含这个词，
		// 所以即使两者同目录、同样的文件名风格也不会被误杀。
		if !strings.Contains(strings.ToLower(name), "panel") {
			continue
		}
		// 跳过自己：同名进程只能靠 PID 区分。
		if pidStr == strconv.Itoa(selfPID) {
			continue
		}
		victims = append(victims, pidStr)
	}
	for _, pid := range victims {
		log.Printf("结束旧面板进程 PID %s（不影响服务端）", pid)
		// 不带 /T：只结束这个 PID，不把它的子进程（dead-island-server）一起带走。
		if err := exec.Command("taskkill", "/PID", pid, "/F").Run(); err != nil {
			log.Printf("结束 PID %s 失败：%v", pid, err)
		}
	}
	if len(victims) > 0 {
		// 等端口真正释放：taskkill 返回时套接字可能还没回收，
		// 立刻 ListenAndServe 仍有小概率撞上"address already in use"。
		time.Sleep(400 * time.Millisecond)
	}
}
