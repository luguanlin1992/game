# 玩家命令任务 5 独立审查

日期：2026-10-17。当前结论：**fix round 2 复审通过；原 4 项及换代后失败的会话屏障 P1 均已关闭。** 初审记录保留如下，复审见文末。

审查依据：任务 5 brief、已确认设计、task-5-report、progress 以及当前文件检查点。当前目录无 Git；未初始化仓库、未修改实现。审查范围为 `player/{activation,commands,commands_test,options,service,lifecycle}.go`，并交叉检查真实 Demo `postgres/{activation,ownership,writeback,cache}.go` 与持久化接口。

## 发现

### 1. [P1] 已知 Occupied 归属被当作未知提交候选

位置：`player/commands.go:127-135`。

触发：actor 仍持旧 token；收到不同预期 token 的投递；TryAcquireIdle 返回当前有效 token 和 `OccupiedError`，但该 token 不等于投递预期值。当前分支会 `rememberUncertain(rec, current)`，并返回 ResultUnknown，而非 StaleOwner。

结果：`Sweep` 会把该已知有效 token 传给 `ReleasePlayer`（`player/lifecycle.go:123-129`），违反“未知候选只能来自本节点获取提交不确定”的边界。通用 Coordinator 只保证按 key/token 条件释放，拿到精确当前 token 可能释放有效归属。真实 Demo 额外在 `postgres/ownership.go:168` 拒绝外节点 token，因而外国 token 不会被释放，但返回 ErrLost 会令 Sweep 反复失败，退休占位不能移除。不能依赖具体适配器的额外保护掩盖服务层错误。

最小修复：先单独处理所有 `OccupiedError`；已知当前 token 与 expected 不匹配时立即 StaleOwner，不记 uncertain。仅真正提交未知的本节点候选进入清理列表。增加“不匹配的外国 Occupied token 不进入 uncertain、回收不释放它”的回归测试。

### 2. [P2] ActivateIdle 丢失供 Router 刷新的 OccupiedError 和当前 token

位置：`player/activation.go:36-49`；`player/service.go:209-219`。

触发：空 actor 调用 ActivateIdle，TryAcquireIdle 返回外国当前 token 和 `OccupiedError`。activateActor 先吃掉原错误，之后返回 StaleOwner；handler 又返回闭包中的原 owner（新 actor 为零值），最终调用者拿到 `(zero token, StaleOwner)`。

结果：违反 brief 明确要求的“Occupied 返回当前 token/错误供 Router 刷新”，后续 Router 无法直接使用已知当前归属，真实占用与未知状态也不再可区分。

最小修复：激活命令的结果独立携带权威观察到的 token；外国占用时保留可 `errors.Is(err, ownership.ErrOccupied)` / `errors.As` 的原错误，并返回当前 token；不要因此绑定 actor owner 或加入未知候选。本地有效 token 的复用可继续成功。增加 ActivateIdle 的外国 Occupied 返回值测试。

### 3. [P1] 只接受 Flush ErrLost 会阻断无缓存和干净缓存的代次恢复

位置：`player/activation.go:74-79`；交叉依据 `examples/demo/internal/storage/postgres/writeback.go:146-153,172-174`。

触发：旧 actor 还在，权威 TryAcquireIdle 已成功返回不同的新本地 token，且与投递 expected 一致；旧 actor 从未执行持久命令，或其旧缓存已成功 Flush/被逐出。真实 Demo Flush 对“无缓存”“未 loaded”直接 nil；对没有待保存操作的干净缓存也返回 nil，不向 DB 再查 owner。

结果：replaceLostEpoch 将 nil 当作不能切换并始终返回 StaleOwner；旧 actor owner 不变。即使权威归属和重试投递都已正确，内部执行/重复激活仍无法恢复，直到另一次登录或旧 actor 回收。普通定时 Flush 若已处理 ErrLost 并逐出缓存，也会制造同一问题。当前测试 fake Flush 永远 nil，并没有测试旧 actor 通过该恢复路径成功切换。

最小修复：保留 Flush 阻止保存失败/未知结果的约束；利用本次权威获取已确认的当前 token 证明旧代失效，允许 Flush nil 后按旧 token 安全 Evict 干净/缺失缓存并重建状态。Flush ErrLost 仍允许逐出；其他错误阻断，禁止绕过脏缓存拒绝。无需扩大修改整个 Store 的 Flush 语义。回归覆盖无缓存、干净缓存、Flush 先逐出后的恢复，以及脏缓存未确认失效时绝不强制 Evict。

### 4. [P1] 非本节点的有效预期 owner 被归为永久 Invalid

位置：`player/commands.go:18-19`。

触发：投递携带格式有效、epoch 为正，但 NodeID 已不等于当前服务节点身份，例如旧进程地址被新实例复用，或者投递被发送到过期节点端点。

结果：ExecuteInternal 立即返回 ErrInvalid。设计把 Invalid 作为永久失败归档，而此处只是归属/路由过时，应返回 StaleOwner 并触发权威刷新；合法命令可能被错误永久失败。

最小修复：把信封/功能配置校验与预期 owner 检查拆开，格式有效但不属于本节点的预期 owner 返回 StaleOwner，且不创建 actor、不访问存储。增加计数断言的入口回归测试。

## 已符合的部分

- 内部命令显式进入原 runtime，未伪造 session/generation；同 key 与客户端、Flush 共用串行 actor。
- Deferred Store 成功返回后才报告成功；冲突、业务拒绝具有稳定 sentinel。
- PrepareContext 后重新注入目标和可信来源；内部业务没有提交 Scope。
- 缺本地 actor 通过受控激活恢复一次；actor 缺失不会直接转永久 NotFound，Retiring 保持背压。
- 数据库激活发生在 actor 内，factory 不做 I/O。未知获取结果不执行业务。
- 最近内部活动参与无会话/断线回收；在线会话保持豁免，退休失败保留 runtime 占位。

## 测试核查与证据

定向复验（未重复报告已有的全套 race）：

```text
GOCACHE=/private/tmp/game-playercmd-go-cache go test ./player -run 'TestInternalSerializesWithClientAndFlush|TestInternalLoginEpochSwitch|TestInternalExistingOwnerWithoutActor|TestInternalUnknownActivation' -count=1
ok game.local/server/player 0.571s
```

`TestInternalSerializesWithClientAndFlush` 确实在内部 handler 阻塞期间，并发启动真实客户端请求 `call(s,sess)` 和 `FlushDue`；等待 runtime Queued>=2 才释放 handler，并断言 Store 最大并行数为 1，符合关键并发覆盖要求。

现有测试通过不覆盖上述 4 个触发条件：idleProbe 常返回本地 token；commandStore.Flush 永远 nil，Evict 不清理状态；登录代次测试没有验证旧 actor 在权威新代下通过 reconcile 恢复成功，也没有断言真实缓存重建结果。修复需由原 Luna 实施，并补充这些明确边界的回归证据后复审。


## Fix round 1 复审

限定复审原 4 项及相关新风险，已读取最新 task-5-report 与 progress。

- 原问题 1：已关闭。reconcile 单独识别 Occupied，不匹配返回 StaleOwner；不再记入 uncertain。
- 原问题 2：已关闭。activateActor 独立返回观察到的 token，service 返回该 token；外国 OccupiedError 保留 errors.Is 语义，未绑定外国 owner。
- 原问题 3：已关闭。权威获取确认匹配且更新的本地代次后，旧 token Flush nil / ErrLost 均继续按旧 token Evict；其他 Flush 或 Evict 错误阻断。符合 progress 已确认的新规则，无需更改 Store 契约。
- 原问题 4：已关闭。非本节点的有效 token 入口直接 StaleOwner；新测试断言没有 actor/获取/Flush 副作用。

复验：

```text
GOCACHE=/private/tmp/game-playercmd-go-cache go test ./player -run 'TestForeignOccupied|TestActivateIdle|TestExecuteInternalForeign|TestReconcileForeign|TestInternalSerializesWithClientAndFlush|TestInternalLoginEpochSwitch|TestInternalExistingOwnerWithoutActor|TestInternalRetiring' -count=1
ok game.local/server/player 0.496s
```

### [P1] 换代后内部命令失败，旧排队客户端仍能通过会话屏障

位置：`player/service.go:224`。

新恢复路径可以在 Flush nil 后成功将旧 actor owner 切换到新代。`replaceLostEpoch` 已关闭旧 session、更新 rec.owner 和闭包 owner，但其后 `executeInternalActor` 仍可能因 Touch、PrepareContext、注册检查、业务拒绝或 Store 错误返回失败。外层只在 `err == nil && oldOwner != owner` 时清空 sessionID 并更新 generation。

如果旧客户端请求在 session 被关闭之前已经通过 Handle 的 ClosedAt 检查，并在新代内部命令后排入同一 actor，内部命令换代后失败会让旧 generation/sessionID 保留；旧客户端随后通过 `service.go:295` 检查，使用新 owner 执行业务。Handle 入口的关闭检查不能拦截已经排队的请求，违反代码既有的旧连接屏障保证。

最小修复：owner 变更就应失效旧 generation/sessionID，与本条内部业务最终是否成功独立。保留原始业务错误，妥善处理 generation 更新失败。增加可控阻塞构造：旧 session 有效、内部命令排在前并恢复新代、旧客户端已排队、随后内部命令失败；断言旧客户端返回 SESSION_REPLACED 且 handler/Store 不执行。修复交原 Luna，复审前不批准任务 5。


## Fix round 2 最终复审

结论：**通过。** 本轮只复审换代后失败的会话屏障 P1 及其修复引入的风险，未发现新的阻断项。

- 激活与内部执行两条分支均在实际 owner 改变时调用 `invalidateOldSession`，不再依赖内部命令最终 err 为 nil；旧排队请求无法跨代执行。
- helper 正常推进 generation 并清空 sessionID；即使 generation 耗尽也把 generation 设为 0、清空 sessionID，保持拒绝旧认证会话的不变量。原业务错误继续保留，额外失败通过 errors.Join 合并。
- 新增 `TestOwnerSwitchInvalidatesQueuedSessionWhenInternalFails` 在旧 token Flush 阻塞期间排入真实旧客户端请求，确认排队后才放行；新代 PrepareContext 失败后，旧请求返回 SESSION_REPLACED，状态仍为零，覆盖了原 P1 的具体时序。

独立定向复验：

```text
GOCACHE=/private/tmp/game-playercmd-go-cache go test ./player -run 'TestOwnerSwitchInvalidatesQueuedSessionWhenInternalFails|TestInternalLoginEpochSwitch|TestActivateIdle' -count=1
ok game.local/server/player 0.498s
```

已有全套 race 由实施报告和主会话验证，本轮未重复运行。原 Fix round 1 的归属候选、Occupied 回传、Flush nil/ErrLost 安全换代及 StaleOwner 分类结论继续有效。
