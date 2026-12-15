# XPanel

**单二进制的服务器面板。** 系统总览、体检、硬件、硬盘、Docker、网络、服务、安全、清理、空间分析、SSH 终端都在一个二进制里，前端用 `go:embed` 打包，不依赖任何运行时、不联网也能用。Linux / Windows / macOS 都能跑，鸿蒙有一个把面板本体一起打进去的原生客户端。

```bash
make linux                       # 交叉编译 amd64 + arm64
sudo ./scripts/install.sh        # 装二进制 + systemd unit 并启动
# 浏览器打开 http://<服务器IP>:8686，首次访问设置管理员账号
```

## 界面预览

Windows / macOS / Linux 桌面版是同一套界面，下图是客户端连上一台 Linux 主机后的样子：

| 首页总览 | 一键体检 |
|:---:|:---:|
| <img src="docs/images/pc-overview.jpg" width="440" alt="首页总览"> | <img src="docs/images/pc-checkup.jpg" width="440" alt="一键体检"> |
| **Docker** | **硬件信息** |
| <img src="docs/images/pc-docker.jpg" width="440" alt="Docker"> | <img src="docs/images/pc-hardware.jpg" width="440" alt="硬件信息"> |
| **SSH 终端** | **鸿蒙手机 / 平板** |
| <img src="docs/images/pc-terminal.jpg" width="440" alt="SSH 终端"> | 同一套前端，<br>布局随屏幕宽度自适应 |

## 它做什么

| 分组 | 页面 |
|---|---|
| 看护 | 一键体检、威胁防护、连接监控、网络工具（连通/测速/流量/路由/局域网/抓包）、服务进程、通知中心 |
| 本机 | 硬盘与存储（SMART/快照/擦洗/自检）、硬件信息（传感器/功耗/压测/内核日志）、Docker（七页签：容器/Compose/镜像/网络/操作记录/设置）、系统清理、空间分析 |
| 远程 | SSH 终端（WebSocket + PTY，支持主机簿） |
| 系统 | 软件设置（通用/通知/AI 助手/网络）、关于产品 |

首页把所有指标收在一屏：健康分、CPU/内存/存储/网络/温度、吃资源的进程、告警与体检结论。

## 看别的机器：SSH 数据源

面板只装一处也能看多台机器。侧栏底部「数据源」选中一个 SSH 主机后，整站数据都改成
从那台机器读：**目标机不装任何东西**，有 SSH 账号就行。

- 连接、切换、断线重连都在侧栏/顶部横幅里，重启后自动恢复上次的选择（`data/source.json`）
- 只需要读权限；非 root 时进程 IO、Docker 会有可见的限制（页面会写明原因）
- 只能本机做的动作（抓包、磁盘扫描、CPU 压测、空间分析扫盘）在远端下自动禁用并说明

实现分层与边界见 [docs/design/flow-source.md](docs/design/flow-source.md)。

## 跑在哪：三系统两架构 + Linux 桌面版 + 一个鸿蒙 HAP

`make all` 一次编出 Linux / macOS / Windows 三系统两架构共六个可执行文件；
Linux 服务器那份（deb/rpm 装的也是它）是纯 Go 静态二进制，不依赖任何运行时。
版本号一变，GitHub Actions 自动重编这些产物，连同鸿蒙 HAP 一起挂到 Releases（见下节）。

| 平台 | 产物 | 本机采集 | 拿它干什么 |
|---|---|---|---|
| Linux amd64 / arm64 | `xpanel-linux-*` | 完整 | 装上去就是面板本体（纯 Go，无图形库依赖） |
| Debian / Ubuntu | `xpanel_<版本>_amd64.deb` / `_arm64.deb` | 完整 | `dpkg -i` 装完即注册 systemd 服务 |
| RHEL / Fedora / openSUSE | `xpanel-<版本>-1.x86_64.rpm` / `.aarch64.rpm` | 完整 | `rpm -Uvh` 同上 |
| Windows amd64 / arm64 | `xpanel-<版本>-windows-*-setup.exe` | 只有主机名、磁盘容量 | **安装包**：双击装到当前用户（不要管理员），带开始菜单/桌面快捷方式与卸载器 |
| Windows amd64 / arm64 | `xpanel-windows-*.exe` | 同上 | 免安装单文件：双击弹自己的窗口，SSH 连一台 Linux 主机看那台机器 |
| macOS arm64 / amd64 | `xpanel-darwin-*`、`xpanel-<版本>-macos-*.app.zip` / `.dmg` | 同上 | 同上；解压或挂载后拖进「应用程序」，双击即开 |
| Linux 桌面 amd64 / arm64 | `xpanel-desktop-linux-*` | 完整 | 同上，Wails 窗口版（需 GTK3 + WebKit2GTK 4.1） |
| HarmonyOS | `xpanel-harmony-unsigned.hap` | 不适用 | **完整客户端**：面板本体随包安装，打开即用，不用连别的机器 |

Windows / macOS 的读数照着 Linux 的 `/proc`、`/sys` 写，硬画本机只会得到一排 0，
所以这两个平台上「本机」会显示一句说明并引导去连 SSH 主机；首页、体检、磁盘、Docker
这些页在连上主机后与 Linux 版没有任何区别。抓包只在 Linux 上可用（AF_PACKET），
其他平台会提示用 tcpdump / Wireshark。

鸿蒙的应用沙箱只执行方舟字节码，不能 fork/exec 一个 ELF 二进制，所以 `harmony/` 走的是
**进程内带服务**这条路：同一份 Go 代码编成 `libxpanel.so` 随 HAP 装进
`libs/arm64-v8a/`，`libentry.so` 只做一层 NAPI 桥，ArkTS 调一次 `XPStart(filesDir)`
就在应用进程里起 HTTP 服务（绑 `127.0.0.1` 的随机端口），Web 组件加载它。
装好打开就是面板，不需要填任何地址，也不需要另一台机器上跑着 XPanel。

TLS 是这条路上最大的坑：Go runtime 的 `runtime.tls_g` 在 linux/arm64 用 initial-exec
重定位，而鸿蒙的 so 是 dlopen 进来的，musl 会拒绝加载。解法是借 `GOOS=android` 的
runtime（它把 `tls_g` 编成普通全局变量），细节见
[docs/design/flow-platform.md](docs/design/flow-platform.md)。

```bash
make ohos-so                                     # Go → libxpanel.so（需要鸿蒙 NDK）
DEVECO_SDK_HOME="<DevEco>/sdk" "<DevEco>/tools/node/node.exe" \
  "<DevEco>/tools/hvigor/bin/hvigorw.js" --mode module -p product=default assembleHap --no-daemon
```

产物未签名，装机前要签（DevEco 自动签名，或用本机签名材料走命令行），
见 [harmony/release/README.md](harmony/release/README.md)。

## 自动发版

`.github/workflows/release.yml` 负责：**版本号一改，各平台的可执行文件自动编好，连同 deb/rpm、macOS .app/.dmg、鸿蒙 HAP 一起挂到 Releases。**

| 触发方式 | 行为 |
|---|---|
| 推 `main`，且这次提交改了 `src/main.go` 的 `version` 常量 | 编译六架构 → 建 tag `v<版本>` → 发 Release（tag 已存在则跳过，不重复发） |
| 推 `v1.2.3` 形式的 tag | 用 tag 里的版本号编译并发版（源码常量对不上也以 tag 为准） |
| Actions 页面手动 Run workflow | 可填版本号，或勾「强制编译」在不改源码的情况下重出一版 |
| **定时巡检**（每 6 小时） | 源码里的版本有、Release 没有的，自动补发一次；已有则什么都不做 |

发版流程：

```bash
# 1. 改 src/main.go 里 version = "1.0.0" 为下一个版本
# 2. 提交并推 main
git commit -am "chore: release 1.1.0" && git push
# 3. 等 Actions 跑完，Release 里就是各平台产物 + HAP + checksums.txt
```

细节：

- **产物不压缩**：直接挂 `xpanel-linux-amd64`、`xpanel-windows-amd64.exe` 这样的原始二进制，
  下载即用（Linux/macOS 记得 `chmod +x`）。也因此有了稳定链接：
  `https://github.com/HWYWL/XPanel/releases/latest/download/xpanel-linux-amd64`。
- 只改文档、前端、README 的提交不会触发编译——判断逻辑是比对 `version` 常量的字面值，
  不是比对 `main.go` 有没有改动（改注释里出现 `version =` 也不会误触）。
- 编译矩阵固定为 `linux/darwin/windows × amd64/arm64`，每个目标先过 `gofmt` 与
  目标平台的 `go vet`，再给可执行位、上传原始文件；Linux 那两条额外用
  `scripts/package-linux.sh` 打出 `deb` 与 `rpm`（包内自带 systemd unit 与安装脚本）。
- Release 说明自动带「相对上个 tag 的提交列表」，产物表格与 SHA-256 校验和一并附上。
- 工作流用的 `GITHUB_TOKEN` 建 tag/发 Release 不会反过来再触发一次工作流，不存在自激循环。
- 鸿蒙 HAP 不在 CI 里编译（runner 上没有 DevEco SDK 与签名证书），CI 只负责把仓库里
  预编译好的 `harmony/release/xpanel-harmony-unsigned.hap` 挂上去。现在 HAP 里带着
  Go 服务，`src/` 任何改动都要本机重打一次，见
  [harmony/release/README.md](harmony/release/README.md)。

## 桌面版就是客户端：第一屏是「我的主机」

Windows / macOS / Linux 桌面的产物是**给自己用的客户端**，不是要部署到服务器的服务：

1. 双击 `xpanel-<版本>-windows-amd64-setup.exe` 装一下（或者直接双击免安装的 `xpanel-windows-amd64.exe`；
   macOS 打开 `XPanel.app`）—— 直接弹出一个 **XPanel 自己的窗口**：
   没有地址栏、没有标签栏，任务栏 / Dock 图标就是 XPanel；
2. 第一屏是**主机列表**：一台机器一行，直接显示那台机器的 CPU、内存、磁盘用量与网络速率，
   5 秒刷新一次；点任意一行就进那台机器的面板，面板左上角的「‹ 我的主机」可以退回来；
3. 还没添加过主机时，列表位置直接展开添加表单：地址、用户名、密码 → 回车就进去了；
4. 关窗口就等于退出程序，后台的 HTTP 服务一起停，不会留残进程。

主机列表的读数是**并行单独探测**的：后台给每台机器留住一条 SSH 连接（空闲 2 分钟回收），
一次只跑一个脚本、在里面采两次 `/proc/stat` 与 `/proc/net/dev` 算出 CPU 与网络速率，
所以一屏六七台也只是几百毫秒。连不上的机器会单独标成一行「连不上 · 原因」，
不会拖住其它卡片，也不会让整页报错。

连上之后和浏览器访问服务器面板完全一样：CPU、内存、磁盘、进程、Docker、终端全都有。
**目标服务器上不需要安装任何东西**，开着 `sshd` 就行。

Windows 安装包是 **per-user** 的：装到 `%LOCALAPPDATA%\Programs\XPanel`、配置与数据放
`%LOCALAPPDATA%\XPanel`，**全程不弹 UAC**，卸载在「设置 → 应用」里点一下就行
（卸载器会问要不要连配置一起删）。它在 CI 里会被自动静默安装一遍再卸载一遍，
确认装得上、卸得干净才发版。

窗口是怎么来的：三个平台共用一份 [Wails v3](https://v3.wails.io/) 窗口代码（`src/appwindow.go`，
`window` 构建标签），底下的 webview 是各系统自带的——Windows 用 **WebView2**（Win10 1803+ / Win11
自带运行时，`WebView2Loader.dll` 已按架构内嵌进 exe，仍是单文件）、macOS 用 **WKWebView**、
Linux 用 **WebKitGTK**（`-tags "window gtk3"`，对应 webkit2gtk-4.1）。

Linux 的服务器二进制**不带**这个标签：它必须是纯 Go、静态链接，才能装到 NAS、容器、
没有图形库的机器上。所以 Linux 桌面客户端单独叫 `xpanel-desktop-linux-<arch>`，
`make desktop-linux` 编它（arm64 在 CI 上由 `ubuntu-24.04-arm` 原生编）。

| 行为 | 桌面版（Windows / macOS / Linux 桌面） | 服务器版（Linux） |
|---|---|---|
| 启动形态 | 弹自己的窗口 | 只监听端口，不弹任何东西 |
| 默认监听 | `127.0.0.1:8686`（只有本机能访问） | `0.0.0.0:8686` |
| 登录鉴权 | 不需要（单机单用户，本地可信） | 首次打开强制设管理员密码 |

`-window=false` 可以关掉窗口改回浏览器；`-open=false` 则连浏览器也不开（纯后台跑）。
想换窗口尺寸或标题，改 `src/appwindow.go` 里的 `WebviewWindowOptions`。

想让局域网里别人也用你这台机器上的面板：

```bash
./xpanel-windows-amd64.exe -listen 0.0.0.0:8686     # 换成服务器形态，恢复登录鉴权
```

Linux 桌面想用客户端形态（免登录、自动开浏览器）：`XPANEL_CLIENT=1 ./xpanel-linux-amd64`。
服务器上不要这么干——`XPANEL_CLIENT=1` 会跳过鉴权。

## 快速开始

```bash
make build     # 本机架构，产物 ./xpanel（不带窗口）
make linux     # linux amd64 / arm64（服务器形态，纯 Go）
make all       # linux / macOS / Windows 各 amd64 + arm64，全在 dist/
make desktop-linux  # Linux 桌面客户端（窗口版，需 CGO + GTK3/WebKit2GTK 4.1）
make pkg       # 再把两个 Linux 产物打成 deb + rpm（pkg-deb / pkg-rpm 只打一种）
make pkg-win   # 把两个 Windows 产物打成安装包（需要 makensis，见下）
make run       # 开发模式：127.0.0.1:8686，数据写 ./data
make run-window  # 开发模式 + 窗口（调试窗口本身时用）
```

macOS 的窗口必须 CGO，只能在 mac 上编：`make macos`；`.app` / `.dmg` 用
`bash scripts/package-macos.sh arm64` 打。CI 就是这么分工的（Linux 桌面在 ubuntu runner、
Linux 桌面 arm64 在 ubuntu-24.04-arm、macOS 在 macos-latest、Windows 在 windows-2022）。

Windows 安装包用 NSIS 打，本机要先有 `makensis`（`choco install nsis`，或把官方 zip 解压后
`NSIS_DIR=<解压目录> make pkg-win`）。装到 CI 之外的方式只有这一种，产物是
`dist/xpanel-<版本>-windows-<架构>-setup.exe`。

包管理器安装（最有仪式感的方式，装完就是开机自启的服务）：

```bash
sudo dpkg -i xpanel_1.0.0_amd64.deb                 # Debian / Ubuntu
sudo rpm -Uvh xpanel-1.0.0-1.x86_64.rpm             # RHEL / Fedora / openSUSE
systemctl status xpanel                             # 服务已在 0.0.0.0:8686 起来
```

deb / rpm 装的是 `/usr/bin/xpanel` 加 `/usr/lib/systemd/system/xpanel.service`，
数据目录 `/var/lib/xpanel`（0700）；`postinst` 会自动 `daemon-reload` + `enable` + `restart`。
手工部署走 `scripts/install.sh` 那套，装到 `/usr/local/bin`，两套 unit 互不覆盖。

手工运行：

```bash
sudo ./xpanel -listen 0.0.0.0:8686 -data /var/lib/xpanel
```

面板以服务器形态跑时需要 root：读 SMART、systemd、`/proc/kmsg`、`docker` 都要权限。首次打开会强制设置管理员密码（bcrypt，存数据目录，权限 0600）。桌面客户端形态只监听回环、不涉及这些，也就不要求登录。

## 环境变量

| 变量 | 默认 | 说明 |
|---|---|---|
| `XPANEL_LISTEN` | Linux `0.0.0.0:8686`，桌面版 `127.0.0.1:8686` | 监听地址 |
| `XPANEL_SOCK` | 空 | 额外监听一个 unix socket |
| `XPANEL_DATA_DIR` | `/var/lib/xpanel` | 数据目录（不可写时退回家目录 `.xpanel`） |
| `XPANEL_CLIENT` | 空 | `1` 强制客户端形态：免登录（只应在自己电脑上用） |
| `XPANEL_PREFIX` | 空 | 反向代理保留的子路径前缀，如 `/panel` |
| `XPANEL_NO_AUTH` | 空 | `1` 关掉登录（仅限前面有可信网关时） |
| `XPANEL_SETUP_TOKEN` | 空 | 公网首启时用 `X-Setup-Token` 请求头授权设置 |
| `XPANEL_VOL_ROOT` | `/` | 存储卷根（目录浏览器、清理范围的上界） |
| `XPANEL_DOCKER_DIR` | `/var/lib/docker` | Docker 数据目录（用于从磁盘列表排除 overlay） |
| `XPANEL_UPDATE_REPO` | `HWYWL/XPanel` | 「检查更新」对着哪个仓库的 Releases；fork 改成自己的，设 `off` 关掉在线检查 |

## 目录

```
src/            Go 源码：main.go 注册路由与启动采样协程，其余按页面分文件
src/web/        前端（原生 JS，无构建）：app.js 骨架 + 每页一个脚本
docs/design/    视觉、认证、数据源与跨平台规范（改界面前先读）
docs/images/    README 里的界面预览图
scripts/        install.sh / uninstall.sh / 前端全局重名检查
systemd/        xpanel.service 模板
```

前端所有脚本共用一个全局作用域，页面脚本靠 `PAGES.<id>` 注册；新增脚本前跑 `python scripts/check_globals.py`，跨脚本重名会被静默覆盖。

## 安全说明

- 单管理员账号；会话只存内存，**重启面板 = 所有人重新登录**（升级后要重登是预期行为）。
- 默认 12 小时过期，「记住我」30 天；同一 IP 连续失败 5 次锁 15 分钟。
- 改密码会踢掉所有会话。
- 数据只落在数据目录：`auth.json`、`settings.json`、`ssh_hosts.json`、`source.json`、各类采样缓存，均为 0600。

## 许可

MIT，见 [LICENSE](LICENSE)。
