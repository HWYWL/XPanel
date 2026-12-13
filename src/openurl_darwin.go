//go:build darwin

package main

import "os/exec"

// openBrowser 交给 LaunchServices 打开默认浏览器。
func openBrowser(u string) error {
	return exec.Command("open", u).Start()
}
