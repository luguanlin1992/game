# 任务 3 审查报告

结论：**批准（修复轮 1 复验通过）**。原 P1 已修复，本轮限定范围内未发现新的阻塞问题。以下保留首次审查记录，最新复验结论见文末。

## 原 P1（已关闭）：客户端自动重试会把已接纳的入队误报为 Busy

- 位置：`playercmd/redis/queue.go:138`、`playercmd/redis/queue.go:146`；构造边界在 `playercmd/redis/queue.go:50`。
- 复现条件：使用默认 `redis.NewClient`（未设置 `MaxRetries: -1`），将 `MaxEntries` 设为 1。首次入队脚本执行 XADD 成功，但 TCP 回复在客户端读取前丢失；go-redis 自动重放 EVAL/EVALSHA，第二次脚本看到队列已满并返回 BUSY。`Submit` 因而返回 `ErrBusy`，但工作流中已经存在该命令。容量上限大于 1 时，自动重放也可能追加重复 entry，并在最终一次碰到容量上限时产生相同误报。
- 影响：违反设计第 7 节的确认契约。XADD 后结果丢失必须返回 `ErrResultUnknown`；Busy 是明确拒绝，调用方不能据此判断该次请求尚未接纳。
- 证据：已核对锁定的 go-redis v9.23.0 本地源码。`options.go:764` 将输入 `MaxRetries: -1` 归一化为 0，将默认输入 0 归一化为 3；`command.go:649` 的默认 `NoRetry()` 返回 false，`error.go:90` 将 EOF/UnexpectedEOF 判为可重试，`redis.go:1587` 起的循环执行重放。Queue 当前不验证所借用客户端的配置。已有测试在 `playercmd/redis/queue_integration_test.go:32` 无条件禁用自动重试，因此覆盖不到生产默认客户端的这个分支；ACK 丢回复测试的 hook 发生在客户端内部执行结束之后，同样不模拟内部重放。
- 最小修复建议：保持借用客户端配置不被静默修改，在 `NewQueue` 拒绝可能自动重放模糊写入的客户端。`*redis.Client.Options().MaxRetries` 读取的是已归一化值，因此禁用后应为 0；`redis.NewFailoverClient` 返回同一类型，可共用该检查。本期可以明确限定支持单节点/Failover `*redis.Client`，对未审查的其他 `UniversalClient` 实现返回明确配置错误。若保留 Cluster 支持，还必须处理 `ClusterClient` 外层的 `MaxRedirects` 重试，不能只检查内部 `MaxRetries`。生产装配创建客户端时显式配置 `MaxRetries: -1`。
- 验收：增加默认自动重试客户端被拒绝的测试；增加真实或连接层故障注入测试，在 Redis 执行 XADD 后丢弃回复，验证禁重试客户端返回 `ErrResultUnknown`，源消息确实保留，且未被内部重放。仅在 ProcessHook 最外层返回人工错误不足以覆盖此问题。

## 已核对的其余范围

- 容量检查与 XADD 在同一 Lua 中执行，没有 MAXLEN/TTL；失败流满时保留源 entry 与 Lease。
- Complete/Fail 在副作用前检查 PEL owner、Attempt、Lease；相同 Consumer 的新领取有独立递增 attempt，Read/Recover 登记窗口按稳定 Consumer 串行化。此前批准的“进程启动 ID + worker ID 唯一”约束仍需由后续装配保证。
- Retry 清除旧的有效 attempt/lease 并移交内部等待 Consumer；未到期任务不返回，恢复扫描保存游标；终结清理每条 entry 的 c/a/l/o/n/e 元数据。
- 失败归档先检查 PEL、元数据及失败流容量，再追加失败记录、ACK/XDEL、清理元数据；正常键类型与所需 Redis 命令权限下，后续操作没有由调用参数引入的可失败前提。
- 坏信封可取得 Lease 并携带 RawPayload/InvalidReason 返回；归档保存 payload。脚本异常和无效返回被保守归类为 `ErrResultUnknown`。
- 测试依赖未配置时允许 skip；已配置但 URL 非法或 Redis 不可达时使用 Fatal，没有将故障依赖伪装成 skip。
- 根模块锁定 go-redis v9.23.0，与根 Go 1.26.0 一致；Demo 当前尚无 adapter 使用点，不要求本任务增加依赖。

## 非阻塞运维边界

Consumer 名按每次进程启动重新生成，Redis 的消费组 Consumer 记录会随重启累积，当前 Queue 未清理空 PEL Consumer。后续生命周期/运维可安全清理已停止且无 pending 的 Consumer；不能对仍有 pending 的 Consumer 直接 DELCONSUMER，以免破坏恢复。该项不扩大为本任务阻塞修复。

## 审查验证说明

本次执行静态审查，并核对本地锁定版本的 go-redis 重试实现；未声称已执行上述网络故障复现。任务报告已有真实隔离 Redis 的全量测试和 race 证据，本次未重复运行这些测试。当前目录无 Git，按文件检查点审查，未初始化仓库或修改实现文件。


## 修复轮 1 复验

- 复验范围仅为 NewQueue 客户端配置检查、修改后的 `queue_integration_test.go` 与实施报告；未扩展至原未修改区域。实际没有单独的 `submit_reply_lost_test.go`，TCP 代理和用例均位于集成测试文件中。
- `playercmd/redis/queue.go:53` 精确限定 `*redis.Client`，同时拒绝 typed nil、其他 UniversalClient/ClusterClient，并在 `queue.go:54` 验证归一化后的 MaxRetries 为 0。`redis.NewFailoverClient` 返回同一 Client 类型，因此符合既定支持边界；实现没有修改借用客户端配置。
- `playercmd/redis/queue_integration_test.go:93` 验证默认客户端拒绝、禁重试客户端接纳、ClusterClient 拒绝。`queue_integration_test.go:319` 的真实 TCP 测试将脚本发送给独立 Redis，读取服务端响应后断开连接；断言返回 ErrResultUnknown 且工作 Stream 仍有 1 条消息。测试不会将已配置但不可用的 Redis 转为 skip。
- 独立定向验证命令：`GAME_TEST_REDIS_URL=redis://127.0.0.1:16379/0 GOCACHE=/private/tmp/game-playercmd-go-cache go test ./playercmd/redis -run '^(TestNewQueueRequiresRetriesDisabledStandaloneClient|TestQueueSubmitReplyLostReturnsUnknown)$' -count=1 -v`。首次在沙箱中因本地临时端口 bind 被禁止而失败；获得工具审批后原命令通过，两项均 PASS，包耗时 0.272s。未重跑全量测试。
- 原 P1 的错误路径已在构造边界被排除，真实回复丢失仍按 Unknown 处理；可以进入后续任务。生产装配仍需显式传入 `MaxRetries: -1`，否则 NewQueue 将按设计拒绝启动。

非阻塞测试说明：代理当前会丢弃所有 EVAL/EVALSHA 的非 NOSCRIPT 响应（`queue_integration_test.go:404`），且容量设为 1，所以 XLEN=1 单独不能证明脚本执行次数为 1；即使发生重放，后续 BUSY 也会被丢弃。无重放保证来自已验证的 Client 配置检查。后续可增加脚本执行计数或仅丢弃首个成功响应，使测试直接覆盖“不重放”的断言，实施报告也可避免将 XLEN=1 单独表述为执行次数证明。此点不影响本轮修复批准。
