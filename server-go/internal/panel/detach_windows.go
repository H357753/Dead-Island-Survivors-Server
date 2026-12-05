// Windows 下让服务端进程脱离面板的 Job 对象。
//
// 背景：panel/proc.go 的文件头承诺「面板退出后引擎继续跑」。但 Windows 上
// 父进程被强制结束（taskkill /F、崩溃）时，系统会把子进程一并终止——
// 于是「重启面板」= 「把在线玩家踢下线」，与承诺相反。
//
// CreateProcess 默认把子进程放进父进程所在的 Job 对象。带
// CREATE_BREAKAWAY_FROM_JOB 启动即可脱离，父进程消失时子进程继续运行。
package panel

import (
	"errors"
	"os/exec"
	"syscall"
)

// Windows 进程创建标志（syscall 包未导出这两个常量）。
const (
	createBreakawayFromJob = 0x01000000
	createNewProcessGroup  = 0x00000200
)

func detachFromParent(cmd *exec.Cmd) {
	if cmd.SysProcAttr == nil {
		cmd.SysProcAttr = &syscall.SysProcAttr{}
	}
	cmd.SysProcAttr.CreationFlags |= createBreakawayFromJob | createNewProcessGroup
}

// isBreakawayDenied 报告启动失败是否由「父进程不在 Job 对象里」引起。
//
// 该情形下 CreateProcess 返回 ERROR_ACCESS_DENIED；父子本来也不同生共死，
// 去掉 BREAKAWAY 重试一次即可，不必把它当成启动失败报给用户。
func isBreakawayDenied(err error) bool {
	return errors.Is(err, syscall.ERROR_ACCESS_DENIED)
}
