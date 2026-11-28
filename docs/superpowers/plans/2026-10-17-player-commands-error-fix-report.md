# 玩家命令错误分类修复检查点

日期：2026-10-18

## 修复内容

- `player.executeInternalActor` 不再把 `Prepared.Run` 返回的任意错误统一包装为业务拒绝。只有 `errors.Is(err, playercmd.ErrBusinessRejected)` 成立时才返回永久业务拒绝；其他 handler、实体读取及基础设施错误保留原始错误，worker 可按可重试错误处理。
- 保留既有 context、owner、conflict、容量及服务生命周期分类路径。
- 更新 `playercmd.Registry` 和 `ErrBusinessRejected` 中文契约注释，明确 handler 需要显式包装永久拒绝 sentinel；未标记的错误按可能暂时的依赖故障保留。
- Social 点赞对缺少可信来源、无效玩家实体会话、负计数和计数溢出显式包装 `ErrBusinessRejected`。`entity.Get` 的读取错误原样传播。
- 增加内部 handler 暂时错误和显式业务拒绝测试、worker 对显式拒绝永久归档测试、Social 实体 backend 暂时错误和溢出拒绝测试。

## 验证

先按 TDD 加入回归测试，再运行旧实现：

```text
GOCACHE=/private/tmp/game-playercmd-go-cache go test ./player -run 'TestInternalHandler(InfrastructureErrorRemainsRetryable|CanExplicitlyRejectBusiness)' -count=1
--- FAIL: TestInternalHandlerInfrastructureErrorRemainsRetryable
    handler error=player command rejected by business logic want original retryable error
```

Social 溢出测试也在修复前失败，因为错误没有显式标记：

```text
GOCACHE=/private/tmp/game-playercmd-go-cache go -C examples/demo test ./internal/game/social -run 'TestLike(Overflow|ReceivedEntityBackendErrorRemainsRetryable)' -count=1
--- FAIL: TestLikeOverflow
    overflow error=点赞计数无效或已溢出 want explicit permanent rejection
```

修改后验证通过：

```text
GOCACHE=/private/tmp/game-playercmd-go-cache go test -race ./player ./playercmd
ok game.local/server/player
ok game.local/server/playercmd

GOCACHE=/private/tmp/game-playercmd-go-cache go -C examples/demo test -race -count=1 ./internal/game/social ./internal/game/... ./cmd/client
ok example.local/demo/internal/game/social
ok example.local/demo/internal/game
ok example.local/demo/internal/game/gm
ok example.local/demo/internal/game/model
ok example.local/demo/internal/game/notify
ok example.local/demo/internal/game/profile
ok example.local/demo/internal/game/shop
ok example.local/demo/cmd/client
其余列出的子包无测试文件。

GOCACHE=/private/tmp/game-playercmd-go-cache go -C examples/demo test -race -v -count=1 -run '^TestCommandsTwoNodeLikeLifecycle$' ./internal/app
--- SKIP: TestCommandsTwoNodeLikeLifecycle
    requires isolated PostgreSQL, etcd and player-command Redis test endpoints
PASS
```

完整 Demo `./internal/app` race 包测试在本机执行超过 90 秒仍无输出，已中止；定向双节点集成用例因未设置隔离 PostgreSQL、etcd 和 Redis 测试端点而跳过，不能据此声称真实集成复验通过。任务 9 报告记录的先前集成验证与本次修复后的代码不是同一次验证。

## 检查点

- `player/commands.go`、`player/commands_test.go`
- `playercmd/registry.go`、`playercmd/errors.go`、`playercmd/worker_test.go`
- `examples/demo/internal/game/social/handler.go`、`handler_test.go`
- 本报告

当前工作目录没有 Git 仓库；未初始化仓库，未修改 `gen/` 生成文件。
