# 任务 6 独立审查

日期：2026-10-17

最终结论：**通过。原 P1 已在 fix round 1 修复并复审关闭，未发现修复引入的新阻塞问题。** 本次检查实现及测试文件并进行定向验证，未修改产品代码；当前无 Git，按已批准的文件检查点方式审查。

## 已关闭 P1：停止状态未持久记录，启动与停机交错后仍可领取任务

位置：`playercmd/worker.go:65`、`:95`、`:108`。

`StopAdmission` 只取得当前 `stopRead`，在尚未启动时是空操作；`Drain` 读取到 `started=false` 后直接成功返回。两者都没有记录不可逆的停止状态，`Start` 也仅检查是否曾启动。因此，停止操作先获得锁，随后 Start 获得锁时，仍会启动 worker 并读取队列。尤其 Drain 成功返回通常允许装配层释放借用的 Redis/数据库等资源；此后仍然启动任务，破坏“排空完成后无使用者”的生命周期保证。部分启动失败时先清理再触发迟到启动也存在同样问题。

已通过仅写入 `/private/tmp/game-playercmd-worker-lifecycle-probe.go` 的外部探针复现，未改动实现与项目测试：

```text
StopAdmission followed by Start: err=<nil>, queue read after shutdown=true
pre-start Drain: <nil>
Drain followed by Start: err=<nil>, queue read after shutdown=true
```

修复要求：在 `mu` 保护下记录停止状态，`StopAdmission` 与 `Drain` 即使先于 Start 也应永久关闭领取；Start 在同一锁保护下拒绝停止后的启动。Drain 对停止状态的发布及 done 快照应形成一致生命周期边界。补充停止先于启动及 Start/StopAdmission/Drain 并发的回归测试，确认停止后不读取、不执行、不产生 Drain 已成功但仍有后台使用者的情形。已启动并已领取任务仍须保留原有同步等待语义，Drain 超时后可再次等待真实退出。

## 已符合的规格

- 路由优先使用 etcd 提示，缺失或明确 `StaleOwner` 后只调用一次权威 Lookup；刷新后的 stale 直接交回队列重试，不循环投递。
- 权威确认 `ownership.ErrLost` 才进行 ActivateIdle；有效 owner 不可达、目录/数据库不可用不会触发抢占。Occupied 携带的 token 被用于后续投递，未知激活候选不被当作成功归属。
- 投递使用克隆正文，远端地址、协议和节点 ID 经过检查；已开始投递后的取消/超时分类为结果未知。
- worker 固定 goroutine 数，每次请求 count=1，没有本地待执行缓冲或每消息额外 goroutine；BatchSize 虽未用于扩大读取，但实际读取数始终不超过配置上限，保守策略有中文解释。
- Read/Recover 交替调用，空 Recover 不额外退避；两次连续空结果才等待。真实 Queue 的 ReadBlock 提供有限阻塞，本审查未重复验证 Redis 实现。
- Executor nil 结果才调用 Complete；错误走 Retry 或 Fail，Fail/Retry/Complete 返回失败均未转成另一次 Complete，源消息保留由 Queue 原子脚本与 lease fencing 保证。
- 指数退避从执行完成时刻计算，达到 RetryMax 时封顶并防溢出；超限尝试在执行前失败，最后一次可执行尝试失败后归档；MaxAge 在执行前及失败后检查。
- 已启动后的 StopAdmission 只取消读取，任务执行和终结沿用完整生命周期 context。同步执行确保 executor 忽略取消时 Drain 不会提前声称退出；现有 DrainTimeout 测试覆盖超时后再次 Drain 等待真实完成。
- 恢复的 ValidateMessage 仅调用身份校验并检查正文大小，没有解码 protobuf、改变摘要或扩大授权范围；符合 progress 中批准的补充范围。

## 测试与质量说明

- 已阅读 task-6-brief、task-6-report、progress、确认设计、router/worker/message 实现及相关测试，并检查其与 player、Queue 的调用契约。
- 采用实施者已有 `go test -race ./playercmd ./player` 通过证据；未重复执行全量测试。
- 本次定向命令：`GOCACHE=/private/tmp/game-playercmd-go-cache go run /private/tmp/game-playercmd-worker-lifecycle-probe.go`，退出码 0，复现上述漏洞。
- 现有 `TestWorkerStaleAttempt` 只证明旧 Entry 被原样 Retry，并未模拟真实重领；真正 fencing 已由任务 3 队列层负责。本项不是新增阻塞问题，报告不可将该测试单独描述为完整的旧 lease 无副作用证明。
- 修复及测试由原 Luna 实现子智能体完成；本审查不代改实现。

## Fix round 1 复审

- `stopped` 作为单向停止状态，由 `mu` 保护；Start 在同一锁下检查 `started || stopped`，停止先于启动时返回 ErrDraining，关闭原漏洞。
- Drain 在同一临界区设置 stopped，并捕获 started、done、stopRead。若尚未启动，后续 Start 已被封闭；若已启动，则等待该次启动的 done。不会再出现 Drain 成功后迟到启动使用借用资源的窗口。
- StopAdmission 保留已领取任务的生命周期 context；同步执行、等待真实 worker 退出以及 Drain 超时后可再次等待的原有保证未改变。
- 已审查新增三个回归测试，使用 channel barrier 组织并发竞争；同时复验原 DrainTimeout，未发现修复引入的新问题。
- 本次独立定向复验：`GOCACHE=/private/tmp/game-playercmd-go-cache go test -race ./playercmd -run 'TestWorker(StopAdmissionBeforeStart|DrainBeforeStart|ConcurrentStartStopDrain|DrainTimeout)' -count=100`，退出码 0，通过（`ok game.local/server/playercmd 2.656s`）。
- 原 Luna 报告包含先停止再启动回归的 RED/GREEN 以及修复后 `go test -race ./playercmd ./player` 通过证据；本轮未重复全量测试或真实 Redis 集成验证。
