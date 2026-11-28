# 任务 6：归属路由和消费调度报告

## 实施内容

- 新增 `playercmd/router.go`：etcd 路由作为提示；缺失或投递明确返回 `StaleOwner` 时最多查询一次 PostgreSQL Locator；仅权威确认无有效归属后调用本地 `ActivateIdle`。`OccupiedError` 携带的 token 用于继续投递，激活结果未知时不使用候选 token。有效 owner 投递失败不会触发接管；投递超时按 `ErrResultUnknown` 返回。
- 新增 `playercmd/worker.go`：固定数量 worker，单 worker 每次只领取一条可立即处理的消息；新消息与 pending 恢复交替读取。只在连续空读后退避，避免正常新消息被空 `Recover` 限速。成功仅在 Executor 返回 nil 后调用 `Complete`；永久错误、超限尝试和过期任务调用 `Fail`，其他错误调用带指数退避的 `Retry`。旧 Lease 的终结安全仍由 Queue fencing 保证。
- `StopAdmission` 只取消新读取；已领取任务与 ACK 使用 `Start` 提供的生命周期 context。`Drain` 超时只停止等待，不伪造 goroutine 退出；下一次 Drain 仍等待真实任务退出。
- 将缺失的 `ValidateMessage` 最小实现恢复在 `message.go`：只校验信封身份和正文字节数，不解码业务正文。此项是本任务允许的范围扩展，因现有 `message_test.go` 和 Redis Queue 已引用该接口，但当前 `message.go` 中不存在实现，导致整个 `playercmd` 测试包无法编译。
- 新增路由与 worker 测试，覆盖权威回退、owner 不可达不抢占、Occupied token、StaleOwner 单次刷新、未知激活不执行候选、超时结果未知、Applied 后确认、永久失败、Lease 重试、退避、超限前置失败、失败队列写入错误和 Drain 超时。

## 验证

首次新增行为测试运行时，测试因缺少 `NewRouter`、`WorkerOptions` 等接口编译失败；补齐实现后通过。初次测试还暴露 `ValidateMessage` 缺失，恢复该接口后完整包测试通过。

- `GOCACHE=/private/tmp/game-playercmd-go-cache go test ./playercmd -count=1`：通过。
- `GOCACHE=/private/tmp/game-playercmd-go-cache go test -race ./playercmd ./player`：通过。

## 限制

- 本任务使用 fake Forwarder 和 fake Queue；真实 gRPC 投递留给任务 7，真实队列行为由任务 3 的 Redis 测试覆盖。
- 本任务没有运行真实 Redis、PostgreSQL 或 etcd 集成验证。
- 当前目录没有 Git 仓库，未创建提交；实现文件与本报告作为文件检查点留存。

## 审查修复：worker 单向停止屏障

独立审查发现 `StopAdmission`/`Drain` 在 `Start` 前调用时未持久记录停止，可能在 Drain 成功后再启动 worker。现已新增受同一互斥锁保护的 `stopped` 状态：停止状态一经设置不可复位；`Start` 在同一锁下拒绝已停止实例；`Drain` 原子记录停止、读取启动状态和捕获 `done`，再取消读取并等待真实 worker 退出。并发顺序因此线性化，不会在成功 Drain 后迟到启动。

新增 `TestWorkerStopAdmissionBeforeStartRejectsStart`、`TestWorkerDrainBeforeStartRejectsStart` 和 `TestWorkerConcurrentStartStopDrainClosesLifecycle`。并发测试用 channel barrier 安排 Start、StopAdmission、Drain 竞争，不使用时序 sleep；断言 Drain 返回后 executor 已退出、队列读取不再增加、再次 Start 被拒绝。

- 定向 RED：`GOCACHE=/private/tmp/game-playercmd-go-cache go test ./playercmd -run 'TestWorker(StopAdmissionBeforeStart|DrainBeforeStart|ConcurrentStartStopDrain)' -count=1`。修复前两个先停止再启动测试失败，复现 `Start()` 返回 nil；并发测试通过。
- 定向 GREEN：同一命令在修复后通过。
- 竞争检测：`GOCACHE=/private/tmp/game-playercmd-go-cache go test -race ./playercmd ./player`：通过。
