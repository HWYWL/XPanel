SHELL := /bin/bash
GO    ?= go
# 版本号与 src/main.go 的 version 常量保持一致；这里用 -X 注入只是为了
# 让 CI 可以不改源码就打不同版本，正常构建两组值相同。
VER   ?= 1.0.0
BUILD ?= $(shell date +%Y%m%d-%H%M)
LDFLAGS := -s -w -X main.version=$(VER) -X main.buildNum=$(BUILD)
FLAGS   := -trimpath -ldflags "$(LDFLAGS)"

# 发布矩阵：三系统 × 两架构。CI 也是按这个矩阵逐个调的，改这里就够了。
DIST_TARGETS := linux-amd64 linux-arm64 darwin-amd64 darwin-arm64 windows-amd64 windows-arm64

.PHONY: help build all linux windows macos pkg pkg-deb pkg-rpm $(addprefix dist-,$(DIST_TARGETS)) run fmt vet clean

help:
	@echo "build   本机架构编译到 ./xpanel"
	@echo "all     linux / darwin / windows 两架构共六个产物，全编到 dist/"
	@echo "linux   linux amd64 + arm64"
	@echo "windows Windows amd64 + arm64"
	@echo "macos   macOS arm64 + amd64"
	@echo "dist-<goos>-<goarch>  只编一个（如 dist-windows-arm64）"
	@echo "pkg     把两个 Linux 产物打成 deb + rpm（需要 dpkg-deb / rpmbuild）"
	@echo "pkg-deb / pkg-rpm    只打其中一种"
	@echo "run     本机跑起来（数据写 ./data，端口 127.0.0.1:8686）"
	@echo "fmt / vet / clean"

build:
	cd src && CGO_ENABLED=0 $(GO) build $(FLAGS) -o ../xpanel .

all: linux windows macos

# 通用规则：dist-linux-arm64 -> GOOS=linux GOARCH=arm64，Windows 加 .exe 后缀
# 用静态模式规则（不是隐式规则），这样目标可以同时声明成 .PHONY
$(addprefix dist-,$(DIST_TARGETS)): dist-%:
	@mkdir -p dist
	@cd src && CGO_ENABLED=0 \
	  GOOS=$(word 1,$(subst -, ,$*)) GOARCH=$(word 2,$(subst -, ,$*)) \
	  $(GO) build $(FLAGS) -o ../dist/xpanel-$*$(if $(findstring windows,$*),.exe)
	@ls -lh dist/xpanel-$*$(if $(findstring windows,$*),.exe)

linux: dist-linux-amd64 dist-linux-arm64

# Windows 版是「控制台」：本机采集按 /proc、/sys 写的，读不到 Windows 自己的数据，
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

run:
	cd src && $(GO) run . -listen 127.0.0.1:8686 -data ../data

fmt:
	cd src && gofmt -w *.go

vet:
	cd src && GOOS=linux $(GO) vet ./...

clean:
	rm -rf dist xpanel data
