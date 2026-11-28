# 玩家内存状态与分级持久化实施计划

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** 普通玩家写操作提交到内存并定时保存变化，关键操作显式同步持久化，保持请求回滚、幂等和玩家归属隔离。

**Architecture:** 框架新增持久化策略及可选维护接口，原 Store 接口保持兼容。Demo PostgreSQL Store 维护按玩家和 epoch 隔离的缓存，实体仍使用请求级 Session，背景扫描将保存命令投递到玩家串行队列。正常回收、停服在释放归属前保存。

**Tech Stack:** Go、现有 actor runtime、pgx、PostgreSQL、sqlc；不新增 WAL、缓存中间件或外部依赖。

**Spec:** `docs/superpowers/specs/2026-10-16-memory-writeback-design.md`

## Global Constraints

- 普通操作允许故障回档；关键操作须可靠提交后才能返回成功。
- Demo 的 Profile、钱包、背包和普通购买默认延迟；框架默认同步以保持兼容。
- 默认扫描周期 1 分钟；实体按实体整体、背包按条目保存变化。
- 玩家状态、保存和请求工作副本的发布均在玩家串行范围；后台只投递维护命令。
- 状态与幂等响应一起保存，保存确认前不得清理脏状态。
- 保留请求级 Touch；跨节点强制接管允许丢失旧 epoch 尚未保存的普通操作。
- 新增导出类型、接口及关键边界使用中文 GoDoc；不得手改生成文件。
- 当前目录无 Git 元数据，不初始化仓库、不创建虚假提交；执行前重新检查，仍无仓库则原地修改。
- 根、Demo、minimal 是独立 module，验证不能只运行根目录 `go test ./...`。

## Review Focus

1. 业务失败或持有旧 Session 指针不能污染下一请求状态：任务 2 覆盖副本与 Close 后引用隔离。
2. 已提交但确认丢失时，下一请求不能覆盖已保存结果：任务 3 覆盖真实提交后注入错误与明确回滚两种情况。
3. actor panic 后仍可能留有之前成功的脏状态：任务 4 在 worker 已终止后保存最后已发布状态，禁止保存失败请求的副本。
4. 一个玩家保存失败不能饿死其他玩家，也不能无限累积幂等结果：任务 3/4 覆盖上限、轮转和取消。
5. 重复登录、跨节点接管和停服超时不能让旧缓存写回新归属：任务 4/5 覆盖 epoch 变化与资源关闭顺序。

## 文件与职责

| 文件 | 职责 |
|---|---|
| `persistence/writeback.go` | 策略、可选保存／逐出接口及配置 |
| `player/options.go`、`player/service.go` | 按命令选择策略，保持旧 Store 兼容 |
| `player/writeback.go` | 内部保存命令、有界轮转扫描、排空后保存 |
| `player/lifecycle.go`、`server/server.go`、`server/lifecycle.go` | 回收、维护和停服顺序 |
| `examples/demo/internal/storage/postgres/cache.go` | 缓存、已保存基线、请求副本 |
| `examples/demo/internal/storage/postgres/writeback.go` | 差量事务、同步提交、未知结果确认 |
| `examples/demo/internal/storage/postgres/store.go`、`entities.go` | 接入缓存，保留直接同步 API |
| `examples/demo/internal/storage/postgres/queries/game.sql` | 背包按条目更新／删除查询 |
| `examples/demo/internal/platform/config/writeback.go` | 周期、批量、超时及缓存限额配置 |
| `examples/demo/internal/player/service.go`、`internal/app/app.go` | Demo 策略与维护装配 |

## Task 1：明确同步与延迟契约

**Files:** 新建 `persistence/writeback.go`、`player/writeback_test.go`；修改 `persistence/store.go`、`player/options.go`、`player/service.go`。

**Interfaces:**

```go
// persistence 包
type Durability uint8
const (
    Durable Durability = iota
    Deferred
)
type WritebackStore[S any] interface {
    Store[S]
    ExecuteWithPolicy(context.Context, Key, Operation, Durability, func(*S) ([]byte, error)) ([]byte, error)
    Flush(context.Context, Key, ownership.Token) error
    Evict(Key, ownership.Token) error
}
// player.Options[S] 新增字段
WritePolicy func(command uint32) persistence.Durability
```

`Store.Execute` 仍承诺同步持久化；`ExecuteWithPolicy` 允许延迟。两者在新 Store 上必须操作同一缓存。只读策略忽略持久化枚举但读取最新已发布状态。非法策略拒绝；Deferred 配合旧 Store 返回明确错误，不能悄悄降级。

- [ ] 添加 `TestWritePolicyDefaultDurable`、`TestDeferredRequiresWritebackStore`、`TestReadSeesManagedStore`：用记录调用参数的 fake 验证默认同步、延迟能力检查、只读走同一存储实例。
- [ ] 运行 `go test ./player ./persistence`，确认新测试因缺失接口或行为失败。
- [ ] 实现接口和分发；策略回调仅在写命令调用，默认 Durable，保留现有错误／通知边界。补充内存成功与持久成功的中文注释。
- [ ] 重跑上述测试并执行 `go -C examples/minimal test ./...`，全部通过才继续。

## Task 2：建立隔离的玩家内存状态

**Files:** 新建 Demo `internal/storage/postgres/cache.go`、`cache_test.go`；修改 `store.go`、`entities.go`、`internal/game/state/player.go`；扩展根 `entity/session_test.go`。

**Interfaces:** Store 内部新增 `getCache(ctx context.Context, key persistence.Key, token ownership.Token) (*playerCache, error)`；`playerCache` 保存归属、已发布资产／实体字节、持久基线、待保存操作及待确认批次。`cacheBackend` 实现现有 `entity.Backend`，Save 只写请求私有变更集。全局缓存索引用互斥锁保护，锁内不得执行 I/O；单玩家数据只由其 actor 修改。

- [ ] 添加 `TestDeferredReadYourWrites`：缓存修改后再次读取看到新值，数据库仍旧值；`TestFailedWorkingCopyDoesNotLeak`：先扣款后失败、panic、响应超限均不发布；`TestReadMutationDiscarded`：只读修改不发布；`TestClosedSessionPointerDoesNotMutateCache`：请求结束后修改旧实体引用不影响缓存。
- [ ] 运行 `go -C examples/demo test ./internal/storage/postgres -run 'TestDeferred|TestFailedWorking|TestReadMutation|TestClosedSession'`，确认失败。
- [ ] 实现资产复制和实体字节隔离，复用 Session 的校验、序列化和变更检测。加载实体时在玩家行锁下验证 owner；不同 epoch 不复用缓存，失去归属的缓存只能丢弃，不能刷盘。
- [ ] 增加 epoch 切换与缓存加载失败测试，重跑目标测试及 `go test ./entity`。真实数据库测试不得以 skip 作为通过证据。

## Task 3：差量保存、幂等与关键提交

**Files:** 新建 Demo `internal/storage/postgres/writeback.go`、`writeback_test.go`；修改 `store.go`、`queries/game.sql`、`store_test.go`、`components_test.go`、`entities_test.go`。

**Interfaces:** 实现 Task 1 的 `ExecuteWithPolicy`、`Flush`、`Evict`。`Execute` 始终委托 Durable。内部 `flushCache(ctx context.Context, key persistence.Key, c *playerCache) error` 在同一事务保存基线差量与所有待保存操作。`resolvePending(ctx context.Context, key persistence.Key, c *playerCache) error` 确认未知提交，任何读写前必须完成。

- [ ] 添加 `TestFlushOnlyChangedRecords`：Profile 不变不更新、背包只更新变化条目并删除消失条目；`TestDeferredOperationReplay`：内存和重建后的重放均不重复执行，同 ID 异摘要拒绝；`TestDurableIncludesPreviousDeferred`：同步操作将前置普通变更一起保存。
- [ ] 添加 `TestFlushFailurePreservesDirty`、`TestCommitUnknownResolution`：分别注入明确回滚、提交前断开、真实提交成功后确认丢失，验证不会清错脏标记、重跑业务或丢弃早先普通变更。
- [ ] 添加 `TestPendingLimits`：每玩家默认待保存操作数 1024、缓存字节预算 8 MiB，超限先尝试保存；仍不能容纳则拒绝发布本次请求。基线、实体、响应、待确认快照都计入预算，不能靠清空幂等记录规避限制。
- [ ] 运行上述测试确认失败，再实现：保存锁玩家行、检查归属和持久版本、更新差量并保存幂等记录，成功后统一替换基线。保留提交批次的操作标识；未知结果在锁行后核对整批持久记录，存在则发布确认，不存在则保留原脏状态并允许后续重试，混合结果视为不变量破坏而拒绝继续。
- [ ] 历史幂等缓存不无限加载：先查未保存内存记录，未命中查数据库；文档明确新操作可能仍有幂等查询 I/O。不能为了省查询漏掉持久历史重复请求。
- [ ] 使用已有 sqlc 查询源添加条目 upsert/delete，运行 `make generate-storage`，禁止手改 dbgen。不修改已发布迁移；若确认方案无需新表，不添加无用迁移。
- [ ] 在独立测试 schema 执行 `make test-db`，确认上述故障路径实际执行且通过；没有数据库环境时记录阻塞，不宣称完成数据库验证。

## Task 4：定时维护、回收和停服

**Files:** 新建 `player/writeback.go`；修改 `player/options.go`、`player/service.go`、`player/lifecycle.go`、`server/options.go`、`server/lifecycle.go`、`server/server.go`；扩展对应 lifecycle/server 测试。

**Interfaces:**

```go
// player 包；写回关闭时维持现有行为。
type WritebackOptions struct {
    Interval time.Duration
    BatchSize int
    Timeout time.Duration
}
func (s *Service[S]) FlushDue(context.Context, time.Time) error
func (s *Service[S]) FlushAll(context.Context) error
```

Options 新增可选 `Writeback *WritebackOptions`。默认 Interval=1m、BatchSize=32、Timeout=2s；维护循环每次最多一个并发保存，复用数据库 admission gate。Server 通过可选能力断言调用新维护接口，不强制旧 Players mock 增加方法。周期受维护 tick 精度限制，装配时确保 tick 不大于保存周期。

- [ ] 添加 `TestFlushSerializedWithCommands`：可控阻塞保存期间同玩家命令等待、其他玩家继续；`TestFlushRoundRobin`：超过 32 个玩家且首个失败，后续轮次仍覆盖全部；`TestFlushDoesNotChangeSession`：维护不依赖登录会话且不改变 generation。
- [ ] 添加 `TestRetireFlushBeforeRelease`：保存失败保留缓存和回收占位；`TestPoisonedPlayerFlushesPublishedState`：panic 请求副本丢弃，已成功状态仍可在 worker 退出后保存；`TestShutdownFlushBeforeDatabaseClose`：等待在途业务后保存，再停止续租、释放归属、关闭池。
- [ ] 运行 `go test ./player ./server ./actor`，确认新测试失败。
- [ ] 实现内部 command 的维护标识，不能暴露为客户端命令编号；维护命令捕获当前 owner。扫描有界、轮转且避免重复入队；超时已排队任务须遵循现有 runtime 取消语义。
- [ ] 回收 cleanup 在 worker 已终止后调用 Flush，成功后再 ReleasePlayer、Evict；过期 owner 返回明确丢失结果并清理旧缓存，不能一直以旧 token 重试。未知提交先确认再决定释放。
- [ ] 停服停止维护并等待 actor 实际退出后调用 FlushAll，所有 I/O 有界，失败纳入 Shutdown 返回值并记录未保存状态；不能在超时后用已取消 ctx 冒充成功。保留关闭池必须晚于实际结束的现有保证。
- [ ] 重跑目标测试及 `go test -race ./player ./server ./actor`，验证无竞态和 goroutine 泄漏。

## Task 5：Demo 接入、文档与完整验证

**Files:** 新建 Demo `internal/platform/config/writeback.go`、`writeback_test.go`、`internal/app/writeback_test.go`；修改 `internal/platform/config/config.go`、`internal/player/service.go`、`internal/app/app.go`、业务注释及 README、`docs/持久化开发指南.md`、`docs/登录与购买服务端流程.md`。

**Interfaces:** 新建 `WithWriteback(options core.WritebackOptions) Option`；Demo 策略函数 `writePolicy(command uint32) persistence.Durability` 通过生成的命令常量显式选择 Profile 修改、ShopBuy 和 GM 普通资产修改为 Deferred，其余默认 Durable。不修改协议编号或生成路由。

- [ ] 添加配置测试，环境变量采用 `GAME_WRITEBACK_INTERVAL`（1m）、`GAME_WRITEBACK_BATCH_SIZE`（32）、`GAME_WRITEBACK_TIMEOUT`（2s）、`GAME_WRITEBACK_MAX_PENDING`（1024）、`GAME_WRITEBACK_MAX_BYTES`（8388608）；非法、非正及不可解析配置在启动前拒绝。
- [ ] 添加端到端 `TestDeferredPurchaseAndRestart`：购买成功、读资产看到变化、独立连接确认刷盘前旧值、手动触发保存后重建恢复且操作重放；通过受控维护时钟／接口避免 sleep 测试。
- [ ] 添加 `TestCrashBeforeFlushMayRollback` 和 `TestTakeoverRejectsOldCache`：模拟丢弃 Store 而不优雅停服，新 Store 读取最后保存状态；旧 epoch 无法覆盖新节点。添加显式 Durable 测试命令验证关键写无需等周期。
- [ ] 运行 `go -C examples/demo test ./internal/platform/config ./internal/app ./internal/game/...` 确认新增测试失败，再完成配置、策略和生命周期装配。现有同步 Store 直接调用测试保留，新 Demo 应用测试更新成功语义。
- [ ] 更新文档：内存成功与持久成功、故障窗口不是固定 1 分钟、通知风险、跨节点接管回档、归属及幂等仍有数据库 I/O、后台存档失败和队列等待。不要声称已经验证吞吐提升。
- [ ] 执行 `make check`、配置隔离测试数据库后 `make test-db`；检查生成器校验、三个 module 测试、race、vet 和消费者构建。只重跑受后续修改影响的检查，记录缺少工具或环境造成的未验证项。
- [ ] 按执行方式进行最终独立代码审查，重点检查未知提交、停服、epoch 和幂等边界；修复问题后进行对应验证，交付变更及证据。

## 自审结果与执行交接

五项任务已实施。上文复选框保留原计划粒度，实际实现裁决和验证结果见[实施结果](2026-10-16-memory-writeback-results.md)。

设计各节已映射到任务：契约和模式到 1，缓存和工作副本到 2，差量／限额／幂等到 3，归属／回收／停服到 4，配置／通知说明／跨模块验证到 5。接口名称保持一致，不引入跨玩家交易、可靠通知或复制日志。

补充明确：历史幂等查询也可能访问数据库，本次不承诺普通请求零 I/O。所有缓存限额均为实施默认值，可配置；不允许静默删除未保存状态。

用户已授权当前会话顺序实施。执行记录见 `2026-10-16-memory-writeback-results.md`；实际接口裁决、测试覆盖与校验结果以该记录为准。
