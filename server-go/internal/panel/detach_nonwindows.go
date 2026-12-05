//go:build !windows

// 非 Windows 平台的空实现。
//
// Linux/macOS 上父进程退出不会杀掉子进程（没有 Job 对象这种"同生共死"机制），
// 所以这里不需要做任何事。保留同名函数是为了让 proc.go 的实现保持平台无关。
package panel

import "os/exec"

func detachFromParent(cmd *exec.Cmd) {}

// isBreakawayDenied 在非 Windows 平台上永远为假：没有 BREAKAWAY 这回事。
func isBreakawayDenied(err error) bool { return false }
