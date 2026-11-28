# 在线与离线玩家内部命令实施计划

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** 在保留 etcd 路由的基础上，使用 Redis Streams 驱动在线与离线玩家内部命令，支持普通点赞并允许异常回档。

**Architecture:** 内部命令通过有界 Redis Stream 暂存，由消费者定位目标 owner，进入现有玩家 actor 的串行范围执行。PostgreSQL 继续维护权威归属，工作副本使用 Deferred 内存发布；Applied 后确认消息，玩家数据后续批量落库。

**Tech Stack:** Go 1.26.0、现有 protobuf/gRPC、etcd、PostgreSQL/pgx/sqlc、Redis Streams、go-redis/v9。

**Spec:** [已确认设计](../specs/2026-10-17-player-commands-design.md)。执行者必须同时阅读设计、计划及 AGENTS.md。

## 全局约束

- 保留 etcd 路由、PostgreSQL owner/epoch 校验，不使用 Redis 锁取代归属。
- 允许崩溃或强制接管丢失近期状态及去重信息，不承诺固定回档窗口或跨故障严格一次执行。
- 同一玩家的客户端请求、内部命令、登录、保存与回收共用一个 runtime；不得创建平行写入者。
- Redis 使用单 Stream/单工作消费组、失败 Stream、有界接纳、noeviction、AOF everysec；未完成任务不得因 MAXLEN/TTL 被删。
- 内部命令协议版本为 1；不保证消费顺序等于业务发生顺序；不支持付款/资产转移或跨玩家事务。
- 实施与测试由 `gpt-6-luna`、`reasoning_effort: high`、`fork_turns: none` 子智能体完成；主会话审查并验收，修复交回原编码子智能体。不自行改用其他模型。
- 新类型、导出接口、关键状态/生命周期边界添加中文注释。生成文件只通过生成器修改。
- 当前目录没有 Git 仓库：不初始化仓库、不伪称提交。执行时若仍如此，按文件检查点记录差异；若已恢复 Git，先查用户改动，每个任务只提交自身文件。
- Redis 为可选功能；禁用时原有 Demo 与 minimal 不需要 Redis，原有推送行为不变。
- 不读取或输出密钥。真实集成测试用明确的测试连接、独立 schema/Redis namespace，禁止 FLUSHDB 和清理用户数据。

## 审查重点

1. A=B 及循环命令不能死锁；客户端重试不得更换操作 ID（任务 1、4、9）。
2. A 断线、XADD 确认丢失、RPC 确认丢失不得被误报为明确未执行（任务 3、4、7）。
3. 本节点有 owner 但无 actor、退休占位、旧代缓存不能造成第二个写入者（任务 2、5）。
4. 延迟 worker 在消息被重新领取后返回，不得破坏新消费者的重试元数据；重复完成/失败归档不得重复写失败记录（任务 3、6）。
5. Redis 禁用、部分启动失败及停机超时不能遗留 worker、提前关闭数据库或误 ACK（任务 8、10）。

## 文件与依赖边界

| 范围 | 文件 | 职责 |
| --- | --- | --- |
| 内部命令核心 | 新增 `playercmd/{message,registry,scope,errors,queue,worker,router}.go` 及对应测试 | 信封、去重键、注册、收集、消费和归属路由；不依赖业务或 Redis 客户端 |
| Redis | 新增 `playercmd/redis/{queue,scripts}.go`、`queue_integration_test.go` | 原子接纳、读取、pending、退避、成功清理、失败归档 |
| 归属 | 新增 `ownership/activation.go`、Demo `postgres/activation.go` 及测试 | 空闲归属获取、存在性和未知提交处理 |
| 玩家 | 新增 `player/{commands,activation}.go` 及测试；修改 `service.go/options.go/lifecycle.go` | 同一 actor 内执行内部命令、无会话激活、回收 |
| RPC | 新增 `playercmd/rpc/{client,server,protocol}.go` 及测试；修改 `api/framework/v1/framework.proto` | 独立鉴权的单跳投递 |
| Demo 装配 | 新增 `internal/app/commands.go`、`internal/platform/config/commands.go` 及测试；修改 app、player 装配 | 启停、配置、注册、观察 |
| 示例与文档 | Demo `models/social.go`、`api/client/v1/social.proto`、`internal/game/social/handler.go`、`api/internal/v1/social.proto`；指南和测试脚本 | 点赞和查询、内部载荷生成、实际验证 |

上表 Demo 路径以 `examples/demo/` 为根。不要为本功能进行无关的大规模重构。任务依赖：1→3/4；1+2→5；3+5→6（fake Forwarder）；1+5+6→7；全部基础能力→8→9→10。执行按下列顺序串行通过审查。

## 任务 1：内部命令契约、注册与去重边界

**文件：** 新增 `playercmd/message.go`、`registry.go`、`scope.go`、`errors.go` 及对应 `_test.go`。

**接口：**

```go
type Message struct {
    Version uint32
    Source, Target ownership.Key
    Command uint32
    OperationID string
    CreatedAt time.Time
    Body []byte
}
type Delivery struct { Message Message; Owner ownership.Token }
type Receipt struct { EntryID string }
type Sender interface { Submit(context.Context, Message) (Receipt, error) }
type Receiver interface { ExecuteInternal(context.Context, Delivery) error }
type Registry[S any] struct { /* 冻结后的强类型处理器映射 */ }
func NewRegistry[S any](maxBodyBytes int) *Registry[S]
func Register[S any, P proto.Message](r *Registry[S], id uint32, prototype P,
    handler func(context.Context, *S, P) error) error
func (r *Registry[S]) Freeze()
func (r *Registry[S]) Prepare(m Message) (dispatch.Prepared[S], error)
func Operation(m Message) (id string, digest [32]byte, err error)
func Source(ctx context.Context) (ownership.Key, bool)
func DeferSubmit(ctx context.Context, target ownership.Key, command uint32,
    operationID string, body proto.Message) error
```

Registry.Prepare 只生成 Write/Deferred 使用的工作闭包，不触碰 actor。成功结果为固定空字节结果，由 Store 保存重放。内部编号限定 `0x70000000..0x7fffffff`，客户端路由禁止注册此区间（修改 `dispatch/router.go` 并新增边界测试），避免共享 Store 操作编号碰撞。

Scope 使用 `NewScope(ctx, source, maxBodyBytes)` 返回 context 和收集器，`Seal(success bool) []Message` 一次性转交；每个客户端请求最多一个命令。Scope 由框架创建，校验真实 source、操作 ID、载荷和目标，复制 protobuf；handler 返回后禁止追加。创建时间由服务端设定。Source 与目标 `notification.Player` 身份含义不能混淆。

- [ ] 写失败测试：`TestOperationIdentity` 断言同 ID/同参数仅改变 CreatedAt 不改变摘要；改变来源改变派生键；相同作用域同 ID 异载荷派生键相同但摘要不同。`TestRegistryRejectsInvalid` 断言零身份、越界编号、未知版本、错误类型及超限均失败。
- [ ] 运行 `go test ./playercmd ./dispatch`，确认因缺少接口/行为失败。
- [ ] 实现上述接口与类型。操作 ID 用源/目标/命令/原操作 ID 的无歧义长度编码做 SHA-256 十六进制派生；摘要使用规范化 protobuf 与稳定身份字段，排除时间戳。错误至少有 Disabled、Invalid、Conflict、NotFound、StaleOwner、Busy、Draining、Unavailable、ResultUnknown、BusinessRejected。
- [ ] 写并通过 `TestScopeCopiesAndSeals`：第二次追加、封存后追加、无框架 context 调用均拒绝；源 protobuf 后续修改不影响信封；失败封存不产生效果。
- [ ] 运行 `go test -race ./playercmd ./dispatch`。审查公开 API、幂等作用域和包依赖，形成检查点。

## 任务 2：原子获取离线归属

**文件：** 新增 `ownership/activation.go`、`examples/demo/internal/storage/postgres/activation.go`、`activation_test.go`。不修改登录 Claim 的行为。

**接口：** `type IdleAcquirer interface { TryAcquireIdle(context.Context, Key) (Token, error) }`。nil error 表示已确认本节点可持有；`ErrOccupied` 携带返回的当前 owner token；`ErrPlayerNotFound` 不创建行；提交未知返回候选 token 与可判定错误，候选不得用于执行。

- [ ] 写失败集成测试 `TestTryAcquireIdleConcurrent`：两个节点并发竞争已有无 owner 玩家，仅一个新 epoch 生效；输方得到 Occupied 和赢家 token。`TestTryAcquireIdleMissing` 断言查询后玩家行数不变。
- [ ] 用测试数据库运行 `go -C examples/demo test -count=1 ./internal/storage/postgres -run TestTryAcquireIdle`，确认新能力缺失导致失败；未配置连接不能当作通过。
- [ ] 实现玩家行锁、数据库时钟检查、有效归属保护、溢出检查和同步提交。已有有效本节点归属返回相同 token，不递增 epoch；过期归属产生新 epoch。提交未知使用现有 commitError 分类。
- [ ] 添加 `TestTryAcquireIdleVsLogin`、`TestTryAcquireIdleCommitUnknown`：登录接管与离线抢占有序；旧 token 无法保存；未知提交返回候选且条件释放不影响后续 owner。
- [ ] 运行该包相关测试和 race 测试；审查事务锁顺序、无账号创建及错误契约，形成检查点。

## 任务 3：Redis 队列及原子容量控制

**文件：** 新增 `playercmd/queue.go`、`playercmd/redis/queue.go`、`scripts.go`、`queue_integration_test.go`；更新根与 Demo `go.mod/go.sum`（按需要）。

**接口：**

```go
type Entry struct { ID string; Message Message; Attempt int64; Lease string }
type Queue interface {
    Sender
    Read(context.Context, string, int) ([]Entry, error)
    Recover(context.Context, string, int) ([]Entry, error)
    Retry(context.Context, Entry, time.Time, string) error
    Complete(context.Context, Entry) error
    Fail(context.Context, Entry, string) error
}
```

Redis Queue 同时实现 Sender；`Read` 为有界阻塞读取，`Recover` 内部保存公平扫描游标；Entry.Lease 是读取/领取后登记的尝试代次，所有终结和重试脚本检查代次，过时调用无副作用。Attempt/lease/next-at 存于同槽元数据，完成时删除。

- [ ] 在安装依赖前查询 go-redis 官方发布与 Go 兼容性，选定 v9 稳定补丁并锁定，记录确切版本；Redis 测试镜像选受支持且具备 XAUTOCLAIM 的稳定版本并锁定 tag/digest。不使用浮动 latest。
- [ ] 编写真实 Redis 失败测试 `TestQueueAdmissionBounded`、`TestQueueCompleteIdempotent`、`TestQueueStaleLease`：容量并发不可超额，错误返回不谎报 Accepted；旧 Lease 的 Retry/Fail/Complete 不能改变新处理状态。
- [ ] 运行 `go test ./playercmd/redis -run TestQueue -count=1`，确认缺少实现导致失败。
- [ ] 实现 queue Options：Redis 借用客户端、namespace、group、MaxEntries、MaxFailedEntries、MaxBodyBytes、ReadBlock、ClaimIdle。默认见任务 8。namespace 带 hash tag；Lua 负责长度检查/XADD、代次校验/XACK/XDEL、失败归档和元数据清理。脚本先检查所有可失败前提，不能依赖 Lua 自动回滚。
- [ ] 实现 pending 恢复、retry-at 退避和 namespace 初始化检查：消费组从 `0` 创建，拒绝意外多工作消费组；断连/脚本响应丢失返回 ResultUnknown，明确容量拒绝返回 Busy；不对模糊写错误换操作 ID自动重试。
- [ ] 添加 `TestQueueFailureCapacity`、`TestQueueUnackedRetention`、`TestQueueAckReplyLost`、`TestQueueRetryDue`，断言失败队列满时源消息保留、不裁剪 pending、重复归档不重复追加、未到重试时间不投递。
- [ ] 运行 `go test -race -count=1 ./playercmd/redis`（提供测试 Redis），关闭/重连测试后确认独立 namespace 可清理；形成检查点。

## 任务 4：客户端 handler 后置提交与真实 Accepted

**文件：** 新增 `player/submissions.go`、`submissions_test.go`；修改 `player/service.go`、`options.go`。

**接口：** `SubmissionOptions{Sender playercmd.Sender; Context context.Context; Timeout time.Duration; MaxBodyBytes int}`，通过 `player.Options.Submissions` 可选注入。消费处理所需 Registry 在任务 5 注入。

- [ ] 写失败测试 `TestSubmitAfterActorReleased`：阻塞 fake Sender.Submit 时，A 的下一条 actor 命令仍能执行。`TestAcceptedRequiresEnqueue`：Sender 明确失败则客户端非 OK；结果未知映射现有 CODE_RESULT_UNKNOWN；成功才发出 handler 原成功响应。
- [ ] 运行 `go test ./player -run 'TestSubmit|TestAccepted'`，确认缺少行为。
- [ ] 在玩家 handler scope 创建时注入任务 1 的单条收集器。首期仅允许 `Transient && !RetainsState` 的无状态客户端入口调用 DeferSubmit，内部命令和 Write/Read handler 拒绝，避免 A 修改与入队原子性的误解。
- [ ] 将封存效果随 actor result 交给 Handle；Handle 在 actor 返回、归属保护释放之后，使用服务生命周期+超时提交，再决定响应。客户端取消造成 actor 结果无法领取时，不声明 Accepted；客户端重试使用原操作 ID。
- [ ] 通过 `TestSubmitClientDisconnect`、`TestSubmitSamePlayer`、`TestSubmitForbiddenScope`：真正开始的入队不随客户端断开取消；A=B 不死锁；失败 handler 不发送；关闭后拒绝新提交。
- [ ] 运行 `go test -race ./player ./playercmd`，回归原 notification 效果处理，形成检查点。

## 任务 5：内部执行、离线 actor 与代次回收

**文件：** 新增 `player/commands.go`、`activation.go`、对应测试；修改 `service.go/options.go/lifecycle.go`。

**接口：** Options 新增 `Internal *playercmd.Registry[S]` 与 `IdleOwnership ownership.IdleAcquirer`；`Service.ExecuteInternal(ctx, Delivery) error`、`Service.ActivateIdle(ctx, ownership.Key) (ownership.Token, error)`。内部命令使用原 command 的显式种类分支，不通过伪造 session/generation 绕过登录保护。

- [ ] 写失败测试 `TestInternalSerializesWithClientAndFlush`、`TestOfflineActivateAndExecute`、`TestDisconnectedDirtyStateReused`，断言同一 B 最大同时运行数为 1、无 session 能执行、离线处理不覆盖已有脏缓存。
- [ ] 运行 `go test ./player -run 'TestInternal|TestOffline|TestDisconnected'`，确认行为尚不存在。
- [ ] 实现内部分支：检查 registry、当前 owner/epoch、共享 admission、Touch 与 PrepareContext；注入 target 与可信 source；执行 Store.ExecuteWithPolicy(..., Deferred, ...)。工作副本发布成功才返回 nil；操作冲突保留分类，业务拒绝使用可公开的稳定原因码。
- [ ] 实现 ActivateIdle：仅该任务允许创建 actor；重复激活复用本节点有效 token；DB 操作在 actor 内，factory 无 I/O；退休占位返回 Busy。获取未知结果记入候选清理，不运行业务。
- [ ] 扩展生命周期内部活动时间。无会话/已断线演员空闲回收，在线玩家不因内部空闲回收；失败回收保留占位。旧 epoch 丢失后按 token 逐出旧缓存并重建状态，不污染新代。
- [ ] 新增并通过 `TestInternalExistingOwnerWithoutActor`、`TestInternalRetiring`、`TestInternalLoginEpochSwitch`、`TestInternalUnknownActivation`、`TestInternalIdleRetirement`、`TestInternalAEqualsB`。覆盖最近内部活动延后回收、登录新代不能重用旧代缓存。
- [ ] 运行 `go test -race ./player ./actor ./ownership`，审查 runtime→lifecycle 锁序及 Store 访问边界，形成检查点。

## 任务 6：归属路由和消费调度（RPC 先用 fake）

**文件：** 新增 `playercmd/router.go`、`worker.go` 及测试。

**接口：**

```go
type Forwarder interface { Forward(context.Context, discovery.Node, Delivery) error }
type Activator interface { ActivateIdle(context.Context, ownership.Key) (ownership.Token, error) }
type Executor interface { Execute(context.Context, Message) error }
func NewRouter(opts RouterOptions) (*Router, error)
func (r *Router) Execute(context.Context, Message) error
func NewWorker(q Queue, executor Executor, opts WorkerOptions) (*Worker, error)
func (w *Worker) Start(context.Context) error
func (w *Worker) StopAdmission()
func (w *Worker) Drain(context.Context) error
```

RouterOptions 包含 Directory、Locator、Local Receiver、Activator、Forwarder、NodeID、Timeout；WorkerOptions 包含 ConsumerPrefix、Concurrency、BatchSize、AttemptTimeout、RetryMin、RetryMax、MaxAttempts、MaxAge。生命周期 Context 必须覆盖 Drain。

- [ ] 写失败测试 `TestRouteMissingUsesAuthority`、`TestOwnerUnavailableDoesNotSteal`、`TestWorkerAckOnlyAfterApplied`：有效 owner 不可达不能激活、Redis 没有结果确认时不丢任务。
- [ ] 运行 `go test ./playercmd`，确认新行为失败。
- [ ] 实现路由：etcd 提示→投递，缺失或明确 StaleOwner→权威 Lookup；无有效归属→本地 ActivateIdle；Occupied 使用返回 owner。每次尝试最多一次权威刷新，不无限转发/重试；每次消费重试重新解析，超时统一结果未知。
- [ ] 实现固定 worker 调度，交替服务新消息和到期 pending，限制读取批次及内存缓冲。nil 执行结果 Complete；可重试错误 Retry；永久错误/超限 Fail。退避取 `min(RetryMax, RetryMin*2^(attempt-1))` 并防溢出。
- [ ] 添加 `TestWorkerStaleAttempt`、`TestWorkerPermanentFailure`、`TestWorkerBackoff`、`TestWorkerDrainTimeout`，使用可控时间源测试退避；断言失败归档失败不 ACK、超时不强杀 Go goroutine、Drain 未完成不能释放借用资源。
- [ ] 运行 `go test -race ./playercmd ./player`；用 fake Forwarder 完成此阶段，待任务 7 接入真实 RPC。形成检查点。

## 任务 7：内部 gRPC 命令协议与适配

**文件：** 修改 `api/framework/v1/framework.proto`；新增 `playercmd/rpc/{client,server,protocol}.go` 与测试；通过 `make generate-protocol` 更新生成产物。

**接口：** 新增独立 `PlayerCommandService.Execute`，请求含版本、Message 稳定字段、CreatedAt、预期 Owner；响应版本 1，状态零值必须为 UNSPECIFIED，Applied 使用非零值。Client 实现任务 6 Forwarder；Server 注入任务 1 Receiver。命令执行结果为业务终结/重试分类，不复用 PushStatus。

- [ ] 编写 `TestCommandRPCUnknownResponse`、`TestCommandRPCAuth`、`TestCommandRPCBodyLimit`：空响应不能成功，未认证不触碰 receiver，超限与未知版本拒绝。
- [ ] 运行相关测试确认失败；修改 proto 并执行 `make generate-protocol`。保留现有 PushService wire 兼容。
- [ ] 实现 `NewClient(ClientOptions) (*Client,error)`、`Client.Forward(ctx,node,delivery) error`、`Client.Close() error`，以及 `Register(server *grpc.Server, opts ServerOptions) error`。复用现有地址验证规则和连接预算方式，不复制弱化认证；跨主机必须 TLS，不启用应用透明重投/hedging。
- [ ] 实现超时/断连为 ResultUnknown；StaleOwner、Busy、NotFound、Conflict、BusinessRejected 等映射稳定状态，未知状态映射 Unavailable。原始内部错误不透出客户端。
- [ ] 通过 `TestCommandRPCReplyLost`、`TestCommandRPCConcurrentClose`、TLS 测试和客户端连接上限测试。运行 `go test -race ./playercmd/rpc ./notification/rpc ./wire` 与 `make check-generated`，形成检查点。

## 任务 8：配置、资源装配与有序停机

**文件：** Demo 新增 `internal/platform/config/commands.go`、测试、`internal/app/commands.go`、`commands_lifecycle_test.go`；修改 config、app、push.go、`internal/player/service.go`，按需修改 `server/options.go`、`server/server.go` 以增加显式停机钩子。

**接口：** Demo `CommandOptions` 由 GAME_COMMAND_* 配置解析；功能开关为 `GAME_COMMAND_ENABLED`（默认 false），Redis 连接 `GAME_COMMAND_REDIS_URL`、命名空间 `GAME_COMMAND_NAMESPACE`；`commandRuntime` 持有 Sender、Router、Worker 和借用/拥有资源。

默认值（均可配置并校验）：最大正文 16 KiB、工作消息 100000、失败消息 10000、worker 8、批次 16、入队超时 2 秒、单次投递预算 3 秒、阻塞读取 1 秒、ClaimIdle 30 秒、退避 1 秒至 30 秒、最多尝试 100 次、最大任务存留 24 小时。ClaimIdle 必须大于投递预算；过期转失败队列，不静默丢弃。Memory budget 还须纳入元数据开销，不将正文上限乘条数宣称为精确 RSS。

- [ ] 写失败测试 `TestCommandsDisabledNeedsNoRedis`、`TestCommandsConfigValidation`：禁用无依赖；启用必须有 DB、etcd、合法内部 RPC 配置；不合法预算和 URI 拒绝且日志不含密码。
- [ ] 运行 Demo config/app 测试确认新行为失败。
- [ ] 复用现有 etcd 客户端、Directory 与内部 gRPC listener，在同一个 server 注册独立命令 service；保持 PushService 原接口与推送协商行为。目录发布仍由现有在线流程维护。
- [ ] 在 app 装配 Registry/Store/IdleOwnership/SubmissionOptions/Router/Worker；启动顺序保证节点发布与接收端可用后再消费；初始化失败逆序关闭已拥有资源，借用资源不能重复 Close。
- [ ] 增加启停编排：拒绝提交/停止领取→等待已领取任务及其确认→停止内部 RPC 接纳→原核心排空/保存→释放归属→关闭目录、RPC 客户端、Redis、DB。续租覆盖任务执行和保存；超过预算仍等待资源实际不再使用后关闭，不能后台任务继续访问已关闭连接。
- [ ] 添加 `TestCommandsPartialStartFailure`、`TestCommandsShutdownKeepsLeaseUntilFlush`、`TestCommandsRedisOutage`、`TestCommandsShutdownPending`；暴露队列、pending 年龄、结果未知、去重、激活及失败指标。Redis 不可用时功能不就绪且入队明确报错，不隐式降级为内存队列。
- [ ] 运行 `go -C examples/demo test -race ./internal/platform/config ./internal/app ./internal/player` 和核心 server 测试；形成检查点。

## 任务 9：点赞演示及模型生成

**文件：** 新增 Demo `models/social.go`、`api/client/v1/social.proto`、`api/internal/v1/social.proto`、`internal/game/social/handler.go`、`handler_test.go`；修改 Makefile 内部 proto 生成目标、`scripts/check-protocol.py`、Demo 注册/CLI、`internal/app/commands_integration_test.go`。

**接口：** 内部 `LikeReceived` 载荷为空，可信来源来自 Source；内部编号 `0x70000001`。客户端 `1008001_N` 请求 `SocialLikeRequest{realm_id,player_id,operation_id}`、响应 `SocialLikeResponse{accepted}`，加 `@stateless`；客户端 `1008002_R` 查询自己的点赞总数。1006001/1006002 已被现有 ping.proto 使用，禁止覆盖。新增 Social 实体 `Likes int64`，无每日限额、取消点赞或回执推送。执行前检查 int64 溢出。

- [ ] 写失败测试 `TestLikeAcceptedAndApplied`、`TestLikeOperationReplay`、`TestLikeOverflow`：Accepted 只在入队成功，重复原操作计数不增，溢出不发布副本。
- [ ] 用 modelgen/protocolgen 生成实体、迁移与客户端路由。内部 proto 的 go_package 设置为 `example.local/demo/gen/command/v1;commandv1`，直接用 protoc 生成至 Demo `gen/command/v1`，避免 Go 的 internal 导入限制；纳入一致性检查，不能被客户端协议扫描器自动注册。
- [ ] 实现 handler：SocialLike 仅 DeferSubmit；LikeReceived 在 B 工作实体中加一；SocialGet 返回当前值。注册内部 Registry 并注入 app。CLI 增加点赞目标/操作 ID 与查询参数，不打印票据。
- [ ] 通过真实 Redis/PostgreSQL/etcd 两节点验证：在线同节点、跨节点、断线保留、无 actor 离线处理、重新登录查询、A=B、同 ID 重放与同 ID 异请求冲突。测试数据按 namespace/schema 隔离。
- [ ] 运行 `make generate`、`make check-generated`、Demo 相关包测试，确认 minimal 仍构建通过；形成检查点。

## 任务 10：故障验收、容量测量和接入文档

**文件：** 新增 `docs/玩家内部命令开发指南.md`、`scripts/test-player-commands.sh`、`docs/superpowers/plans/2026-10-17-player-commands-results.md`；更新 README/Makefile；补充相关故障集成测试及 benchmark。

- [ ] 新增 `make test-commands`：要求 GAME_TEST_DATABASE_URL、GAME_TEST_ETCD_ENDPOINTS、GAME_TEST_REDIS_URL，检查未配置时显式失败，不将集成测试 skip 作为通过。
- [ ] 添加故障用例：消费者执行前退出后重领；Applied 响应丢失；ACK 后未落库进程退出；登录强制接管；Redis 重启；DB 故障积压；失败队列满。故障注入仅测试构造注入，不增加生产后门。允许损失的用例验证“不会谎称持久可靠”，而不是要求所有故障必然丢失。
- [ ] 运行 `make check build` 与 `make test-commands`。任务 2 的真实数据库测试必须运行；缺失环境单独记录为未验证，不宣称全部通过。各项一次通过后仅因新变更/失败重复相关检查。
- [ ] 用固定种子/载荷分别测热在线、冷离线、集中同一玩家与均匀玩家负载。记录机器配置、并发、接收及生效 P50/P95/P99、吞吐、积压恢复和 DB 调用量；不将不同持久化保证的数字直接宣称性能提升。
- [ ] 写中文指南：Accepted/Applied/保存区别、操作 ID、配置、离线获取、恢复、DLQ 检查与容量、停机、允许回档、功能禁用和依赖版本。禁止提供破坏性的全库 Redis 清理命令。
- [ ] 主会话检查完整差异和验证证据，按项目约定把问题交回原 Luna 修复，再复验。结果文档区分实测通过、跳过与已知限制。

## 计划自审与执行交接

- 设计的归属、离线、队列、可信身份、失败语义、容量、生命周期、示例和验收均有对应任务。
- 生产者确认在任务 4，消费者确认在任务 6，Redis 数据清理在任务 3；不能把入 actor 队列视为 Applied。
- 先以 fake Forwarder 验证 Router，后接真实 RPC，避免任务依赖循环。
- 此文件仅为计划。用户审阅确认后，按 AGENTS.md 使用 Luna 分任务实施；每次派发带设计、相关任务、接口、修改范围和验证命令，不依赖历史继承。
- 当前没有 Git，所有提交步骤以文件检查点替代；不能为使用 worktree 擅自初始化或移动用户项目。
