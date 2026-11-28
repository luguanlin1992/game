# 跨节点在线玩家推送 Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** 后台任务和玩家业务可以按区服、玩家 ID 向本节点或其他节点的在线客户端发送通知，并明确区分拒绝投递与结果未知。

**Architecture:** PostgreSQL 继续作为玩家归属和资产写入的权威，etcd 保存节点地址与可修复的在线路由，节点间用 HTTP/protobuf RPC 投递。目标节点在归属保护下向当前会话的有界队列入队；业务通知收集后在事务与 actor 执行结束时发送。

**Tech Stack:** Go 1.26、现有 protobuf/protoc/sqlc 工具链、Go net/http、官方 etcd client/v3、PostgreSQL/pgx、Podman。

**Spec:** [已确认设计](../specs/2026-10-05-cross-node-push-design.md)。设计已于本轮对话确认；本计划待用户审阅并选择执行方式。

## Global Constraints

- 中文文档、GoDoc 和关键并发/所有权注释遵循根目录 AGENTS.md。
- Envelope 协议版本保持 1；现有字段编号、请求/响应枚举、数据库历史迁移不可更改。
- `KIND_PUSH` 的 `request_id=0`、`code=CODE_OK`；只向明确协商能力的会话发送推送。
- NodeID 每进程随机生成且不复用；跨节点使用 PostgreSQL epoch，本地替换使用 session ID/generation。
- 核心框架不能依赖 demo 业务/存储包；所有 `gen/` 产物通过项目命令生成。
- 目标端接纳成功不等于客户端收到；RPC 结果未知不自动重试；不提供离线消息、ACK、Outbox 或广播。
- 外部资源由 app 持有，框架 Done 之前不关闭数据库和 etcd；不创建每玩家后台 goroutine 或无界队列。
- 当前目录没有 Git 元数据：直接在当前工作区实施，记录验证结果，不擅自初始化仓库或执行无效提交。若执行前发现已成为仓库，再按每任务边界检查并提交本任务文件。

## Review Focus

1. 旧路由键已被 lease 删除，迟到发布者仍不能重建失效归属：任务 4 验证 PostgreSQL 保护覆盖发布。
2. 同节点重登与旧连接清理并发，不能清除新会话；登录响应必须先于推送：任务 5 验证可观测顺序。
3. 入队后解锁或 RPC 回包失败，不能报告为明确未投递并自动重发：任务 3、6 验证副作用边界。
4. handler 因取消可能晚于调用方返回才结束，通知仍须有界且不在事务/actor 锁内发送：任务 7 验证取消、资源生命周期和丢弃语义。
5. 网络地址、超长正文、typed-nil protobuf、未知命令及关闭后调用不得绕过边界：任务 1、6、8 覆盖拒绝和资源回收。

## 文件与接口总览

| 文件 | 职责 |
|---|---|
| `api/framework/v1/framework.proto` | 推送类型、登录能力协商、内部投递 protobuf |
| `notification/{message,registry,errors,service,deferred}.go` | 稳定通知 API、消息验证、路由发送、事务后收集 |
| `discovery/directory.go`、`discovery/etcd/*.go` | 目录契约与 etcd 租约、条件更新、节点发现 |
| `ownership/delivery.go`、demo `postgres/delivery.go` | 可选归属查询与受保护投递接口/实现 |
| `session/push.go`、`transport/{peer,server,push}.go` | 协商状态、登录后就绪钩子、会话投递和安全关闭 |
| `player/{online,push,notifications}.go` | 当前会话路由、生命周期修复、通知效果传递 |
| `notification/rpc/{client,server}.go` | 内部 HTTP/protobuf 单跳转发与认证 |
| `server/push.go`、demo `app/push.go` | 配置装配、启动/排空/健康状态 |
| demo `internal/game/notify/handler.go`、客户端接收文件 | A→B 示例和推送分发 |
| `scripts/start-etcd.sh`、`docs/跨节点推送指南.md` | 可复现本地运行及操作说明 |

依赖方向：discovery → ownership；notification → discovery/ownership/protobuf；notification/rpc → notification；player → notification/session/ownership；transport → session/wire；server/app 完成装配。notification 不导入 player、transport、server，避免循环依赖。现有 `player.Key` 是 `ownership.Key` 的别名。

为避免跨任务接口漂移，采用以下共享类型（字段均需按规范写中文约束注释）：

```go
// discovery 包
type Node struct { ID, Address string; Protocol uint32 }
type Route struct { Key ownership.Key; Owner ownership.Token }
type Directory interface {
    Node(context.Context, string) (Node, error)
    Route(context.Context, ownership.Key) (Route, error)
    Publish(context.Context, Route) error
    Remove(context.Context, Route) error
}

// notification 包；Body 是编码后的私有副本，禁止调用方之后修改。
type Message struct { Command uint32; Body []byte }
type Delivery struct { Key ownership.Key; Owner ownership.Token; Message Message }
type Receiver interface { Accept(context.Context, Delivery) error }
type Forwarder interface { Forward(context.Context, discovery.Node, Delivery) error }
type Sender interface { Send(context.Context, ownership.Key, uint32, proto.Message) error }

// ownership 包；与现有 Coordinator 独立，跨节点启用时显式要求。
type Locator interface { Lookup(context.Context, Key) (Token, error) }
type DeliveryGuard interface {
    Admit(context.Context, Key, Token, func() error) (accepted bool, err error)
}
```

`Admit` 的 accepted 只在回调成功接纳后为 true；回调返回错误保证未入队。accepted=true 后清理失败只能记录或转为结果未知，不能作为安全重试依据。用于目录发布的控制路径继续使用现有 Guard 的短超时保护，不把有网络 I/O 的发布塞进 Admit。

---

### Task 1：协议、消息注册与失败契约

**Files:** 修改 `api/framework/v1/framework.proto`、`wire/compatibility_test.go`、`scripts/check-protocol.py`（仅按实际生成检查需要）；新增 `notification/{message,registry,errors}.go` 及对应测试。

**Interfaces:** 产出 Message、Delivery、Receiver、Forwarder、Sender；`Registry.Register(command uint32, prototype proto.Message) error`、`Registry.Freeze()`、`Registry.Encode(command uint32, message proto.Message) (Message,error)`、`Registry.Validate(Message) error`。注册表构造参数为最大 body 字节数，Encode 在分配编码缓冲前检查 proto.Size。

关键兼容断言：`Kind_KIND_REQUEST == 1`、`Kind_KIND_RESPONSE == 2`、`Kind_KIND_PUSH == 3`、`(&LoginRequest{}).GetAcceptPush() == false`、`(&LoginResponse{}).GetPushEnabled() == false`。

- [ ] 写失败测试 `TestPushProtocolCompatibility`：旧 login 字节仍可解码，新增字段默认 false，REQUEST=1/RESPONSE=2/PUSH=3；协议版本仍为 1，推送 request_id=0。`TestRegistryValidation` 覆盖重复编号/类型、typed-nil、未注册/配错类型、冻结后注册和大小边界；编码后修改原消息不得改变 Message.Body。
- [ ] 执行 `go test ./wire ./notification`，确认因缺少新增协议/API 而失败。
- [ ] 协议增加 `accept_push=2`、`push_enabled=4`。增加内部 `PushDeliveryRequest`（版本、realm_id、player_id、node_id、epoch、command、body）、`PushDeliveryResponse` 与专属状态枚举；为每个状态建立到 notification sentinel error 的映射。
- [ ] 建立明确错误：Offline、StaleOwner、Backpressure、Draining、Unavailable、ResultUnknown、InvalidMessage、Unauthorized、Unsupported、Disabled、InHandler、EffectLimit、NotReady；使用 errors.Is 识别，业务错误详情不通过 RPC 泄漏。
- [ ] 执行 `make generate-protocol` 和 `go test ./wire ./notification`，确认通过；生成检查支持所有新增消息。将 notification、discovery 和各适配包加入 `internal/architecture/dependencies_test.go` 的公共依赖边界清单。
- [ ] 检查该任务差异，记录验证；有 Git 时仅提交该任务文件。

### Task 2：连接有界投递与协商状态

**Files:** 修改 `transport/{peer,server}.go`、`session/session.go`；新增 `transport/push.go`、`session/push.go` 及测试。

**Interfaces:** `(*transport.Server).Send(sessionID uint64, msg *frameworkv1.Envelope) error`；transport 增加可选 `Hooks{ResponseQueued func(*session.Session,*frameworkv1.Envelope), Closed func(*session.Session)}`，通过新的设置型构造参数兼容现有 New 调用；session 提供并发安全的 `SetPushEnabled(bool)`、`PushEnabled() bool`，只在登录建立期设置能力。

- [ ] 写失败测试 `TestPushConcurrentClose`、`TestPushOwnsPayload`、`TestPushBudgetIncludesInFlight`：并发入队/关闭无 panic，已入队副本不受调用者修改影响；排队与在写字节占用预算。`TestResponseQueuedHookOrder` 断言登录响应成功入队之后才运行钩子，入队失败不运行成功钩子。
- [ ] 执行 `go test ./session ./transport -run 'Push|ResponseQueued'` 确认失败。
- [ ] 统一 out 的入队、关闭和状态检查到 peer 锁；保留唯一 writeLoop，修正原“唯一生产者”注释。按 session ID 维护 peer 索引，Send 获取句柄后释放全局锁，再有界入队。Closed 清理即使握手/处理失败也只发生一次。
- [ ] 执行 `go test -race ./session ./transport`，保留现有停机排空、慢连接与 TLS 测试。
- [ ] 检查并记录该任务差异/验证，有 Git 时提交。

### Task 3：权威查询和推送接纳边界

**Files:** 新增 `ownership/delivery.go`、`examples/demo/internal/storage/postgres/delivery.go`、`delivery_test.go`。

**Interfaces:** 产出 Locator、DeliveryGuard；由 demo `Coordinator` 实现 `Lookup(ctx,key)` 和 `Admit(ctx,key,token,enqueue)`，保持现有 Coordinator 接口兼容。

关键拒绝断言：`accepted == false && errors.Is(err, ownership.ErrLost) && callbackCalls == 0`；接纳后清理错误断言：`accepted == true && callbackCalls == 1`。

- [ ] 写失败测试 `TestLookupRejectsExpiredOwner`（有效返回相同 node/epoch、过期或未建玩家返回无有效归属）；`TestAdmitSerializesTakeover`（回调内暂停，新 Claim 被阻塞）；`TestAdmitRejectsStaleToken`（回调不执行）；`TestAdmitReportsAcceptedAfterCleanupError`（回调已成功时不得返回 accepted=false）。使用已有随机 schema fixture。
- [ ] 设置已有测试数据库后执行 `go -C examples/demo test ./internal/storage/postgres -run 'Lookup|Admit' -count=1`，确认失败原因是功能缺失而非数据库跳过。
- [ ] Lookup 使用数据库实时时钟查询有效 owner，不续租；Admit 在玩家行锁下验证后仅运行非阻塞 enqueue，回滚释放锁。资源回收错误保留 accepted 事实；失败结果携带可记录错误，不再次投递。
- [ ] 执行该组测试并运行现有 ownership 测试；确认历史迁移无需变更。
- [ ] 检查并记录该任务差异/验证，有 Git 时提交。

### Task 4：etcd 目录与本地运行环境

**Files:** 新增 `discovery/directory.go`、`discovery/etcd/{directory,lease}.go` 及测试、`scripts/start-etcd.sh`；修改 `go.mod/go.sum` 和 Makefile 增加显式外部依赖测试入口。

**Interfaces:** 产出 Directory；etcd 适配 `New(client *clientv3.Client, prefix string, ttl int64) (*Directory,error)`、`Start(ctx context.Context,node discovery.Node) error`、`Healthy() bool`、`Generation() int64`、`Close(context.Context) error`。Generation 表示当前成功注册的 lease 代次，变化触发任务 5 的分批路由重建；适配不关闭借用 client。

- [ ] 写失败测试 `TestDirectoryConditionalRemove`、`TestNamespaceIsolation`、`TestLeaseRecoveryUsesNewGeneration`、`TestPublishRejectsLowerEpoch`。验证错代删除无效、prefix 非空且规范化、重建 lease 不自动恢复未经验证的玩家键。
- [ ] 检查现有 Podman 机器/容器/端口；从官方发行资料核对兼容 Go 1.26 的 etcd 3.6 补丁版，固定服务端镜像与客户端模块版本，禁止 latest。脚本只绑定回环端口和专用持久卷；匹配实例可复用，不匹配实例报错，不删除数据。启动用户已授权的单节点实例，使用 endpoint health 验证。
- [ ] 以 `GAME_TEST_ETCD_ENDPOINTS` 启用真实 etcd 测试，各测试使用随机 prefix；执行 `go test ./discovery/... -count=1` 确认失败。
- [ ] 实现 etcd compare-and-swap 发布/删除、健康状态与 keepalive 恢复；每个 RPC 有超时，重试有上限/退避。相同 epoch 只允许同 NodeID 重复发布；路由缺失使用独立 NotFound 错误。
- [ ] 集成任务 3 的 Guard 编写 `TestDelayedPublisherCannotRecreateStaleRoute`：旧 token、键已删除、新 Claim 已完成，旧发布被 PostgreSQL 拒绝，etcd 不出现旧路由。该用例放在 demo `postgres/delivery_test.go` 或 app 集成测试，避免核心模块依赖 demo。
- [ ] 执行真实 etcd 及该数据库用例；检查并记录版本、容器名和验证，有 Git 时提交。

### Task 5：玩家在线记录与路由发布/修复

**Files:** 新增 `player/{online,push}.go` 及测试；修改 `player/{options,service,lifecycle}.go`。

**Interfaces:** `(*Service[S]).Accept(ctx, notification.Delivery) error` 实现 Receiver；`ResponseQueued(sess,*Envelope)`、`ConnectionClosed(sess)` 对接 transport Hooks；`ReconcileRoutes(ctx,limit int) error` 分批扫描。新增可选 `PushOptions` 注入 Registry、Directory、DeliveryGuard、连接 Send 函数和 NodeID，所有依赖在开始处理请求前完成装配。

- [ ] 写失败测试 `TestPushNegotiation`（accept_push 且框架已启用才确认）；`TestLoginResponsePrecedesPush`（Ready 前返回 NotReady）；`TestOldCloseDoesNotRemoveNewSession`；`TestSameNodeReloginSerializesPush`；`TestAcceptDoesNotWaitForActor`；`TestRouteRepairBoundedAndFenced`（每批不超过 limit，失效 token 不发布）。
- [ ] 执行 `go test ./player -run 'Push|LoginResponse|OldClose|Relogin|RouteRepair|Accept'` 确认失败。
- [ ] 成功 Authenticate 后建立待就绪记录，ResponseQueued 验证同会话/代次后开放推送。回调仅设置状态，不在读取循环进行 etcd I/O。后台修复按 Guard 发布、必要时刷新，登录发布缺口由 Sender 的权威查询回退覆盖。
- [ ] Accept 取得快照后进入 Admit，在在线表短锁内重验 epoch/session/generation/能力/Ready，再调用 transport Send。旧清理仅条件移除自己的记录；条件 etcd 删除进入单一维护循环处理。若无需独立清理队列，允许残留路由到 lease 过期，由目标校验保证安全。
- [ ] 明确锁顺序并避免持 lifecycleMu 调用 runtime、session.Identity 或网络；与 existing retirement 配合，retiring/poisoned 记录不可投递。
- [ ] 执行 `go test -race ./player ./transport ./session`；检查并记录差异/验证，有 Git 时提交。

### Task 6：单跳 RPC 与发送服务

**Files:** 新增 `notification/service.go`、`notification/rpc/{client,server}.go` 及测试。

**Interfaces:** `notification.New(Options) (*Service,error)`，Options 包含 Registry、Directory、Locator、Local Receiver、Forwarder、NodeID、请求时限/并发限额；Service 实现 Sender，另提供 `SendEncoded(ctx,key,Message) error`、`Drain(ctx) error`。RPC `NewHandler(receiver notification.Receiver, opts ServerOptions) (http.Handler,error)`、`NewClient(opts ClientOptions) (*Client,error)`，Client 实现 Forwarder 并提供 Close。

- [ ] 写失败测试 `TestLocalAndRemoteRouting`、`TestMissingRouteFallsBackToAuthority`、`TestStaleOwnerRetriesOnce`、`TestUnknownNeverRetries`。用 httptest 断言目标入队后断开回包仅产生一次投递；另测错误认证、超长 body、未知版本/命令、跨节点请求的错误 NodeID、重定向不能泄漏认证凭据。
- [ ] 执行 `go test ./notification/...` 确认失败。
- [ ] 只开放 `POST /internal/v1/push`，protobuf content type，独立认证密钥、定长安全比较；请求体有硬上限，服务端并发有准入。非回环地址配置必须 TLS；客户端禁止跳转和自动应用重试、设置请求 deadline 和受限连接池。
- [ ] Sender 先编码验证，再查询目录，缺失或明确 StaleOwner 才权威解析；本地路径仍经过同一 Accept/Admit。最多两次投递尝试，第二次前必须得到明确未入队结果；其余模糊传输/响应错误保守为 ResultUnknown。重试测试断言 `errors.Is(err, ErrResultUnknown) && forwardCalls == 1`；显式旧归属最多 `forwardCalls == 2`。
- [ ] 增加 `(*Service).Stats() Stats` 的原子快照，包含尝试、接纳、离线、背压、结果未知、路由失败计数及在途数；app 将它们放入既有 `/debug/stats` 的 application 节点，绝不将接纳命名为客户端送达。
- [ ] 执行 `go test -race ./notification/...`，检查错误映射不包含内部错误详情；检查并记录差异/验证，有 Git 时提交。

### Task 7：事务后通知与业务 context

**Files:** 新增 `notification/deferred.go`、`player/notifications.go` 及测试；修改 `player/service.go` 和必要的 player options。

**Interfaces:** `notification.NewScope(ctx context.Context, registry *Registry, maxMessages,maxBytes int) (context.Context,*Scope)`、`notification.Defer(ctx,key,command,proto.Message) error`；`Scope.Seal(success bool) []Effect`，Effect 保存 Key、Message。player 的私有 result 增加 effects，外部 Handle 在 runtime 返回后通过 SendEncoded 投递。

- [ ] 写失败测试 `TestDeferredSuccessAndRollback`、`TestDeferredMarshalFailureDiscards`、`TestDeferredUnknownCommitDiscards`、`TestIdempotentReplayDoesNotRepeatEffects`；断言 handler 内无网络调用，Store.Execute/actor 已退出后才开始发送。
- [ ] 补测 `TestMutualNotificationNoDeadlock`、`TestScopeSealedRejectsLateDefer`、`TestScopeBoundedAndOwnsPayload`、`TestDirectSendFromHandlerRejected`、`TestCancelledActorResultDoesNotLeakWork`。超时后 actor 晚完成但返回值无人接收的通知允许丢弃，不能开启逃逸后台任务或泄漏 Scope。
- [ ] 执行 `go test ./notification ./player` 确认缺失 API/语义导致失败。
- [ ] Scope 用互斥保证封存与延迟调用边界；按消息数和总编码字节拒绝超额。状态/序列化/持久化整体成功才 Seal(true)，不通过重放响应重建通知。
- [ ] Handle 在 actor 返回后使用服务生命周期 context 派生短超时发送，受服务级准入控制；不沿用客户端取消，也不阻塞持锁 actor。失败写结构化结果计数且不改变已提交业务响应。Drain 等待已接纳发送，防止提前释放依赖。
- [ ] 执行 `go test -race ./notification ./player` 和真实数据库相关用例；检查并记录差异/验证，有 Git 时提交。

### Task 8：应用装配、配置与排空

**Files:** 新增 `server/push.go`、demo `internal/app/push.go`；修改 `server/{options,server}.go`、demo `internal/{app/app,platform/config/config,player/service}.go`；增加配置/生命周期测试。

**Interfaces:** app 提供 `Send(ctx,key,command,proto.Message) error` 转发 Sender。配置新增 etcd endpoints/prefix/认证/TLS、RPC listen/advertise/TLS/key、通知超时/并发/条数/字节；未配置启用字段时保留原装配行为。构造顺序通过闭包适配 Send 消除 player/transport 构造依赖，开始 Serve 前所有引用必须赋值。

- [ ] 写失败测试 `TestPushConfigurationValidation`：缺失数据库/地址/密钥、非回环明文、坏公告地址、非正预算拒绝；禁用模式 minimal 无外部连接。`TestPushStartFailureCleansResources`、`TestPushShutdownWaitsForAcceptedWork`、`TestLeaseLossChangesReadinessAndRepairs` 覆盖失败清理和恢复。
- [ ] 执行 `go test ./server` 与 `go -C examples/demo test ./internal/platform/config ./internal/app` 确认失败。
- [ ] 默认参数集中定义：etcd lease TTL 30 秒、目录/RPC 操作超时 2 秒、路由维护每秒最多 32 条、通知并发 64、每命令最多 16 条/256 KiB；单消息同时满足 Registry 上限及 transport MaxFrameBytes（包含 Envelope 开销）。参数可配置且校验。
- [ ] Start 完成 RPC 绑定与节点注册后才 ready。推送/目录健康状态与现有 ownership readiness 合取；关闭新发送与 RPC 接纳后等待在途，再排空 TCP 与 actor、撤销目录、释放归属，最后关闭借用资源。停机期间已经在执行的业务仍可提交，但其尚未进入发送服务的通知可能收到 Draining，按在线通知失败计数，不能回滚业务或无限延后停机。Done 覆盖新增维护协程和实际退出。
- [ ] 执行配置/生命周期 race 测试和 `make check-consumers`；检查并记录差异/验证，有 Git 时提交。

### Task 9：业务演示与客户端接收

**Files:** 修改 demo `api/client/v1/game.proto`、`internal/game/routes.go`、`cmd/client/main.go`、`cmd/loadtest/runner.go`；新增 `internal/game/notify/handler.go`、`cmd/client/receive.go` 及测试；更新 minimal 协议兼容测试。

**Interfaces:** demo 新增 COMMAND_NOTIFY_SEND=4001、独立 PushCommand 的 PUSH_NOTICE=5001；NotifySendRequest 指定 realm/player/text，响应仅表示业务已接纳通知意图，不能称为 B 已收到。NoticePush 包含内容与服务端确认的发送玩家身份。可信发送者通过 player PrepareContext 补充的只读身份获取，不能使用请求伪造来源。

- [ ] 写失败测试：空目标/区服非法/正文 UTF-8 字节数超过 1024 拒绝；有效请求调用 Defer；`TestReceivePushBetweenResponses` 验证响应关联不丢推送，`TestLegacyLoginNeverReceivesPush` 验证旧客户端兼容。未知推送编号报告并跳过该消息，不把它当成某请求响应。
- [ ] 执行 demo 对应测试确认失败。
- [ ] 新增模块并注册推送 Registry；客户端 `-listen` 保持接收、`-notify-player`/`-notify-realm`/`-notify-text` 发起演示请求；登录发送 accept_push 并检查 push_enabled。唯一读取循环负责路由帧；写入与心跳串行化，持续模式按既有连接空闲时限发送心跳。
- [ ] 压测在等待响应时统计并消费推送；不支持的协议帧仍报错。禁用推送服务器协商 false 时仍能执行原压测。
- [ ] 执行 `make generate-protocol` 和 demo/client/loadtest/minimal 相关测试；检查并记录差异/验证，有 Git 时提交。

### Task 10：双节点验收、操作文档与最终审阅

**Files:** 新增 demo `internal/app/push_integration_test.go`、`docs/跨节点推送指南.md`；更新 README、开发指南、自动模型与分布式归属指南、Makefile 和本计划进度。

**Interfaces:** 测试必须显式提供 `GAME_TEST_DATABASE_URL` 和 `GAME_TEST_ETCD_ENDPOINTS`；缺少依赖的显式 `make test-push` 目标报错，普通单元测试可以有标记的 Skip。每次测试随机 schema 和 etcd prefix，清理仅触及自己资源。

- [ ] 写端到端验收测试：两个真实 TCP 节点、两个在线玩家；A 的业务和后台调用分别通知 B。B 迁移后旧节点不得接纳新 token 的消息，旧连接清理不影响新会话；事务回滚不通知、幂等重放不重复。
- [ ] 覆盖队列满、目标停止、租约失效/恢复、路由发布失败后的回退、通知接纳后回包丢失、鉴权失败、停机时在途投递；使用可控屏障而非短 sleep 断言竞态。
- [ ] 执行 `make test-push`，真实依赖用例全部通过且没有 Skip；记录 etcd/数据库/工具版本，不记录密钥或连接口令。修复失败后仅重跑受影响测试，完成后运行 `make check` 与显式数据库测试。
- [ ] 编写中文指南：Podman 启动/检查、环境变量、双节点与票据命令、后台 API、handler Defer、客户端接收、错误语义和关闭方式。README 更新实际具备的能力，保留未实现的离线/可靠投递限制。
- [ ] 按 Review Focus 做最终审阅；修复实质问题并运行对应回归。确认旧资产 fencing 测试、三个 module 构建与生成检查仍通过。
- [ ] 报告修改范围、可用接口、实际运行的测试、容器状态和残余限制；有 Git 时按确认的流程提交，不擅自推送或发布。

## 计划自审结果

设计的协议、目录发布与修复、权威校验、并发关闭、事务后通知、客户端兼容、RPC 鉴权和资源排空均有对应任务。任务 3/4/10 使用真实依赖验证，任务 1/2/5/6/7/8/9 各有可独立运行的测试；任务间类型在共享接口区统一。

尚未执行实现或测试。本计划只新增文档。执行建议为本会话顺序实施：player、transport、ownership、通知与生命周期的接口高度相连，顺序实现便于持续验证这些约束；最终独立审阅按所选执行技能进行。
