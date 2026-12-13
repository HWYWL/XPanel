# 跨平台约定

面板的采集逻辑全是照着 Linux 写的：`/proc` 看 CPU 内存进程，`/sys` 看磁盘网卡传感器，
`systemctl` 看服务。要让它同时出 Linux / Windows / macOS 三个产物，靠的不是给每个系统
重写一遍采集，而是把「只有内核才有的那几个调用」收进一层薄适配。

## 分两层：通用采集 + 平台原语

第一层是 `hostsrc.go` / `hostio.go` / `proc.go`：所有读数都从这里走，本机直读、远端走
SFTP/SSH，调用方不区分。远端模式下目标机一定是 Linux，所以远端分支不需要跨平台。

第二层是平台原语，只有五个，按 `GOOS` 分文件实现：

| 函数 | linux | darwin | windows |
|---|---|---|---|
| `platKill(pid)` | `syscall.Kill` | 同左 | `os.FindProcess().Kill()` |
| `platStatfs(path)` | `syscall.Statfs` | 同左（字段名一致） | `GetDiskFreeSpaceEx` |
| `platLinkKey(fi)` | `Stat_t.Dev/Ino/Nlink` | 同左 | 返回 false（不做硬链接去重） |
| `platIsEXDEV(err)` | `errors.Is(EXDEV)` | 同左 | 恒 false |
| `platOpenDirect(path)` | `O_DIRECT` | 普通打开（无 O_DIRECT） | 普通打开 |

文件对应 `plat_posix.go`（linux+darwin）、`plat_linux.go`（只多一个 O_DIRECT）、
`plat_darwin.go`、`plat_windows.go`。

抓包整块是 Linux 专属（`netdiag_cap.go` 挂 `//go:build linux`），其他平台由
`netdiag_cap_other.go` 提供同名 handler，返回一句「用 tcpdump / Wireshark」。

## 写新代码时的红线

1. **不直接 `syscall.*`**。要新能力就在 `plat_*` 里加一个函数，三份实现（或明确只支持 Linux）。
2. **不直接 `os.Open("/proc/...")`**。走 `hostReadFile` / `hostReadDir` / `hostGlob`，
   远端才读得到目标机。
3. **不直接 `exec.Command`**。走 `hostCommand` / `hostCommandContext`，否则远端模式下
   执行的是面板本机的命令，结果牛头不对马嘴。
4. **命令一律带超时**。远端命令没有 `exec.Cmd` 的 `WaitDelay`，不设超时会一直挂着。
5. 新文件如果只能用 Linux，记得写 `//go:build linux` 并补一个 `_other.go` 的降级实现，
   否则 Windows / macOS 编译立刻红。

## 非 Linux 的定位

Windows 和 macOS 上「本机」没有可读数据，这是预期行为，不是 bug：

- `/api/host` 返回 `platform` 与 `local_ok`，前端据此把本机降级成说明页
  （`renderNeedHost`），并在顶部横幅提示去连一台 Linux 主机
- `NEEDS_SYSTEM` 里的页面（首页、体检、磁盘、硬件、Docker、清理、空间、服务、网络）
  在本机模式下统一换成说明页，不渲染一排 0
- SSH 终端、软件设置、关于产品、通知中心照常可用

## 桌面窗口（Windows）

Windows 版默认不甩浏览器标签页，而是用**进程内 WebView2** 开一个自己的窗口：

- 实现在 `src/appwindow_windows.go`（`//go:build windows`），非 Windows 的
  `appwindow_other.go` 让 `windowSupported()` 返回 false，走的还是浏览器那条路
- 依赖 `github.com/jchv/go-webview2`，它是纯 Go（syscall + COM），不需要 CGO；
  `WebView2Loader.dll` 按 386/amd64/arm64 分别 `go:embed` 进二进制，**产物仍是单文件**
- 运行时用的是系统里的 WebView2 Runtime（Win11 自带，Win10 1803+ 基本都有），
  没装时 `NewWithOptions` 返回 nil，我们记一句日志并自动退回浏览器，不会崩
- `runtime.LockOSThread` 是必须的：窗口创建和消息循环要在同一个 UI 线程
- 窗口一关就 `os.Exit(0)`——否则 HTTP 服务还在后台跑，用户会以为没退出
- 尺寸/标题在 `WindowOptions` 里改（当前 1360×880、居中、标题 `XPanel`）

macOS（WKWebView）和 Linux（WebKitGTK）没做：两者都要 CGO 加系统库，
会打破现在「一个 CGO_ENABLED=0 命令交叉编译六个目标」的构建方式，
而且 Linux 各种发行版的 webkit2gtk 版本还分裂。这两边的体验是开默认浏览器，
界面完全一致，只是多一层窗口边框。

## 鸿蒙客户端

`harmony/` 是 ArkTS 工程，不是同一份二进制的移植——鸿蒙应用沙箱只执行方舟字节码，
Go 的 linux/arm64 ELF 在设备上跑不起来。壳用 `Web` 组件加载面板地址，功能与服务端
完全一致（含 WebSocket 终端），壳本身只负责地址管理、探活、全屏与返回键。

如果以后要做原生界面，接口清单就是 `main.go` 里注册的那批 `/api/*`，全部返回
`{ok, data}`，终端走 `/ws/term`。

## 产物与发版

构建逻辑只有一处：`Makefile` 的 `dist-<goos>-<goarch>` 静态模式规则，六个目标
（`linux`/`darwin`/`windows` × `amd64`/`arm64`）全走它，产物名统一
`xpanel-<goos>-<goarch>[.exe]`，macOS 用 Go 的 `darwin` 而不是 `macos`，避免两套叫法。

CI（`.github/workflows/release.yml`）不重复实现构建，只做四件事：判断版本号是否变化、
按矩阵调 `make dist-*`、按目标平台各跑一次 `go vet` 后上传原始二进制（不压缩）、
把预编译的鸿蒙 HAP 一并挂上。所以新增平台只需在 Makefile 加一个目标、在 CI 矩阵加一行，
两边不会漂移。

Linux 那两条矩阵还会调 `scripts/package-linux.sh` 出两个主流发行版格式：
`deb`（Debian / Ubuntu）与 `rpm`（RHEL / Fedora / openSUSE）。打包脚本不编译，只把
`dist/xpanel-linux-<arch>` 塞进包结构里，架构名按发行版规则映射（amd64→amd64/x86_64，
arm64→arm64/aarch64）。包里的 unit 指向 `/usr/bin/xpanel`，与 `scripts/install.sh` 手工部署到
`/usr/local/bin` 的那套刻意分开，两种装法不会互相覆盖。Go 二进制已 `-s -w`，spec 里关掉了
brp 的 strip 与 build-id（交叉打包时宿主 strip 认不出 ARM 二进制只会刷警告）。

定时巡检（每 6 小时）走同一套判断：源码版本有、Release 没有就补发，防止推送事件丢了导致
某个版本永远没出包。

鸿蒙 HAP 依赖 DevEco SDK 与签名证书，CI 里编不了，改为把本机构建好的
`harmony/release/xpanel-harmony-unsigned.hap` 提交进仓库、由 CI 挂到 Release；
换壳代码时才需要重打，刷新步骤见 `harmony/release/README.md`。
