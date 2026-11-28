GO ?= go
PROTOC ?= protoc
PROTOC_GEN_GO_VERSION := v1.36.6
PROTOC_GEN_GO_GRPC_VERSION := v1.5.1
PROTOC_VERSION := 35.0
SQLC_VERSION := v1.31.1
SQLC ?= $(CURDIR)/bin/sqlc
export GOWORK := off
export PATH := $(CURDIR)/bin:$(PATH)

.PHONY: test test-db test-commands test-scene race vet check check-consumers build run generate generate-protocol generate-internal-protocol generate-config generate-storage generate-models check-generated check-protocol-tools tools storage-tools clean
# 嵌套 module 不会被根 ./... 覆盖，三个项目必须显式执行。
test:
	$(GO) test ./...
	$(GO) -C examples/demo test ./...
	$(GO) -C examples/minimal test ./...
race:
	$(GO) test -race ./...
	$(GO) -C examples/demo test -race ./...
	$(GO) -C examples/minimal test -race ./...
vet:
	$(GO) vet ./...
	$(GO) -C examples/demo vet ./...
	$(GO) -C examples/minimal vet ./...
check: test race vet check-generated check-consumers
check-consumers:
	$(GO) -C examples/demo build ./...
	$(GO) -C examples/minimal build ./...
build: check-consumers
	$(GO) build -o bin/gamegen ./cmd/gamegen
	$(GO) build -o bin/modelgen ./cmd/modelgen
	$(GO) build -o bin/protocolgen ./cmd/protocolgen
	$(GO) -C examples/demo build -o ../../bin/server ./cmd/server
	$(GO) -C examples/demo build -o ../../bin/client ./cmd/client
	$(GO) -C examples/demo build -o ../../bin/gui-client ./cmd/gui-client
	$(GO) -C examples/demo build -o ../../bin/loadtest ./cmd/loadtest
	$(GO) -C examples/demo build -o ../../bin/ticket ./cmd/ticket
	$(GO) -C examples/demo build -o ../../bin/db ./cmd/db
	$(GO) -C examples/demo build -o ../../bin/scene-server ./cmd/scene-server
	$(GO) -C examples/minimal build -o ../../bin/minimal-server ./cmd/server
run:
	$(GO) -C examples/demo run ./cmd/server
tools:
	GOBIN="$(CURDIR)/bin" $(GO) install google.golang.org/protobuf/cmd/protoc-gen-go@$(PROTOC_GEN_GO_VERSION)
	GOBIN="$(CURDIR)/bin" $(GO) install google.golang.org/grpc/cmd/protoc-gen-go-grpc@$(PROTOC_GEN_GO_GRPC_VERSION)
storage-tools:
	GOBIN="$(CURDIR)/bin" $(GO) install github.com/sqlc-dev/sqlc/cmd/sqlc@$(SQLC_VERSION)
generate: generate-protocol generate-internal-protocol generate-config generate-storage
generate-models:
	$(GO) -C examples/demo run game.local/server/cmd/modelgen
generate-storage: generate-models
	@test "$$($(SQLC) version)" = "$(SQLC_VERSION)" || (echo '请执行 make storage-tools 安装固定版本 sqlc'; exit 1)
	$(SQLC) -f examples/demo/sqlc.yaml generate
test-db:
	@test -n "$$GAME_TEST_DATABASE_URL" || (echo '请显式设置 GAME_TEST_DATABASE_URL 后运行数据库测试'; exit 1)
	$(GO) -C examples/demo test -count=1 ./internal/storage/postgres ./internal/app
test-scene:
	./scripts/test-scene.sh
test-commands:
	./scripts/test-player-commands.sh
generate-config:
	$(GO) -C examples/demo run game.local/server/cmd/gamegen -format xlsx
check-generated: check-protocol-tools
	$(GO) -C examples/demo run game.local/server/cmd/gamegen -format xlsx -check
	$(GO) -C examples/demo run game.local/server/cmd/modelgen -check
	PROTOC="$(PROTOC)" python3 scripts/check-protocol.py
	@test "$$($(SQLC) version)" = "$(SQLC_VERSION)" || (echo '请执行 make storage-tools 安装固定版本 sqlc'; exit 1)
	$(SQLC) -f examples/demo/sqlc.yaml diff
check-protocol-tools:
	@test "$$($(PROTOC) --version)" = "libprotoc $(PROTOC_VERSION)" || (echo '需要 protoc $(PROTOC_VERSION)'; exit 1)
	@test "$$(protoc-gen-go --version)" = "protoc-gen-go $(PROTOC_GEN_GO_VERSION)" || (echo '请执行 make tools 安装固定版本生成器'; exit 1)
	@test "$$(protoc-gen-go-grpc --version)" = "protoc-gen-go-grpc $(PROTOC_GEN_GO_GRPC_VERSION:v%=%)" || (echo '请执行 make tools 安装固定版本 gRPC 生成器'; exit 1)
generate-protocol: check-protocol-tools
	$(PROTOC) --go_out=. --go_opt=module=game.local/server --go-grpc_out=. --go-grpc_opt=module=game.local/server api/framework/v1/framework.proto
	$(GO) build -o bin/protocolgen ./cmd/protocolgen
	./bin/protocolgen -config examples/demo/protocolgen.json -protoc "$(PROTOC)"
	./bin/protocolgen -config examples/minimal/protocolgen.json -protoc "$(PROTOC)"
generate-internal-protocol: check-protocol-tools
	$(PROTOC) -I examples/demo --go_out=examples/demo --go_opt=module=example.local/demo --go-grpc_out=examples/demo --go-grpc_opt=module=example.local/demo examples/demo/api/internal/v1/social.proto examples/demo/api/internal/v1/scene.proto
clean:
	rm -f bin/server bin/client bin/gui-client bin/loadtest bin/ticket bin/gamegen bin/db bin/scene-server bin/modelgen bin/protocolgen bin/minimal-server

.PHONY: start-etcd test-push
# 单节点 etcd 仅用于本机验证，已有容器/数据不会被隐式替换。
start-etcd:
	./scripts/start-etcd.sh
test-push:
	@test -n "$$GAME_TEST_DATABASE_URL" || (echo '请设置 GAME_TEST_DATABASE_URL'; exit 1)
	@test -n "$$GAME_TEST_ETCD_ENDPOINTS" || (echo '请设置 GAME_TEST_ETCD_ENDPOINTS'; exit 1)
	$(GO) test -race -count=1 ./notification/... ./discovery/... ./player ./transport
	$(GO) -C examples/demo test -race -count=1 ./internal/app ./internal/storage/postgres ./internal/clientwire ./internal/game/notify
