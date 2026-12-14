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

### 客户端的第一屏：我的主机（`src/web/hosts.js`）

桌面客户端没有「本机」可看，所以首屏不是面板而是主机列表，`#/hosts` 是它的落地路由：

- 一行一台机器：系统图标（图标下面一行短版本，如「Debian 12」）、名字与地址、
  CPU / 内存 / 磁盘 / 网络四列读数（细条 + 数值）。点整行进那台机器的面板
- 行尾是**编辑 / 删除**两个图标按钮（`data-act="hc-edit|hc-del"`），内置「本机」不出现：
  编辑直接复用 SSH 终端页那套表单（`tmOpenForm`，按 id 去 `/api/ssh/hosts` 取原始字段），
  保存后 `tmSave` 回调 `hcHostSaved` 重画列表；改的若是当前数据源，还会按新配置重新
  `POST /api/host/select` 再重载，否则面板还在用旧连接。删除走 `#modalRoot` 里的确认弹窗，
  删掉当前数据源时后端 `sshHostDelete` 会 `srcSet("", true)` 把数据源切回本机
- 卡片缓存里留着上一轮的采集值，但 `Name/Addr/User/Kind/Group` 是配置项：
  `cardApplyIdentity` 每次都用最新配置覆盖一遍，改完名字不用等缓存过期
- 图标是发行版官方 logo（`src/web/assets/os/*.svg`，来自 XTerm 的图标集）：
  `@@OS` 段读 `/etc/os-release` 的 `ID` / `ID_LIKE` / `PRETTY_NAME`，Armbian、iStoreOS 这类
  写的是 `ID=debian` / `ID=openwrt`，所以先看 `PRETTY_NAME` 再退回 `ID`、`ID_LIKE`，
  都没有就是 Tux（库里有图标就一定有得显示，不再回退名字首字母）。悬停是发行版全名
- 磁盘按**物理盘**归并（`diskParent`）：`/dev/sda1` `/dev/sda2` 合成一块 `/dev/sda`，
  容量与已用相加；同一文件系统的 bind mount 只算一次，`tmpfs` / `devtmpfs` / `zram`
  （Armbian 把 `/var/log` 挂上去）/ loop / 光驱都不当盘。一块盘两区时行尾标「2 分区」
- 读数来自 `GET /api/hosts/overview`（`src/hostsview.go`），**不改变当前数据源**；
  切机器仍然是 `POST /api/host/select`，成功后才整页重载到 `#/home`
- 后端给每台远端主机留住一条 SSH 连接（`connPool`，空闲 2 分钟回收），一次只跑一个脚本：
  脚本里等一个采样窗再取第二次 `/proc/stat` 与 `/proc/net/dev`，算差值得出 CPU% 和收发速率。
  窗口 Linux 用**整秒**（和 htop 同量级，0.35 秒的窗在突发负载下会把 25% 读成 80%+），
  macOS 用 0.35 秒（它的 CPU 来自 `top -l 2` 自己的 1 秒窗，这里只需给网速一个间隔）。
  间隔由脚本用 `@@NAP` 报回来，Go 侧按报到值换算 —— **不能写死**：以前写死 0.35，
  而 OpenWrt 的 busybox 没编 FANCY_SLEEP，`sleep 0.35` 会报 `invalid number` 立刻返回，
  两次读数只差一两个 tick，CPU 就成了非 0 即 100%（实测 htop 25%、卡片满格红条），
  网速也全错。`cardCPUPercent` 另外兜一道：总 tick 差 < 8 就判「没采准」，
  沿用上一轮的值，绝不画假的 100%。内存取 `MemAvailable`，磁盘取 `df -P -k`
  并剔掉 `/boot`、tmpfs 一类
- 卡片缓存 4 秒（连不上的 15 秒），请求永远拿「旧值 + 后台补新」，一台慢机器不会卡住整页；
  同时最多连 8 台
- 连接池按主机 id 存，但每条连接都记着 `用户@地址:端口`：改了 IP / 端口 / 账号就丢掉重连，
  否则 id 不变、地址变了会继续复用旧连接，卡片显示的还是上一台机器的读数（还标着在线）
- 卡片行只显示地址，不显示登录账号（账号在编辑弹窗里看）
- 加载态：屏幕中央的转圈遮罩（`#loadMask`，`app.js` 的 `loadShow/loadHide`）只盖内容区、
  侧栏仍可点。点卡片切数据源时显示「正在连接「名字」…」，整页重载后由 `boot()` / `render()`
  接着显示「正在启动…」「正在读取主机数据…」，中间不会回到白屏。遮罩在 HTML 里默认就是
  显示着的，脚本还没跑起来时先给一个「正在加载…」；130ms 内结束的操作不出现（避免一闪），
  已经出现的至少留 420ms。计数式：切页 / 取列表 / 连 SSH 叠几层，最后一层走完才收起
- **列表刷新只重画卡片，绝不整页重画**：添加主机的表单在列表之外，跟着重画会让正在输入的
  地址/密码每 5 秒被清空一次（这正是之前「首页一直在刷新、填不进 SSH 信息」的根因）
- 客户端形态的标志是 `SRC.local_ok === false`；这种形态下侧栏第一项是「我的主机」、
  第二项改叫「当前主机」，面板顶栏多一个「‹ 我的主机」退回按钮

## 桌面窗口（Windows / macOS / Linux 桌面）

三个平台共用一份 [Wails v3](https://v3.wails.io/) 窗口代码，靠 `window` 构建标签决定编不编：

- 实现在 `src/appwindow.go`（`//go:build window`）：`application.New` 建应用、
  `Window.NewWithOptions(WebviewWindowOptions{Title, URL, Width, Height})` 开窗，
  `app.Run()` 一直阻塞到窗口关闭；不带标签时 `appwindow_stub.go` 让
  `windowSupported()` 返回 false，走的还是浏览器那条路
- 底下的 webview 用各系统自带的：Windows 是 WebView2（Wails 里是纯 Go 实现，**CGO 关也能编**，
  Loader.dll 按架构内嵌、产物仍是单文件）、macOS 是 WKWebView（必须 CGO）、
  Linux 是 WebKitGTK（`-tags "window gtk3"` → webkit2gtk-4.1，覆盖 Ubuntu 22.04 / Debian 12 起；
  不加这个标签走 GTK4 + webkitgtk-6.0，只有 Ubuntu 24.04+ 有）
- **Linux 服务器二进制刻意不带这个标签**：`CGO_ENABLED=0` 的纯 Go 静态产物，
  NAS、容器、没有图形库的机器都能直接跑（deb/rpm 装的就是它）。Linux 桌面客户端单独叫
  `xpanel-desktop-linux-amd64`，用 `make desktop-linux` 编
- 窗口一关就 `os.Exit(0)`——否则 HTTP 服务还在后台跑，用户会以为没退出
- 窗口模式下日志除 stderr 外再写一份 `<数据目录>/xpanel.log`：Windows 产物带 `-H windowsgui`，
  没有控制台接得住 `log.Printf`
- 尺寸/标题在 `WebviewWindowOptions` 里改（当前 1360×880、标题 `XPanel`）
- **标题栏跟面板同一套颜色**：`Windows.CustomTheme` 把 caption / 标题文字 / 边框分别设成
  `#ffffff` / `#14181f` / `#e2e5ec`（DWM 用的是 COLORREF：`#RRGGBB → 0x00BBGGRR`），
  系统默认那条浅灰跟应用的白侧栏、白卡片拼在一起像贴了两块纸。四个状态（明/暗 ×
  激活/失焦）给同一套色值：Wails 只在建窗和系统主题变化时重算一次，建窗那刻窗口还没在前台，
  给它「失焦」那套标题会一直是灰的。`Theme: Light` 固定浅色，面板没有深色版
- **exe 自带图标**：`src/rsrc_windows_amd64.syso` / `_arm64.syso` 里是 RT_GROUP_ICON **ID 3**
  （Windows 的「应用主图标」惯例，Wails 建窗时 `NewIconFromResource(module, 3)` 就是按这个 ID 读的）。
  没有这段资源时资源管理器、任务栏、Alt-Tab、标题栏全都显示系统的默认空图标——
  之前就是空的。生成器在 `scripts/winres/`（`make winres`），产物入库，正常构建不用跑；
  换了 `packaging/windows/xpanel.ico` 才要重跑。`application.Options.Icon` 另外塞了一份
  `web/assets/logo.png` 兜底（`go run` 没资源时窗口图标也不空）。安装包的快捷方式图标
  仍由 NSIS 的 `-DICON` 指定，和 exe 里的是同一张图
- **logo 是画出来的，不是切图**：`scripts/logoicon/` 里只有一套 1024 坐标系的几何
  （深色圆角片 + 双色 X + 底部三段栅格，和 XTerm 的图标同族），按目标尺寸现场 4×4 超采样
  渲染，所以 16px 的图标不是 512 缩下来的，描边和圆角不会糊。`make icons` 一次产出
  `web/assets/logo.png`（512，兜底图标用）、`packaging/windows/xpanel.ico`
  （16/24/32/48/64/128/256 七档，PNG 压缩的 Vista+ 格式）并顺手重跑 `winres` 生成 `.syso`。
  `web/assets/logo.svg` 是同一套几何手抄的一份矢量（侧栏 26px、关于页 72px、favicon 用它），
  改几何要两边一起改。图标自己带圆角，`border-radius` 不要再叠一层，否则小尺寸会把圆角啃掉一圈

## 界面配色

- 整片只有一个底色：侧栏、卡片、**顶部数据源提示条**都是 `--card` 白，页面底是 `--bg` 浅灰。
  提示条早年铺的是 `--brand-weak` 浅蓝底 + 圆角 + 四周留白，像在页面上贴了张色卡，
  和浅灰底撞在一起显脏——现在改成**通栏白条 + 一条 1px 底线**，靠分隔线而不是底色分区
- 条内三段之间也用 1px 竖线分隔（`--border-strong`）：「在查看谁的数据 | root@addr · SSH 读取 · 35ms
  | 切换数据源」，动作退成同平面的文字按钮，不再是白底小胶囊
- 连不上 / 读不全时仍保持白底，只让文字和左边一道 3px 细线（`box-shadow: inset`）换成
  危险色 / 提醒色，失败要跳出来但不破坏整页的同一底色
- `[hidden]` 一定要配 `.src-banner[hidden] { display: none }`：`.src-banner` 的
  `display: flex` 会盖掉浏览器默认的 `[hidden]`，少了这条「本机」模式会多出一条空白白条

## 鸿蒙客户端（完整客户端，进程内带服务）

鸿蒙应用沙箱只执行方舟字节码和随包签名的 `.so`，不能 fork/exec 自己的二进制，
所以「完整客户端」不是把 xpanel 当独立进程启动，而是让它成为**应用进程里的一个库**：

```
Go 服务（src/，同一份代码）
  └─ go build -buildmode=c-shared -tags ohos   → libxpanel.so（随 HAP 打进 libs/）
       └─ libentry.so 链接它（napi_init.cpp 提供 NAPI 接口，NEEDED 一条）
            └─ ArkTS: xpanel.start(filesDir) → 端口
                 └─ Web 组件加载 http://127.0.0.1:<port>/
```

TLS 是这条路上最大的坑，两次踩中同一个错：

- 一开始编成 `c-archive` 静态链进 `libentry.so`，真机报
  `Error relocating libentry.so: initial-exec TLS resolves to dynamic definition`。
- 改成 `c-shared` 也还是同一个错，只是换成了 `libxpanel.so`。

原因是 Go runtime 把 g 指针放在 TLS 变量 `runtime.tls_g` 里，linux/arm64 用
initial-exec 重定位访问它；鸿蒙的应用 so 是 dlopen 进来的，musl 的 ldso 认为
「IE 重定位指向动态库里的定义」是非法组合，直接拒绝加载。

解法：**借 `GOOS=android` 的 runtime**。`tls_arm64.h` 里 android 分支定义了
`TLSG_IS_VARIABLE`，`runtime.tls_g` 于是变成普通全局变量（`.bss`），启动时由
`runtime/cgo/gcc_android.c` 的 `inittls` 用 pthread key 在 TLS 块里占一个槽位、
把偏移写进这个变量。so 里没有 TLS 重定位，musl 就放行了。代价有两个，都在
`scripts/ohos/build-so.sh` 里处理掉了：

- android 构建固定带 `-llog`（鸿蒙没有）→ 现场造一个空壳 `liblog.so`，
  用 `--as-needed` 链掉，最终 `NEEDED` 只有 `libc.so`；
- android 的 cgo 版 `net` 跟鸿蒙 sysroot 的 `socklen_t` 对不上（`getnameinfo`
  参数类型冲突）→ 加 `netgo,osusergo` 走纯 Go 实现（手机上也不需要 libc 的 NSS）。

- 入口在 `src/ohos.go`（`//go:build ohos`）：`XPStart(dataDir)` 把 `clientMode`
  置真、走 `bootCore()` + `buildHandler()`（和桌面进程同一条路，见 `src/boot.go`），
  再 `serveSwitch("127.0.0.1:0")` 让内核挑端口，返回给 ArkTS。
- 数据目录用 `context.filesDir`：认证、设置、主机列表、历史全在应用沙箱里。
- 手机上「本机」没有 systemd / docker / 磁盘这些，所以 `localOK=false`、
  `platform="harmonyos"`：前端按「控制台」形态处理，打开落在「我的主机」，
  引导去 SSH 连一台真正的 Linux 机器（和 Windows 桌面版同一套降级逻辑）。
- 交叉编译要 musl 的 sysroot，用 NDK 的 clang：`scripts/ohos/build-so.sh`
  （Windows 上 NDK 路径带空格，Go 传 `CC` 会按空格切参数，先建个无空格的目录联接；
  另外 clang.exe 不认 `/e/...` 这种 MSYS 路径，脚本里会把 `-L` 的路径转成 `E:/...`）。
  `.so` 有 22MB，不进库，`make ohos-so` 现场生成到 `harmony/entry/libs/arm64-v8a/`。
- NAPI 模块名必须跟 so 名对上：框架是 `dlopen("libentry.so")` 之后在已注册的
  `napi_module` 里找 `nm_modname == "entry"`。写成别的名字，ArkTS 侧只会得到
  `export objects of native so is undefined`，模块变成 undefined，调用处抛的异常
  被 `JSON.stringify` 折成一句没头没脑的 `加载本机面板服务失败：0`。
- HAP 里 `libentry.so` 约 50KB、`libxpanel.so` 约 12MB（strip 后），依赖只有
  `libace_napi.z.so` / `libc++_shared.so` / `libc.so`。
- 排查用日志：应用的 stderr 进不了 hilog，所以 `XPStart` 会把标准库日志同时写到
  `<filesDir>/xpanel.log`（超过 1MB 从头写）。`XPStart` 还包了 recover，
  Go runtime 万一在 ArkTS 进程里炸了，原因会显示在 fail 页而不是整个应用闪退。
- 退路：原生服务起不来时 fail 页可以切「连远程面板」，填另一台跑着 XPanel 的机器，
  行为退回上一版的壳模式。

真机（MatePad Pro，HarmonyOS 26.0.0）实测：打开直接进面板，服务绑
`127.0.0.1` 的随机端口（每次启动换一个），数据写在应用沙箱里，杀进程重启后
主机列表/设置都还在。`/proc` 在手机上是有的，但本机采集本来就被降级掉了，
不依赖它。

## 局域网访问（`src/lanaccess.go`）

桌面版是「客户端」形态：进程在用户自己电脑上，同机窗口/浏览器免登录。手机要打开同一块
面板，就得从局域网连进来，而默认只监听回环。

- 开关存在 `settings.lan_access`。打开时监听换成 `0.0.0.0`，关掉换回 `127.0.0.1`，
  不用重启程序：`serveSwitch` 先试绑新地址，EADDRINUSE 就先松开旧的再绑，仍然失败就
  把原地址绑回去，别让面板彻底失联。
- 回环来的请求照旧免登录；局域网来的过 `lanGate`：开关没开直接拒（端口本来也不在），
  开了要求登录，没设密码时先让用户去设一个——否则同一个 Wi-Fi 里谁都能打开。
- `lanGate` 挂在 `authGate` 外面。客户端形态下 `authGate` 是放行的，所以局域网那条路
  的鉴权全靠它；`/api/auth/status` 用请求级标记 `lanForcedAuth` 把 `no_auth` 报成 false，
  前端才会弹登录页而不是直接进面板。
- 地址展示：`lanURLs()` 按网卡名过滤掉 WSL / Hyper-V / VMware / Docker 这些虚拟网卡
  （手机连不上，列出来只会误导），再用 `primaryIP()`（UDP「连」一下 8.8.8.8，不发包）
  把默认路由那块网卡的地址排到第一位。
- 服务器形态（Linux、systemd）不走这套：那边本来就监听 `0.0.0.0` 且全局要求登录，
  设置页也不显示这张卡。

## 产物与发版

构建逻辑只有一处：`Makefile` 的 `dist-<goos>-<goarch>` 静态模式规则，六个目标
（`linux`/`darwin`/`windows` × `amd64`/`arm64`）全走它，产物名统一
`xpanel-<goos>-<goarch>[.exe]`，macOS 用 Go 的 `darwin` 而不是 `macos`，避免两套叫法。
每个目标带不带 `window` 标签、开不开 CGO、要不要 `-H windowsgui`，用的是 target-specific
变量（`TAGS` / `CGO` / `GUI`），一眼能看出哪份产物是窗口版；Linux 桌面另走
`dist-desktop-%` 一条规则，产物名 `xpanel-desktop-linux-<arch>`。

CI（`.github/workflows/release.yml`）不重复实现构建，只做四件事：判断版本号是否变化、
按矩阵编译、按目标平台各跑一次 `go vet` 后上传原始二进制（不压缩）、把预编译的鸿蒙 HAP
一并挂上。Wails 让 macOS 与 Linux 桌面必须 CGO，**所以矩阵不再是一台 ubuntu 交叉编六个**，
而是每个目标上台对应的 runner：

| 目标 | runner | CGO | 标签 |
|---|---|---|---|
| linux amd64 / arm64（服务器） | `ubuntu-24.04` | 0 | — |
| linux 桌面 amd64 | `ubuntu-24.04`（装 libgtk-3-dev + libwebkit2gtk-4.1-dev） | 1 | `window gtk3` |
| linux 桌面 arm64 | `ubuntu-24.04-arm`（同上依赖） | 1 | `window gtk3` |
| darwin arm64 / amd64 | `macos-latest` | 1 | `window` |
| windows amd64 / arm64 | `windows-2022` | 0 | `window` + `-H windowsgui` |

Linux 那两条服务器矩阵还会调 `scripts/package-linux.sh` 出两个主流发行版格式：
`deb`（Debian / Ubuntu）与 `rpm`（RHEL / Fedora / openSUSE）。打包脚本不编译，只把
`dist/xpanel-linux-<arch>` 塞进包结构里，架构名按发行版规则映射（amd64→amd64/x86_64，
arm64→arm64/aarch64）。包里的 unit 指向 `/usr/bin/xpanel`，与 `scripts/install.sh` 手工部署到
`/usr/local/bin` 的那套刻意分开，两种装法不会互相覆盖。Go 二进制已 `-s -w`，spec 里关掉了
brp 的 strip 与 build-id（交叉打包时宿主 strip 认不出 ARM 二进制只会刷警告）。

macOS 的矩阵还会调 `scripts/package-macos.sh`，把裸二进制装进 `XPanel.app`
（Info.plist 里 bundle id `com.hwywl.xpanel`、`LSMinimumSystemVersion` 10.15），
再出 `.app.zip` 与 `.dmg`——裸二进制在 mac 上没有 Dock 图标和菜单栏，套壳才像正常应用。

Windows 的矩阵调 `scripts/package-windows.sh` + `packaging/windows/xpanel.nsi` 出 NSIS 安装包。
几个决定：

- **per-user 安装**：`RequestExecutionLevel user` + `InstallDir $LOCALAPPDATA\Programs\XPanel`，
  双击装上不弹 UAC。客户端只服务本机（127.0.0.1:8686、免登录），装到用户自己目录语义上就对；
  装到 `Program Files` 反而要提权，而且程序往安装目录写数据会失败。
- 卸载项写在 HKCU（「设置 → 应用」里能看到），带 `QuietUninstallString` 供静默卸载；
  卸载器先 `taskkill` 掉正在跑的实例，再删文件/快捷方式，最后问要不要连配置一起删。
- `.nsi` 是 UTF-8 且不带 BOM，必须给 makensis 加 `-INPUTCHARSET UTF8`，否则 3.10 直接报
  `Bad text encoding`——中文界面的 installer 都会踩这一脚。
- CI 打完包后立刻在自己身上**静默装一遍 → 查文件/快捷方式/注册表版本 → 静默卸载 → 查残留**，
  任何一步对不上就让作业红掉。安装包这种东西不能只验证「文件生成了」。
- Windows 上 `%LOCALAPPDATA%\XPanel` 才是数据目录（见 `defaultDataDir`）；老版本写过的
  `%USERPROFILE%\.xpanel` 与 `<系统盘>\var\lib\xpanel` 会被继续沿用，避免升级后配置「消失」。

定时巡检（每 6 小时）走同一套判断：源码版本有、Release 没有就补发，防止推送事件丢了导致
某个版本永远没出包。

鸿蒙 HAP 依赖 DevEco SDK 与签名证书，CI 里编不了，改为把本机构建好的
`harmony/release/xpanel-harmony-unsigned.hap` 提交进仓库、由 CI 挂到 Release。
注意从 1.2.0 起 HAP 里**带着面板本体**（`libs/arm64-v8a/libxpanel.so`），
所以 `src/` 任何改动都要本机重打一次，不再是「只有改壳才需要重打」；
刷新步骤见 `harmony/release/README.md`。

## 面板自身的检查更新（`src/update.go`）

默认对着官方仓库 `HWYWL/XPanel` 的 Releases 比对，`XPANEL_UPDATE_REPO=owner/repo`
覆盖、设 `off` 关掉。只有用户点「检查更新」才发请求，没有后台轮询——所以默认开着
不违反「面板本身不产生任何对外请求」。

两条通道，先 API 后 Atom：`api.github.com/.../releases/latest` 信息最全，但未带 token
时按 IP 限流（每小时 60 次），代理后面的共享出口很容易撞上 403；这时退到
`github.com/.../releases.atom`——普通 Atom feed，不吃 API 额度，只要有网就能拿到
最新 tag。结果缓存 10 分钟，用户连点几次按钮不会打出十几次请求。

返回体里带 `repo`，前端用它拼「去下载 / Releases」的链接：fork 之后设了自己的
`XPANEL_UPDATE_REPO`，就不该把人引到官方仓库去下一个跟自己不是一套的包。

## Docker 镜像更新检查（`src/dkupd.go`）

以前用 `docker manifest inspect` 直接问 Docker Hub，国内网络下几乎全是「连不上」，
于是每次检查都显示「0 个能连上仓库」。现在的判断顺序：

1. **先看本地**：`docker image inspect` 的 `RepoDigests`。没有 RepoDigest 的镜像是本地
   `docker build` 出来的（或远端仓库已经没了），标「本地」，**不计入失败**。
2. **再问 registry v2**：`GET /v2/<repo>/manifests/<tag>`，带上四种清单的 Accept。
   候选源按顺序是：启用的加速源（按设置里测过的延迟升序）+ `daemon.json` 的
   `registry-mirrors`（去重，标「daemon.json」）+ 原仓库。加速源只代理 Docker Hub，
   `ghcr.io` / `mcr.azure.cn` 这类直接问原仓库。
   - Docker Hub 与部分镜像站要 Bearer token：读到 `WWW-Authenticate` 后走一次匿名
     token 流程再重试，否则永远 401。
   - 一轮检查里某个源连续失败两次就跳过它，不让后面每张镜像都陪它等超时。
   - 用镜像站前缀拉下来的镜像（`docker.m.daocloud.io/foo/bar`）会归回 Docker Hub 再查。
3. **比对**：`Docker-Content-Digest` 与本地 digest 相同即「最新」；不同则看是不是多架构
   索引——索引里本机平台（os/arch）那一条等于本地 digest 也算「最新」，避免 arm64 机器
   把「索引 digest ≠ 平台 digest」误判成有更新。

每行一个镜像，右侧是状态标签：最新 / 有更新 / 本地 / 连不上 / 需登录；
悬停显示原因、用的哪个源、花了多少毫秒。


## 远端采集的往返次数（`src/hostio.go` 的 `hostPrefetch`）

远端模式下每一次 `hostReadFile` 都是一跳：内网几毫秒，走穿透 50-200ms。首页总览原先要读
十几个 `/proc` 文件 + 每块网卡 3 个 `/sys` 文件 + 8 个 `scaling_cur_freq`，串起来在 Tailscale
上实测 **32.8 秒**才出第一屏。现在：

- `hostPrefetch(paths...)` 用一条 `sh -c 'for f in …; do cat "$f"; done'` 全部读回，按路径放进
  一次性/短时缓存（`/proc/stat` 只能消费一次 —— CPU 占比靠两次读数相减）
- `interfaces()`、`cpuFreq()`、`ssFromProc()` 各自在 glob / 列目录之后补一次预取
- `buildOverview` 里 ports / conns / procs / docker / 检查项 彼此独立，改并发跑
- `procBySocketInode` 的 `for f in /proc/*/fd/*; readlink` 在 169 个进程的 OpenWrt 上是
  1600 次 fork，实测 6-8 秒；换成 `ls -l /proc/*/fd/ | awk`（comm 用 awk 内建 `getline` 读）
  只要 111ms，且 ports 与 conns 共用一份 12 秒缓存
- 结果：Tailscale 远端首屏 **2.4 秒**（原 32.8），内网 **0.57 秒**，之后走缓存 1ms

## 跨系统兼容：OpenWrt 24/25 与 macOS（`src/hostplat.go`、`src/svcplat.go`、`src/sysbsd.go`）

面板原来处处假设「Linux + systemd + iproute2 + /proc」。这套假设在两种目标机上直接失效：

| | 普通 Linux | OpenWrt 24/25 | macOS |
|---|---|---|---|
| init | systemd | **procd**（没有 systemctl） | **launchd** |
| 端口/连接 | `ss` | busybox **没有 ss** | **没有 ss**（只有 netstat） |
| 系统读数 | `/proc/*` | `/proc/*` 齐全 | **没有 /proc** |
| 防火墙 | iptables / nft | fw4（nft） | **pf** |
| 数据目录 | `/var/lib/xpanel` | `/var` 是 tmpfs，**重启就丢** | 要 root 才能写 `/var/lib` |

### 判定（`hostPlatDetect`）

- `OS`：先看 `/etc/os-release` 的 `ID`（`openwrt` / `immortalwrt` / `istoreos` / `qwrt` → openwrt），
  没有 os-release 才问 `uname -s`（Darwin → macos）
- `Init`：读 `/proc/1/comm`（`systemd` / `procd`），macOS 直接是 launchd
- 结果缓存 30 秒，切主机时清掉

### 同一个功能的三套实现

- **`ss`**：有就用真的；没有 `/proc` 的（macOS）把 `netstat -an -p tcp|udp` 翻译成 ss 格式；
  其余（OpenWrt）直接读 `/proc/net/{tcp,tcp6,udp,udp6}`，需要进程名时用一条 shell 脚本扫
  `/proc/<pid>/fd` 的 `socket:[inode]`。地址是小端十六进制，要按 32 位字倒序还原；
  UDP 的 `07` 状态就是「在等包」，等同监听。所有解析器一行没改。
- **服务**：procd 走 `/etc/init.d/<name> enabled|start|stop|enable|disable`，
  运行状态问 `ubus call service list`（有实例 running 且有 pid 才算在跑）；
  launchd 走 `launchctl list` + `load -w` / `unload -w`。非 root 看不到系统级守护项时
  状态标「状态未知」，不谎报「已停止」。
- **读数**：`kern.cp_time`（macOS 没有）→ 用 `ps -A -o pcpu=` 求和除核数，造一条单调递增的
  伪累计序列供两次采样做差；内存 `hw.memsize` + `vm_stat`（free+inactive+speculative+purgeable）；
  负载 `vm.loadavg`；进程 `ps -axo`；开机时长 `kern.boottime`（注意 `usec = ` 里也含 `sec = `，
  sed 必须锚定行首的 `{ sec = `）。
- **防火墙**：macOS 先试 `pfctl -s rules`；OpenWrt 的 fw4 本来就是 nftables，原有分支即可。
- **主机卡片脚本**：按 `uname -s` 分叉，macOS 那半段用 sysctl/vm_stat/netstat 填出与 `/proc`
  完全相同的段落格式（`@@CPU1` / `@@NET1` / `@@MEM` …），解析侧一行不用改。

### 数据目录

- Windows：`%LOCALAPPDATA%\XPanel`
- macOS：`~/Library/Application Support/XPanel`（老的 `~/.xpanel` 有数据就沿用）
- OpenWrt（有 `/etc/openwrt_release`）：`/etc/xpanel` —— `/var` 是 tmpfs，装那儿等于每次开机重填
- 其余：`/var/lib/xpanel`，建不了就退 `~/.xpanel`

### 已知拿不到的

- macOS 上「哪个进程占着这个端口」需要 lsof + root，普通账号下端口列表的进程名为空
- macOS 的 `ss -i` 那种单连接字节数没有对应来源，流量排行会显示为空
- 这些地方宁可不显示，也不编数字

## 镜像列表的状态标签

镜像页每一行都会挂一个标签，数据来源是「上次更新检查」的缓存（`updates.detail`，按 `ref` 对上）：

- 有检查结果：**最新 / 有更新 / 本地 / 连不上 / 需登录**，悬停看原因、用的哪个源、花了多少毫秒
- 没检查结果：没有 RepoDigest 的标 **本地镜像**（本地 build 出来的，没远端可比），其余标 **未检查**

一进镜像页就自动核一轮：缓存超过 10 分钟才真的去联网，检查中不重复触发（`dkUpdStartAsync`）。
`docker images` 必须带 `--digests`，否则 JSON 里的 `Digest` 恒为 `<none>`，
「本地构建」和「从仓库拉的」在界面上就分不出来了。
