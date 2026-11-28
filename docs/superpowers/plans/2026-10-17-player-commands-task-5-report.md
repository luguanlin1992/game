# 玩家命令任务 5 检查点

日期：2026-10-17

## 完成内容

- `player.Options` 增加内部命令注册表、离线归属获取器及本节点 ID。启用内部命令要求现有 Ownership、WritebackStore 和节点身份；注册表在服务构造时冻结。
- 新增 `Service.ExecuteInternal`，内部命令只进入现有 actor，独立于登录 session/generation；校验目标与预期 owner/epoch，使用共享 admission、归属 Touch 和现有 `PrepareContext`。
- `PrepareContext` 之后重新注入可信来源及目标身份。内部 registry 生成的持久化操作只能经 `WritebackStore.ExecuteWithPolicy(..., Deferred, ...)` 执行；只有工作副本发布成功才返回 `nil`。操作冲突及业务拒绝分类保留稳定 sentinel。
- 新增 `Service.ActivateIdle`。归属获取在 actor 内执行，factory 仍只负责轻量内存创建；仅内部投递在本地 actor 缺失时恢复一次。Retiring、容量不足和 Drain 不会触发第二个 actor 或业务执行。未知获取 token 只留给已有条件清理流程，已知 `OccupiedError` token 不作为候选释放。
- 同一 actor 再次确认归属时会刷新 token。发现旧代失效后，先按旧 token 调用 Flush；权威获取已确认新代时，Flush 返回 nil 或 `ownership.ErrLost` 均允许按旧 token Evict，其他 Flush 错误或 Evict 错误会阻断换代。成功后关闭旧 session、重建状态并切换 owner，代次只向前推进。
- 生命周期记录增加最近内部活动时间；离线及断线演员按较晚活动时间回收，在线会话继续豁免。退休清理失败仍由既有 runtime 占位保护。
- 新增测试覆盖内部与客户端/Flush 串行、离线激活执行、断线状态复用、无 actor 但 owner 有效、退休占位、登录代次切换、未知激活、内部活动延迟回收及 A=B。

## 独立审查修复

- `OccupiedError` 作为权威已知归属单独处理：不匹配投递预期时返回 `StaleOwner`，绝不写入 uncertain 候选；公开 `ActivateIdle` 原样返回当前 token 与 `OccupiedError`，供路由刷新。
- 已确认新本地代次后，旧 token 的 Flush 返回 nil 或 `ownership.ErrLost` 都继续按旧 token 调用 Evict；其他 Flush 错误或 Evict 错误均阻止换代，保留原 actor owner 和缓存状态。
- 对格式有效但属于其他节点的预期 owner 返回 `StaleOwner`，且不触碰 actor、归属获取或存储。
- 增加回归测试覆盖外国 Occupied token 不被清理、Occupied token 回传、无缓存/干净缓存换代、Flush/Evict 失败保护及非本节点 owner 分类。
- 第二轮审查修复：内部执行或激活一旦实际切换 owner，就立即更新 actor 内 generation 并清空 sessionID，不依赖后续 Touch、配置准备或业务执行成功；失败也不能让已排队的旧会话请求通过屏障。新增测试在 Flush 阶段先排入旧客户端请求，再令换代后的 PrepareContext 失败，确认旧请求返回 `SESSION_REPLACED` 且业务未执行。

## 验证

- 先按 TDD 添加三个核心测试并运行，编译失败明确显示 `ExecuteInternal` 与 `ActivateIdle` 尚不存在。
- 目标测试通过：

  ```text
  GOCACHE=/private/tmp/game-playercmd-go-cache go test ./player -run 'TestInternalSerializesWithClientAndFlush|TestOfflineActivateAndExecute|TestDisconnectedDirtyStateReused' -count=1
  ok game.local/server/player
  ```

- 完整要求的竞争检测通过：

  ```text
  GOCACHE=/private/tmp/game-playercmd-go-cache go test -race ./player ./actor ./ownership
  ok game.local/server/player
  ok game.local/server/actor
  ?  game.local/server/ownership [no test files]
  ```

- 审查修复定向测试通过：

  ```text
  GOCACHE=/private/tmp/game-playercmd-go-cache go test ./player -run 'TestForeignOccupied|TestActivateIdle|TestExecuteInternalForeign|TestReconcileForeign' -count=1
  ok game.local/server/player
  ```

- owner 切换后的会话屏障定向测试通过：

  ```text
  GOCACHE=/private/tmp/game-playercmd-go-cache go test ./player -run 'TestOwnerSwitchInvalidatesQueuedSessionWhenInternalFails|TestInternalLoginEpochSwitch|TestActivateIdle' -count=1
  ok game.local/server/player
  ```

## 局限

- 本任务测试使用进程内 owner/store 探针，没有启动 PostgreSQL 做端到端归属接管和缓存失效验证；实际数据库事务与竞争验证由任务 2 覆盖。
- 内部来源身份由受信内部投递边界提供；RPC 认证和来源身份绑定由后续任务 7 实现，本任务不把任意客户端入口暴露为内部接收器。
- 当前目录没有 Git 仓库，未初始化仓库；本报告作为文件检查点。

## 文件检查点

- `player/activation.go`
- `player/activation` 测试位于 `player/commands_test.go`
- `player/commands.go`
- `player/commands_test.go`
- `player/options.go`
- `player/service.go`
- `player/lifecycle.go`
- `docs/superpowers/plans/2026-10-17-player-commands-task-5-report.md`
