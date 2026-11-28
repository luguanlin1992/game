# 玩家内部命令任务 9 检查点

日期：2026-10-17

## 实施结果

- 新增 `Social` 玩家实体，`Likes int64` 由 modelgen 生成注册、schema lock 与 PostgreSQL 迁移。
- 新增客户端命令 `1008001_N` 和 `1008002_R`。点赞请求标记 `@stateless`，A handler 只调用 `playercmd.DeferSubmit`；成功响应中的 `accepted` 表示外层真实队列提交成功，不表示点赞已应用。查询读取当前玩家工作副本。
- 新增内部 `LikeReceived` 空载荷及编号 `0x70000001`，由固定版本 protoc 直接生成到 `examples/demo/gen/command/v1`，未进入客户端协议扫描器。内部 handler 从 `playercmd.Source(ctx)` 验证信封提供的可信来源，不读取客户端自报来源；加一前校验负数和 `int64` 溢出，失败时不发布增加后的实体副本。
- 命令 Registry 在 `player.New` 前注册 Social，再由 app attach 阶段冻结。CLI 增加 `-like-player`、`-like-realm`、`-like-operation-id`、`-like-query`。
- 协议一致性检查覆盖内部 proto；任务集成测试使用标准 `GAME_TEST_REDIS_URL`，实际运行时明确设置为 `redis://127.0.0.1:16379/0`。测试只创建随机 PostgreSQL schema 和专用 etcd/Redis namespace；用例结束后按 namespace 删除 `work`、`failed`、`meta` 三个 Redis key，不执行 `FLUSHDB`。
- 双节点测试暂停 B 节点消费者，由 A 节点处理任务，以保证跨节点场景实际经过 RPC。覆盖 A→B、同节点不同玩家、A=B、重放、断线保留、无 actor 离线激活、相同内部操作 ID 的未知 protobuf 字段冲突隔离，以及溢出失败不改计数。

## 验证

以下命令通过：

```text
GOCACHE=/private/tmp/game-playercmd-go-cache make generate PROTOC=/private/tmp/game-protoc-35/bin/protoc
GOCACHE=/private/tmp/game-playercmd-go-cache make check-generated PROTOC=/private/tmp/game-protoc-35/bin/protoc
GOCACHE=/private/tmp/game-playercmd-go-cache make check-consumers
GOCACHE=/private/tmp/game-playercmd-go-cache go -C examples/demo test -count=1 ./internal/game/... ./cmd/client
GOCACHE=/private/tmp/game-playercmd-go-cache go -C examples/demo test -count=1 ./internal/app
```

`check-consumers` 成功构建 Demo 与 minimal；GUI client 链接器仅输出已有 `-lobjc` 重复库 warning。完整 app 包测试未设置外部集成 URL，真实集成场景单独运行如下，实际环境变量从 `examples/demo/.env` 的 `GAME_DATABASE_URL` 解析到子进程，未打印连接信息：

```text
GAME_TEST_DATABASE_URL=<从 examples/demo/.env 安全解析>
GAME_TEST_ETCD_ENDPOINTS=http://127.0.0.1:2379
GAME_TEST_REDIS_URL=redis://127.0.0.1:16379/0
GOCACHE=/private/tmp/game-playercmd-go-cache
go -C examples/demo test -count=1 -run '^TestCommandsTwoNodeLikeLifecycle$' ./internal/app
```

真实双节点用例通过。重放后等待 Redis 工作队列清空再确认计数不变；冲突和溢出分别等待失败 Stream 条目增长后再确认状态。处理器测试也通过，包括无可信来源拒绝、操作重放身份稳定、不同目标派生不同存储操作键及溢出不修改模型。

## 检查点与限制

当前目录无 Git 仓库，未初始化 Git。基准快照 `/private/tmp/game-playercmd-task9-before` 仅覆盖 Makefile、协议检查脚本、Demo 模型和客户端 proto；其余 task 9 变更按文件检查。涉及文件为：

- 根 `Makefile`、`scripts/check-protocol.py`。
- Demo `api/client/v1/social.proto`、`api/internal/v1/social.proto`、`gen/client/v1/social.pb.go`、`gen/client/v1/commands_gen.go`、`gen/command/v1/social.pb.go`。
- Demo `models/social.go`、`models/entities_gen.go`、`models/schema.lock.json`、`internal/storage/postgres/migrations/006_entities.sql`。
- Demo `internal/game/social/handler.go`、`sociallike_handler.go`、`socialget_handler.go`、`register_gen.go`、`handler_test.go`、`internal/game/routes_gen.go`、`routes_test.go`。
- Demo `internal/app/commands.go`、`internal/app/commands_integration_test.go`、`cmd/client/main.go`。
- 本报告及 `2026-10-17-player-commands-progress.md`。

任务专用 Redis namespace 已由集成测试删除。保留容器 `game-playercmd-test-20261017` 供任务 10 复用，按主会话要求在全部验收结束后统一清理；未触碰其他 Redis 实例。任务 10 未执行。
