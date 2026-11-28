# 玩家命令归属清理与激活准入修复检查点

日期：2026-10-18

## 修复内容

- `ActivateIdle` 与 `reconcileInternalEpoch` 在 `TryAcquireIdle` 成功取得本节点新 token 后，先将尚未绑定的 token 记为有界清理候选，再执行预期 owner 校验或旧缓存 Flush/Evict。这样早退和暂时清理失败仍由 actor 的 `Sweep` 条件释放新 token。
- 只有 `TryAcquireIdle` 返回 nil 且 token 是有效本地 token 时，才把新获取记录为候选。`OccupiedError` 中的 owner 不会因此进入候选；现有 foreign owner 回归继续通过。
- 首次绑定或换代成功时，仍由现有逻辑清空候选。扩展 `lifecycleRecord.uncertain` 和 `rememberUncertain` 中文注释，说明它也包含已取得但尚未绑定的 token；原规则仍最多保留最新 epoch 及其前代，且不替换已确认 owner。
- 新增核心 `Options.IdleActivationAllowed`。Player 在每个 `TryAcquireIdle` 调用前检查它；未配置时保持既有通用行为，false 时返回暂时性 `playercmd.ErrUnavailable`。因此它覆盖 `ActivateIdle`、`ExecuteInternal` 的无 actor 恢复及内部命令的 epoch reconcile；已经绑定且投递 owner 匹配的内部业务仍可继续执行。
- Demo 注入 `ready && !stopped && directory.Healthy()` 准入。目录以健康接口直接捕获，不依赖 attach 后异步发布；nil 目录和启动前均关闭激活。`commandRuntime` 用互斥锁串行化 Start/stopAdmission，并以单向 stopped 状态阻止 stop 后迟到启动重新开放准入。drain/close 也先关闭准入。
- 测试覆盖无 actor 的旧 expected、新代获取后 Sweep 释放；activation 与 reconcile 的 Flush/Evict 暂时失败后回收；重试成功 adopt 后候选清空且新 token 仅释放一次；foreign Occupied 不进入候选；候选有界；目录健康、启动前、stop 后以及 start/stop 竞争；直接调用 Receiver 的 `ExecuteInternal` 无 actor 恢复路径；健康关闭时 epoch reconcile 被拒绝但当前 owner 的正常业务继续。

## TDD 与验证证据

在原实现上新增 P1 回归后，以下情况按预期失败：Mismatch 导致 `uncertain=[]`，activation 的 Flush/Evict 失败也均导致 `uncertain=[]`。`reconcileInternalEpoch` 用例在临时移除该路径候选记录后，同样因 mismatch、Flush 和 Evict 失败丢失新 token 而失败。恢复实现后通过。

P2 核心用例先引用尚不存在的 `Options.IdleActivationAllowed` 并按预期编译失败；Demo 装配用例先因准入字段和单向状态实现缺失而编译失败。实现后定向验证通过：

```text
GOCACHE=/private/tmp/game-playercmd-go-cache go test ./player -run 'TestInternalExpectedOwnerMismatchTracksAcquiredTokenForSweep|TestReplacementCleanupFailureTracksAcquiredTokenUntilSweep|TestSuccessfulReplacementClearsAcquiredCleanupCandidate|TestForeignOccupiedDoesNotBecomeCleanupCandidate|TestIdleActivationGateBlocksThenAllowsOfflineAcquisition|TestExecuteInternalGateBlocksOfflineRPCRecovery|TestActivationGateBlocksEpochReconcileButKeepsActiveOwnerWork' -count=1
ok game.local/server/player

GOCACHE=/private/tmp/game-playercmd-go-cache go test -race -count=1 ./player ./playercmd
ok game.local/server/player
ok game.local/server/playercmd

GOCACHE=/private/tmp/game-playercmd-go-cache go -C examples/demo test -race -count=1 ./internal/app -run 'TestCommandActivationAdmissionTracksDirectoryAndStopsOneWay|TestCommandsStartStopActivationGateIsOneWayUnderRace|TestCommandsShutdownBeforeStartRejectsLateStart|TestCommandsPartialStartFailure'
ok example.local/demo/internal/app
```

本报告未运行完整 `make check build` 或 `make test-commands`；主会话负责这两项完整专项复验。当前工作目录没有 Git 仓库；未初始化仓库、未清理容器、未修改 `gen/` 文件。

## 检查点

- `player/activation.go`、`player/commands.go`、`player/commands_test.go`、`player/lifecycle.go`、`player/options.go`、`player/service.go`
- `examples/demo/internal/app/app.go`、`commands.go`、`commands_lifecycle_test.go`
- 本报告
