SOURCE_FILES?=./...
TEST_PATTERN?=.
TEST_OPTIONS?=

export PATH := ./bin:$(PATH)
export GO111MODULE := on
export GOPROXY := https://proxy.golang.org,direct

# 构建传统版本的服务端与客户端。
build:
	go build cmd/oryumo/oryumo.go
	go build cmd/oryumo-client/oryumo-client.go
.PHONY: build

# 安装构建和静态检查依赖。
setup:
	curl -sfL https://install.goreleaser.com/github.com/golangci/golangci-lint.sh | sh
	curl -L https://git.io/misspell | sh
	go mod download
.PHONY: setup

# 执行所有测试。
test:
	go test $(TEST_OPTIONS) -failfast -race -coverpkg=./... -covermode=atomic -coverprofile=coverage.txt $(SOURCE_FILES) -run $(TEST_PATTERN) -timeout=2m
.PHONY: test

# 执行测试并打开覆盖率报告。
cover: test
	go tool cover -html=coverage.txt
.PHONY: cover

# 统一 Go 源码格式与导入顺序。
fmt:
	find . -name '*.go' -not -wholename './vendor/*' | while read -r file; do gofmt -w -s "$$file"; goimports -w "$$file"; done
.PHONY: fmt

# 执行静态检查工具。
lint:
	# 待处理：修正历史测试及长行检查。
	./bin/golangci-lint run --tests=false --enable-all --disable=lll ./...
	./bin/misspell -error **/*
.PHONY: lint

# 整理并检查 Go 模块依赖。
go-mod-tidy:
	@go mod tidy -v
	@git diff HEAD
	@git diff-index --quiet HEAD
.PHONY: go-mod-tidy

# 执行构建、测试与静态检查。
ci: build test lint go-mod-tidy
.PHONY: ci

# 生成静态文档。
static:
	@hugo --enableGitInfo --source www
.PHONY: static

# 查找各文件中的待处理事项。
todo:
	@grep \
		--exclude-dir=vendor \
		--exclude-dir=node_modules \
		--exclude=Makefile \
		--text \
		--color \
		-nRo -E ' TODO:.*|SkipNow' .
.PHONY: todo

clean:
	rm oryumo-client oryumo
.PHONY: clean

.DEFAULT_GOAL := build
