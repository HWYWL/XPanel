SHELL := /bin/bash
GO    ?= go
# 版本号与 src/main.go 的 version 常量保持一致；这里用 -X 注入只是为了
# 让 CI 可以不改源码就打不同版本，正常构建两组值相同。
VER   ?= 1.0.0
BUILD ?= $(shell date +%Y%m%d-%H%M)
LDFLAGS := -s -w -X main.version=$(VER) -X main.buildNum=$(BUILD)
FLAGS   := -trimpath -ldflags "$(LDFLAGS)"

.PHONY: help build linux run fmt vet clean

help:
	@echo "build  本机架构编译到 ./xpanel"
	@echo "linux  amd64 + arm64 交叉编译到 dist/"
	@echo "run    本机跑起来（数据写 ./data，端口 127.0.0.1:8686）"
	@echo "fmt / vet / clean"

build:
	cd src && CGO_ENABLED=0 $(GO) build $(FLAGS) -o ../xpanel .

linux:
	mkdir -p dist
	cd src && CGO_ENABLED=0 GOOS=linux GOARCH=amd64 $(GO) build $(FLAGS) -o ../dist/xpanel-amd64 .
	cd src && CGO_ENABLED=0 GOOS=linux GOARCH=arm64 $(GO) build $(FLAGS) -o ../dist/xpanel-arm64 .
	@ls -lh dist/

run:
	cd src && $(GO) run . -listen 127.0.0.1:8686 -data ../data

fmt:
	cd src && gofmt -w *.go

vet:
	cd src && GOOS=linux $(GO) vet ./...

clean:
	rm -rf dist xpanel data
