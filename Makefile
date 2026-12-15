SHELL := /bin/bash
GO    ?= go
# 版本号与 src/main.go 的 version 常量保持一致；这里用 -X 注入只是为了
# 让 CI 可以不改源码就打不同版本，正常构建两组值相同。
VER   ?= 1.2.5
BUILD ?= $(shell date +%Y%m%d-%H%M)
LDFLAGS := -s -w -X main.version=$(VER) -X main.buildNum=$(BUILD)
# 递归赋值：GUI 是按目标平台定的，必须等到具体目标才知道要不要 -H windowsgui
FLAGS    = -trimpath -ldflags "$(strip $(LDFLAGS) $(GUI))"

# 发布矩阵：三系统 × 两架构。CI 也是按这个矩阵逐个调的，改这里就够了。
DIST_TARGETS  := linux-amd64 linux-arm64 darwin-amd64 darwin-arm64 windows-amd64 windows-arm64
DESKTOP_LINUX := linux-amd64 linux-arm64

.PHONY: help build all linux windows macos desktop-linux pkg pkg-deb pkg-rpm pkg-win pkg-macos \
        $(addprefix dist-,$(DIST_TARGETS)) $(addprefix dist-desktop-,$(DESKTOP_LINUX)) \
        run run-window fmt vet clean winres icons ohos-so

# 默认纯 Go（CGO 关）：服务器形态的产物必须能在没有图形库的机器上跑。
CGO  ?= 0
TAGS ?=
GUI  ?=

# Windows / macOS 是「桌面客户端」：带 window 标签，走 Wails v3 原生窗口。
# Windows 用纯 Go 的 WebView2 实现，不需要 CGO；macOS 的 WKWebView 必须 CGO，
# 所以 macOS 只能在 mac 机器上编（CI 用 macos-latest runner）。
dist-windows-amd64 dist-windows-arm64: TAGS := window
dist-windows-amd64 dist-windows-arm64: CGO  := 0
dist-windows-amd64 dist-windows-arm64: GUI  := -H windowsgui
dist-darwin-amd64  dist-darwin-arm64:  TAGS := window
dist-darwin-amd64  dist-darwin-arm64:  CGO  := 1

# Linux 服务端产物：不带 window 标签，纯 Go 静态二进制，不依赖 GTK / WebKit，
# 装到 NAS、容器、无图形环境里都能直接跑（deb/rpm 装的就是这一份）。
dist-linux-amd64 dist-linux-arm64: CGO := 0

help:
	@echo "build   本机架构编译到 ./xpanel（不带窗口）"
	@echo "all     linux / darwin / windows 两架构共六个产物，全编到 dist/"
	@echo "linux   linux amd64 + arm64（服务器形态，纯 Go）"
	@echo "desktop-linux Linux 桌面客户端（Wails 窗口，需 CGO + GTK3/WebKit2GTK 4.1）"
	@echo "windows Windows amd64 + arm64（客户端，Wails 窗口）"
	@echo "macos   macOS arm64 + amd64（客户端，需在 mac 上编）"
	@echo "dist-<goos>-<goarch>  只编一个（如 dist-windows-arm64）"
	@echo "pkg     把两个 Linux 产物打成 deb + rpm（需要 dpkg-deb / rpmbuild）"
	@echo "pkg-deb / pkg-rpm    只打其中一种"
	@echo "pkg-win 把两个 Windows 产物打成安装包（需要 makensis）"
	@echo "pkg-macos 打出 .app.zip + .dmg（只能在 mac 上跑）"
	@echo "run     本机跑起来（数据写 ./data，端口 127.0.0.1:8686）"
	@echo "run-window 本机带窗口跑（开发调试窗口用）"
	@echo "icons   重画 logo（PNG/SVG 同源几何）并顺带重生成 exe 图标资源"
	@echo "ohos-so 把面板服务编成鸿蒙用的 libxpanel.so（鸿蒙客户端是完整客户端，不是壳）"
	@echo "winres  换图标后重生成 src/rsrc_windows_*.syso（exe 自带的图标资源）"
	@echo "fmt / vet / clean"

# exe 里的图标资源：Windows 的资源管理器、任务栏、Alt-Tab、标题栏都从 exe 取图标，
# 没有这段资源就只显示系统的默认空图标。生成物已提交仓库，换图标后才需要重跑。
winres:
	cd scripts/winres && go mod download
	cd scripts/winres && go run . ../../packaging/windows/xpanel.ico ../../src/rsrc_windows_amd64.syso amd64
	cd scripts/winres && go run . ../../packaging/windows/xpanel.ico ../../src/rsrc_windows_arm64.syso arm64

# 改 logo 只改 scripts/logoicon 里的几何，PNG 与 .ico 一起重画，
# 再把 .ico 编进 exe 的资源段。SVG 是同一套几何手抄过去给浏览器用的。
icons:
	cd scripts/logoicon && go run . -out ../../src/web/assets -ico ../../packaging/windows/xpanel.ico
	$(MAKE) winres

# 鸿蒙客户端：面板本体（Go）编成 c-archive，HAP 里静态链成 libentry.so，
# 进程内起 HTTP 服务、Web 组件加载 127.0.0.1，和 Windows 桌面版同一份代码。
# NDK 路径见 scripts/ohos/build-so.sh（Windows 上要无空格的目录联接）。
ohos-so:
	scripts/ohos/build-so.sh

build:
	cd src && CGO_ENABLED=0 $(GO) build $(FLAGS) -o ../xpanel .

all: linux windows macos

# 通用规则：dist-linux-arm64 -> GOOS=linux GOARCH=arm64，Windows 加 .exe 后缀
# 用静态模式规则（不是隐式规则），这样目标可以同时声明成 .PHONY
$(addprefix dist-,$(DIST_TARGETS)): dist-%:
	@mkdir -p dist
	@cd src && CGO_ENABLED=$(CGO) \
	  GOOS=$(word 1,$(subst -, ,$*)) GOARCH=$(word 2,$(subst -, ,$*)) \
	  $(GO) build $(FLAGS) $(if $(strip $(TAGS)),-tags '$(TAGS)') \
	  -o ../dist/xpanel-$*$(if $(findstring windows,$*),.exe)
	@ls -lh dist/xpanel-$*$(if $(findstring windows,$*),.exe)

linux: dist-linux-amd64 dist-linux-arm64

# Linux 桌面客户端：同一份代码 + window 标签，依赖 GTK3 与 webkit2gtk-4.1。
# 单独命名 xpanel-desktop-*，避免跟 deb/rpm 里的服务器二进制混淆。
# 这里必须用「静态模式规则」（目标逐个列出来），只挂 target-specific 变量不写 recipe
# 的 dist-desktop-% 会让 make 认为这个目标无事可做。
$(addprefix dist-desktop-,$(DESKTOP_LINUX)): TAGS := window gtk3
$(addprefix dist-desktop-,$(DESKTOP_LINUX)): CGO  := 1
$(addprefix dist-desktop-,$(DESKTOP_LINUX)): dist-desktop-%:
	@mkdir -p dist
	@cd src && CGO_ENABLED=$(CGO) \
	  GOOS=$(word 1,$(subst -, ,$*)) GOARCH=$(word 2,$(subst -, ,$*)) \
	  $(GO) build $(FLAGS) -tags '$(TAGS)' -o ../dist/xpanel-desktop-$*
	@ls -lh dist/xpanel-desktop-$*

desktop-linux: $(addprefix dist-desktop-,$(DESKTOP_LINUX))

# Windows 版是「客户端」：本机采集按 /proc、/sys 写的，读不到 Windows 自己的数据，
# 用法是装在一台 Windows 上，SSH 连到 Linux 主机看那台机器。
windows: dist-windows-amd64 dist-windows-arm64

macos: dist-darwin-arm64 dist-darwin-amd64

# 两个主流发行版格式：deb（Debian/Ubuntu）与 rpm（RHEL/Fedora/openSUSE）
pkg: dist-linux-amd64 dist-linux-arm64
	./scripts/package-linux.sh amd64 "$(VER)" "$(BUILD)"
	./scripts/package-linux.sh arm64 "$(VER)" "$(BUILD)"

pkg-deb: dist-linux-amd64 dist-linux-arm64
	./scripts/package-linux.sh amd64 "$(VER)" "$(BUILD)" deb
	./scripts/package-linux.sh arm64 "$(VER)" "$(BUILD)" deb

pkg-rpm: dist-linux-amd64 dist-linux-arm64
	./scripts/package-linux.sh amd64 "$(VER)" "$(BUILD)" rpm
	./scripts/package-linux.sh arm64 "$(VER)" "$(BUILD)" rpm

# Windows 安装包（NSIS，per-user，装到 %LOCALAPPDATA%\Programs\XPanel，不需要管理员）
# 本机要先有 makensis：choco install nsis，或解压 nsis zip 后用 NSIS_DIR 指向它。
pkg-win: dist-windows-amd64 dist-windows-arm64
	./scripts/package-windows.sh amd64 "$(VER)" "$(BUILD)"
	./scripts/package-windows.sh arm64 "$(VER)" "$(BUILD)"

# macOS 的 .app / .dmg 只能在 mac 上打（要 hdiutil）
pkg-macos: dist-darwin-arm64 dist-darwin-amd64
	./scripts/package-macos.sh arm64 "$(VER)" "$(BUILD)"
	./scripts/package-macos.sh amd64 "$(VER)" "$(BUILD)"

run:
	cd src && $(GO) run . -listen 127.0.0.1:8686 -data ../data

run-window:
	cd src && $(GO) run -tags window . -listen 127.0.0.1:8686 -data ../data

fmt:
	cd src && gofmt -w *.go

vet:
	cd src && GOOS=linux CGO_ENABLED=0 $(GO) vet ./...

clean:
	rm -rf dist xpanel data
