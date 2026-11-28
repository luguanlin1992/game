# 共享场景服务与 Godot 客户端实施计划

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** 两个 Godot 客户端从不同 demo 进程进入同一独立场景，验证玩家互见、权威移动和重连。

**Architecture:** demo 保留登录、归属校验和客户端连接，通过内部 gRPC 调用单一场景服务。场景服务串行维护内存状态；demo 每 100 ms 获取各已订阅区服的最新完整快照，复用现有推送机制发给客户端。公共框架仅新增可信请求上下文，不依赖场景业务。

**Tech Stack:** Go 1.26、Protobuf、gRPC、现有 PostgreSQL/etcd、Godot 4.6.3、GDScript。

**Spec:** [已确认设计](../specs/2026-10-18-shared-scene-design.md)

## Global Constraints

- 相同区服共享场景，不同区服隔离；每区服固定场景 1。
- 地图 1024 × 768、速度 180 单位/秒、20 Hz 模拟、100 ms 快照、500 ms 无输入停止、5 秒成员超时。
- 默认每区服最多 32 人、最多 16 个已创建区服场景；位置只存内存。
- 启用场景需要 PostgreSQL 与 etcd，不新增 Redis 依赖；未开启场景的旧 demo 路径保持可运行。
- 首版场景 RPC 与 Godot 游戏连接只允许回环地址；不做跨主机部署、战斗、持久场景或高可用。
- 保持 Envelope 版本、登录编号和旧业务兼容；`gen/` 只能通过源协议生成。
- 新代码与协议添加中文注释，尤其说明并发、取消、身份、资源所有权及失败语义。
- 主会话负责规划；编码和测试交给 `gpt-6-luna`、`medium`、`fork_turns: none`；审查验收交给 `gpt-6-sol`、`medium`、`fork_turns: none`。修复交回原 Luna，再由 Sol 复审。
- 当前没有可用 Git 仓库；不创建 worktree、不初始化 Git、不执行提交。使用文件和验证记录作为各任务交付点。
- 不读取并打印私有配置值，不覆盖 `.env`，测试数据库/etcd 使用随机隔离范围。

## Review Focus

1. Leave 成功后迟到的 Enter 重试不得复活玩家；任务 2 覆盖同一入场序号的 tombstone 语义。
2. RPC 超时但服务端已执行时，重试不能创建第二个成员或重置位置；任务 2、3 验证稳定请求序号和幂等响应。
3. 原 demo 在玩家迁移后迟到清理，不得删除新成员或订阅；任务 4、6 验证完整代次条件清理。
4. 场景重启后版本从零开始，客户端必须通过启动标识识别，不能永久拒绝新快照或应用旧帧；任务 4、5、6 覆盖。
5. 大玩家 ID、半包、未知 Protobuf 字段和窗口失焦不能导致身份变形、解析错位或持续移动；任务 5 覆盖。

## 文件与交付边界

| 任务 | 文件与职责 |
| --- | --- |
| 1 | `player/request_context.go`、`player/service.go`、`player/request_context_test.go`：框架可信上下文；demo 的 `api/client/v1/scene.proto`、`api/client/v1/game.proto`、`api/internal/v1/scene.proto`：协议；`Makefile`、`scripts/check-protocol.py`：生成入口 |
| 2 | `examples/demo/internal/scene/world.go`、`membership.go`、`movement.go` 及对应测试：纯内存规则，不做网络调用 |
| 3 | `examples/demo/internal/scene/rpc/server.go`、`client.go`、`rpc_test.go`；`internal/platform/config/scene.go`、`scene_test.go`；`cmd/scene-server/main.go`：独立服务、安全与生命周期 |
| 4 | `examples/demo/internal/game/scene/handler.go`、`context.go`；`internal/app/scene.go`、`scene_test.go`；既有 `app.go`、`push.go`、`internal/player/service.go`：接入和快照转发 |
| 5 | `examples/demo/clients/godot/project.godot`、`main.tscn`、`scripts/{main,connection,protobuf,scene_protocol,scene_view}.gd`、`tests/{protocol_test,smoke_test}.gd`：客户端与验证 |
| 6 | `examples/demo/internal/app/scene_process_test.go`、`scripts/test-scene.sh`、`docs/共享场景与Godot客户端指南.md`、`docs/共享场景验收记录.md`；根/demo README、Makefile 和 `.env.example`：真实验收与启动说明 |

生成器产生的注册文件、消息文件和缺失 handler 骨架按生成结果保留；不手写它们。以下路径除特别说明外相对于项目根。

## 任务 1：可信身份与协议契约

**接口：**公共 `player.RequestIdentity` 包含 `Key ownership.Key`、`Owner ownership.Token`、`SessionID uint64`、`Generation uint64`；`player.IdentityFromContext(context.Context) (RequestIdentity, bool)` 只返回值拷贝，设置函数不导出。在客户端命令会话校验后、PrepareContext 前注入，内部命令不能伪装成客户端请求。

客户端协议使用 `SceneEnter/Move/Heartbeat/Leave/Snapshot` Request/Response，预留命令号 `1009001` 至 `1009005`（先检查未被占用），推送号 `5002`。公共业务消息 `SceneSnapshot` 包含启动标识、区服、场景、版本、地图参数和玩家位置；`SceneSnapshotPush` 另包含接收者成员凭据。成员凭据用 string，客户端不能自行构造有效值。

Enter 使用 `uint64 enter_sequence` 区分同一会话的多次入场；其余成员命令携带 `string membership`，Move 再含 `uint64 input_sequence` 和 `sint32 direction_x/direction_y`。所有请求标记 N、`@stateless`，玩家 actor 不保存场景状态。

内部 proto 包名 `game.scene.v1`，Go 路径 `example.local/demo/gen/scene/v1;scenev1`。定义 `SceneService` 的 `Enter`、`Move`、`Heartbeat`、`Leave`、`Snapshot`、`Health` unary RPC。共享 `Identity` 包含玩家键、node_id、epoch、generation；身份只由 demo 填写。Snapshot 可由 demo 按 realm_id 获取，不创建成员。响应有显式非零成功状态，空默认响应不能被误判成功。

- [x] 添加 `TestRequestIdentityUsesAuthenticatedSession`：handler 读到认证玩家和实际 owner，伪造 body 不改变身份；`TestRequestIdentityAbsentForInternalCommand`：内部执行无客户端身份；`TestRequestIdentityRetainsCancellation`：派生上下文不丢失取消。
- [x] 运行 `go test ./player -run TestRequestIdentity`，先确认缺少新 API 导致失败。
- [x] 实现可信上下文；检查命令号；编写中文注释的源 proto。共享客户端消息由内部 proto 导入，避免维护两份位置结构。
- [x] 扩展 `generate-internal-protocol` 生成 scene gRPC，保留 social 生成；同步 `scripts/check-protocol.py` 的再生成比对。运行 `make generate-protocol generate-internal-protocol`。
- [x] 运行 `go test ./player` 和 `make check-generated`。生成的 handler 在本阶段可保持生成器默认未实现语义，不能伪装业务成功。交 Sol 审查接口、取消和生成证据。

## 任务 2：纯内存场景运行时

**消费：**任务 1 的内部/客户端消息。

**产出：**`scene.Options` 固定默认规则并暴露容量参数；`NewWorld(Options) (*World, error)`；`World.Enter(*scenev1.EnterRequest, time.Time) (*scenev1.EnterResponse, error)`、Move/Heartbeat/Leave 同形签名；`World.Snapshot(uint32) (*gamev1.SceneSnapshot, error)`；`World.Tick(time.Time)`。所有方法可并发调用；锁内不做外部 I/O。测试使用显式时间，生产 ticker 调用 Tick。

- [x] 添加 `TestWorldSharedSceneAndRealmIsolation`、`TestWorldMovementAndBounds`：两人同区服互见、异区服隔离；一秒直线位移为 180，斜线总长度也是 180，位置保持在边界内。
- [x] 添加 `TestWorldInputExpiryAndMemberExpiry`：500 ms 后停止、5 秒后移除；`TestWorldTickCapsElapsedTime`：一次 Tick 最多积分 100 ms，长暂停不瞬移。
- [x] 添加 `TestWorldMembershipFencing`：高 epoch 替换低 epoch；同 epoch 才比较 generation；旧 Enter/Move/Heartbeat/Leave 均不影响新成员。
- [x] 添加 `TestWorldEnterRetryAndLeaveTombstone`：同序号重试得到相同凭据和位置；Leave 后同序号 Enter 拒绝；更高序号可再次进入。乱序输入不倒退方向，重复 Leave 无副作用。
- [x] 添加 `TestWorldCapacityAndRecordLimit`：第 33 人、第 17 个非空区服拒绝；防重放记录默认上限 10000，满时只拒绝新身份，不驱逐旧屏障；随机启动标识与成员凭据不重复。
- [x] 运行 `go -C examples/demo test ./internal/scene -run TestWorld` 确认失败，再实现上述方法。世界实例创建时生成启动标识，Tick 更新位置并推进版本，Snapshot 返回深拷贝。
- [x] 运行 `go -C examples/demo test -race ./internal/scene`，应全部通过；交 Sol 检查并发、容量、防重放和浮点容差。

## 任务 3：可独立运行的场景 RPC 服务

**消费：**World 及生成的 SceneService。

**产出：**`scenerpc.NewServer(world *scene.World, opts ServerOptions) (*grpc.Server, error)`，`ServerOptions` 包含 Key、Timeout、MaxInFlight、MaxBytes；`scenerpc.NewClient(opts ClientOptions) (*Client, error)`、`Client.Close() error`，Client 暴露与生成客户端相同的 unary 方法。连接共享，不为每次调用建连接。

配置：demo 设置 `GAME_SCENE_ADDR` 才启用，默认关闭；`GAME_SCENE_RPC_KEY` 至少 32 字节且不同于签票密钥；独立服务默认 `127.0.0.1:9020`。默认 RPC 超时 1 秒、消息上限 256 KiB、并发 64。独立服务启动只需自己的回环地址、密钥与场景参数，不连接 PostgreSQL/etcd。

- [x] 添加 `TestSceneRPCRejectsUnauthorized`、`TestSceneConfigRejectsNonLoopbackAndIncomplete`：无密钥/错误密钥、非回环、零容量、缺少 demo 的数据库/推送依赖均拒绝；场景未启用时旧配置可用。
- [x] 添加 `TestSceneRPCDeadlineAndLimits`：并发满拒绝、超大包拒绝、无 deadline 的请求也有服务端上限；取消能结束等待且不泄漏资源。
- [x] 添加 `TestSceneRPCEnterRetryAfterLostReply`、`TestSceneRPCShutdown`：模拟响应丢失后复用入场序号；GracefulStop 超时强停后实际退出，无后台 ticker 遗留。
- [x] 先运行对应测试确认失败，再实现 metadata Bearer 认证、输入校验、状态到错误映射、20 Hz ticker 和信号处理；禁用策略性自动重试/hedging。
- [x] `Makefile` 的 build/clean 增加 `bin/scene-server`。运行 `go -C examples/demo test -race ./internal/scene/... ./internal/platform/config` 和 `go -C examples/demo build ./cmd/scene-server`，交 Sol 审查。

## 任务 4：demo 接入、订阅与快照推送

**消费：**任务 1 身份上下文、任务 3 RPC Client、既有 `App.Send`。

**产出：**业务 `scene.Gateway` 接口包含 `Enter/Move/Heartbeat/Leave/Snapshot(ctx context.Context, id player.RequestIdentity, req *gamev1.SceneXXXRequest) (*gamev1.SceneXXXResponse, error)`；`scene.WithGateway(context.Context, Gateway) context.Context` 注入依赖。`app.sceneRuntime` 实现 Gateway，拥有 RPC 客户端、订阅表、取消函数和 WaitGroup。

- [x] 添加 `TestSceneHandlerUsesTrustedIdentity`：body 不可指定别人的身份，未入场不能移动；身份缺失、未启用、场景不可用不返回假成功。
- [x] 添加 `TestSceneSubscriptionCleanupIsConditional`：旧 Leave、旧超时结果只清理完全匹配的 epoch/generation/membership；推送带接收者凭据。
- [x] 添加 `TestSceneSnapshotsAreCoalesced`：慢 RPC/慢推送时工作量有界，同区服每轮只读取一次；成员被移除后清订阅，不能无限后台续租。
- [x] 添加 `TestSceneRestartInvalidatesSubscriptions`、`TestSceneAppLifecycle`：启动标识变化清旧订阅；启动失败回滚、Shutdown-before-Start、重复 Shutdown、断连最终清理均无泄漏。
- [x] 运行 `go -C examples/demo test ./internal/app ./internal/game/scene -run TestScene` 确认失败，再实现 handler 和装配。Compose PrepareContext 保留 tables/debug；不要在持有玩家归属锁时调用 App.Send 或从 scene RPC 回查数据库。
- [x] 注册 5002 推送再冻结 registry，demo 每 100 ms 获取最新快照，通过有界工作发送；健康检查包含场景 Health，统计成员/失败/背压。场景心跳只由有效客户端请求触发。
- [x] 运行 `go -C examples/demo test -race ./internal/app ./internal/game/scene ./internal/player`；原有通知、生命周期、登录测试一并回归。交 Sol 检查锁顺序与失败语义。

## 任务 5：Godot 客户端与跨语言协议验证

**消费：**任务 1 proto、现有 wire 帧格式和签票工具；先读取 `wire/` 与 `internal/clientwire`，不要假设帧头字节序。

**产出：**`SceneConnection.connect_to_demo(host: String, port: int, ticket: String)`、`request(command: int, body: PackedByteArray) -> int`、`disconnect_from_demo()`，signals 为 `response_received(envelope: Dictionary)`、`push_received(envelope: Dictionary)`、`connection_failed(message: String)`。`SceneProtocol` 提供各请求编码与响应/推送解码；`SceneView.apply_snapshot(snapshot: Dictionary)` 绘制插值结果。

- [x] 编写 Godot 协议测试：Go 生成输入/期望 fixture，Godot 解码再编码，Go 校验。覆盖 uint64 最大值和大于 2^53 的 ID（超出有符号范围用十进制字符串保存）、sint32 -1、未知字段、多帧/半包、超长帧、坏 varint、默认字段。用独立 headless 脚本返回非零退出码表达失败。
- [x] 运行 `/Applications/Godot.app/Contents/MacOS/Godot --headless --path examples/demo/clients/godot --script tests/protocol_test.gd` 确认未实现失败，再实现最小编解码器和单读循环。长度/容器数量/递归深度均限制，拒绝 malformed 数据。
- [x] 实现登录界面、票据输入、连接状态和进出场景；只支持回环地址。票据不存配置、不打印；登录成功且协商推送后才能入场。
- [x] 实现网格、角色、ID 标签和当前玩家突出显示。发送方向最多 20 Hz、心跳 1 Hz；失焦/松键发停止；不使用本地坐标写回服务器。
- [x] 添加 headless 状态测试：旧启动标识/旧成员/旧版本推送忽略，重启后可重新入场；断线取消在途请求，重连重置 request_id 和成员状态；入场前推送不能创建角色。
- [x] 运行 `godot --headless --path examples/demo/clients/godot --editor --quit`（godot 使用本机绝对路径），协议与状态脚本全部通过；交 Sol 检查跨语言字节证据和 UI 状态。

## 任务 6：真实多进程验收、文档与最终审查

**消费：**前五项的二进制、客户端和测试设施。

**产出：**`make test-scene` 严格验收入口与中文指南。测试入口要求 `GAME_TEST_DATABASE_URL`、`GAME_TEST_ETCD_ENDPOINTS`，缺失直接失败；不得用 Skip 代替通过。Godot 路径通过 `GODOT` 指定，文档给出本机值。

- [ ] 编写 `TestSceneTwoDemoProcesses`：隔离 schema/namespace，构建并启动一个 scene-server、两个 demo 子进程；随机回环端口；两个 Go 协议客户端登录不同 demo 后看到同一成员集合，移动后坐标一致，Leave/断连后角色消失。
- [ ] 添加接管和故障步骤：同玩家跨 demo 登录，旧输入/清理不能影响新成员；杀掉一个 demo 后超时清理；重启场景生成不同启动标识，重新入场后可移动。夹具失败时也清理子进程和自建测试资源。
- [ ] 执行 `make test-scene`，记录真实结果。受环境限制时先解决可解决问题，保留准确失败原因，不更改验收阈值。
- [ ] 运行 `make check build`；工具缺失时按固定版本准备。已经通过且实现未变的昂贵检查无需重复；失败修复后重跑受影响检查。
- [ ] 启动两个真实 Godot 客户端，分别连接两个 demo，实际验证互见、移动、失焦停止、离场与断线提示；保存截图与日志摘要，票据/密钥不得出现在截图或输出中。headless 成功不等于 UI 验收完成。
- [ ] 完成 `docs/共享场景与Godot客户端指南.md`：依赖准备、端口表、签票、三服务启动、两个客户端启动、预期现象、故障排查和关闭步骤。同步根/demo README、配置模板；不修改私有配置。
- [ ] 填写 `docs/共享场景验收记录.md`：命令、退出码、测试范围、环境依赖、截图路径、未完成项。Sol 独立核对规格、代码和证据，问题交回原 Luna 修复并复审；最终主会话汇总交付。

## 执行顺序与审查门槛

顺序为 1 → 2 → 3 → 4 → 5 → 6，各任务共享协议和生命周期约束，按顺序实施避免并发修改接口。执行方式沿用用户 AGENTS.md：Luna 编码，Sol 审查；不再要求用户选择模型或执行模式。每个任务通过审查后继续下一项，最终有整体验收。

每次交付保存测试输出摘要并更新复选框。发现改变已确认功能范围的设计问题时由主会话处理；常规实现选择和审查修复自行推进，不重复请求授权。

本计划已完成规格覆盖、接口命名与五类边界条件的自查。下一步是用户审阅本计划；确认后开始任务 1。
