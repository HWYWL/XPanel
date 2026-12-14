// 把 packaging/windows/xpanel.ico 编成 Go 能直接吃的资源对象（.syso），
// 让 xpanel.exe 自己带图标 —— 资源管理器、任务栏、Alt-Tab、标题栏都从 exe 取，
// 不编进去的话这些地方只会显示 Windows 的默认空图标。
//
// 用法（在 scripts/winres 目录）：
//
//	go run . ../../packaging/windows/xpanel.ico ../../src/rsrc_windows_amd64.syso amd64
//	go run . ../../packaging/windows/xpanel.ico ../../src/rsrc_windows_arm64.syso arm64
//
// 生成物已提交进仓库，正常构建不需要跑这个；换了图标再执行 `make winres`。
package main

import (
	"fmt"
	"os"

	"github.com/tc-hib/winres"
)

func main() {
	if len(os.Args) < 3 {
		fmt.Fprintln(os.Stderr, "用法: go run . <xpanel.ico> <输出.syso> [amd64|arm64]")
		os.Exit(2)
	}
	arch := winres.ArchAMD64
	if len(os.Args) > 3 && os.Args[3] == "arm64" {
		arch = winres.ArchARM64
	}

	ico, err := os.Open(os.Args[1])
	if err != nil {
		fmt.Fprintln(os.Stderr, "打开图标失败:", err)
		os.Exit(1)
	}
	defer ico.Close()
	icon, err := winres.LoadICO(ico)
	if err != nil {
		fmt.Fprintln(os.Stderr, "解析 ico 失败:", err)
		os.Exit(1)
	}

	rs := winres.ResourceSet{}
	// 组 ID 用 3：Windows 的「应用主图标」惯例，Wails 建窗时也是按 ID 3 读的
	// （见 webview_window_windows.go 的 NewIconFromResource(..., 3)）
	if err := rs.SetIcon(winres.ID(3), icon); err != nil {
		fmt.Fprintln(os.Stderr, "写入图标失败:", err)
		os.Exit(1)
	}

	f, err := os.Create(os.Args[2])
	if err != nil {
		fmt.Fprintln(os.Stderr, "创建输出失败:", err)
		os.Exit(1)
	}
	defer f.Close()
	if err := rs.WriteObject(f, arch); err != nil {
		fmt.Fprintln(os.Stderr, "生成资源对象失败:", err)
		os.Exit(1)
	}
	st, _ := f.Stat()
	fmt.Printf("已写入 %s（%d 字节，%v）\n", os.Args[2], st.Size(), arch)
}
