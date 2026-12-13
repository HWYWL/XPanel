//go:build windows

package main

import "os/exec"

// openBrowser 用 Windows 自带的 URL 处理器打开默认浏览器。
// 走 rundll32 而不是 `cmd /c start`：后者会闪一个黑框，rundll32 不会。
func openBrowser(u string) error {
	return exec.Command("rundll32.exe", "url.dll,FileProtocolHandler", u).Start()
}
