# light-sandbox 常用命令
ROOT := $(abspath $(dir $(lastword $(MAKEFILE_LIST))))
GOPROXY ?= https://goproxy.cn,direct
export GOPROXY
export PATH := $(HOME)/.goctl/cache:$(shell go env GOPATH)/bin:$(PATH)

GOCTL ?= $(shell go env GOPATH)/bin/goctl
BIN := $(ROOT)/bin/light-sandbox

.PHONY: help tidy build test test-security test-security-verbose test-e2e \
	docker-build docker-test run gen-api gen-rpc check-cgroup

help: ## 显示可用目标
	@awk 'BEGIN {FS = ":.*##"; printf "\nUsage:\n  make \033[36m<target>\033[0m\n\nTargets:\n"} \
		/^[a-zA-Z0-9_-]+:.*?##/ { printf "  \033[36m%-22s\033[0m %s\n", $$1, $$2 }' $(MAKEFILE_LIST)

tidy: ## go mod tidy
	cd $(ROOT) && go mod tidy

build: ## 编译 bin/light-sandbox（安全测试依赖此二进制做引导）
	cd $(ROOT) && mkdir -p bin && go build -o $(BIN) .

test: ## 普通单测
	cd $(ROOT) && go test ./common/... ./pkg/... ./internal/...

test-security: build ## 安全回归（需 Linux + 可写 cgroup）
	cd $(ROOT) && LIGHT_SANDBOX_BIN=$(BIN) go test ./test/security/ -count=1 -timeout 120s

test-security-verbose: build ## 安全回归（详细输出）
	cd $(ROOT) && LIGHT_SANDBOX_BIN=$(BIN) go test ./test/security/ -count=1 -timeout 120s -v

test-e2e: build ## 真实 HTTP/gRPC + 多语言 + OJ/LLM 场景联调
	cd $(ROOT) && LIGHT_SANDBOX_BIN=$(BIN) go test ./test/integration/ -count=1 -timeout 300s -v

docker-build: ## 用 golang:latest 构建运行镜像
	docker build -t light-sandbox:local $(ROOT)

docker-test: ## privileged 容器内跑 security + e2e/OJ/LLM（golang:latest 工具链）
	docker build --build-arg GOPROXY=$(GOPROXY) -f $(ROOT)/deploy/docker/Dockerfile.test -t light-sandbox:test $(ROOT)
	docker run --rm --privileged --cgroupns=host \
		-e GOPROXY=$(GOPROXY) \
		-e LIGHT_SANDBOX_BIN=/src/bin/light-sandbox \
		light-sandbox:test \
		go test ./test/security/ ./test/integration/ -count=1 -timeout 400s -v

run: build ## 启动服务（etc/sandbox.yaml）
	cd $(ROOT) && $(BIN) -f etc/sandbox.yaml

gen-api: ## goctl 重新生成 HTTP API
	cd $(ROOT) && $(GOCTL) api go -api desc/sandbox.api -dir . --style go_zero

gen-rpc: ## 重新生成 gRPC pb
	cd $(ROOT) && protoc --go_out=. --go_opt=paths=source_relative \
		--go-grpc_out=. --go-grpc_opt=paths=source_relative pb/sandbox.proto

check-cgroup: ## 检查本机 cgroup 是否可用
	bash $(ROOT)/deploy/scripts/check_cgroup.sh
