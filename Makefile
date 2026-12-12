SHELL := /bin/bash
GO    ?= go
# 版本号与 src/main.go 的 version 常量保持一致；这里用 -X 注入只是为了
# 让 CI 可以不改源码就打不同版本，正常构建两组值相同。
VER   ?= 1.0.0
BUILD ?= $(shell date +%Y%m%d-%H%M)
LDFLAGS := -s -w -X main.version=$(VER) -X main.buildNum=$(BUILD)
FLAGS   := -trimpath -ldflags "$(LDFLAGS)"

.PHONY: help build all linux windows macos run fmt vet clean

help:
	@echo "build   本机架构编译到 ./xpanel"
	@echo "all     linux / windows / macos 五个产物全编到 dist/"
	@echo "linux   linux amd64 + arm64"
	@echo "windows windows amd64"
	@echo "macos   macOS arm64 + amd64"
	@echo "run     本机跑起来（数据写 ./data，端口 127.0.0.1:8686）"
	@echo "fmt / vet / clean"

build:
	cd src && CGO_ENABLED=0 $(GO) build $(FLAGS) -o ../xpanel .

all: linux windows macos

linux:
	@mkdir -p dist
	cd src && CGO_ENABLED=0 GOOS=linux GOARCH=amd64 $(GO) build $(FLAGS) -o ../dist/xpanel-linux-amd64 .
	cd src && CGO_ENABLED=0 GOOS=linux GOARCH=arm64 $(GO) build $(FLAGS) -o ../dist/xpanel-linux-arm64 .
	@ls -lh dist/

# Windows 版是「控制台」：本机采集按 /proc、/sys 写的，读不到 Windows 自己的数据，
# 用法是装在一台 Windows 上，SSH 连到 Linux 主机看那台机器。
windows:
	@mkdir -p dist
	cd src && CGO_ENABLED=0 GOOS=windows GOARCH=amd64 $(GO) build $(FLAGS) -o ../dist/xpanel-windows-amd64.exe .
	@ls -lh dist/xpanel-windows-amd64.exe

macos:
	@mkdir -p dist
	cd src && CGO_ENABLED=0 GOOS=darwin GOARCH=arm64 $(GO) build $(FLAGS) -o ../dist/xpanel-macos-arm64 .
	cd src && CGO_ENABLED=0 GOOS=darwin GOARCH=amd64 $(GO) build $(FLAGS) -o ../dist/xpanel-macos-amd64 .
	@ls -lh dist/xpanel-macos-*

run:
	cd src && $(GO) run . -listen 127.0.0.1:8686 -data ../data

fmt:
	cd src && gofmt -w *.go

vet:
	cd src && GOOS=linux $(GO) vet ./...

clean:
	rm -rf dist xpanel data
