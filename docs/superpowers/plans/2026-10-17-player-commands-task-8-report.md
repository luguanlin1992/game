# 玩家内部命令任务 8 检查点

日期：2026-10-17

## 实施结果

- 新增 `GAME_COMMAND_*` 配置。默认关闭；禁用时不创建 Redis 客户端，也不要求 Redis URL。启用时要求数据库、完整的现有 etcd/内部 RPC 配置和合法 Redis URL，并校验正文/队列容量、重试区间、超时和 `ClaimIdle > DeliveryTimeout`。错误不回显连接 URI 或密码。
- 新增 Demo 命令 runtime，构造时连接 Redis、确认消费组后才可启动。Redis 客户端关闭自动重试并开启 context 超时，避免写入脚本透明重放或网络调用忽略调用截止时间。Redis 不可用时启动失败；运行中提交保留队列给出的明确错误，不降级到内存队列。
- 命令 runtime 将 Registry、Sender、IdleOwnership、NodeID 和 SubmissionOptions 注入原玩家服务；Router、Worker、命令 RPC Receiver 共用同一玩家服务、PostgreSQL owner、etcd Directory 与内部 gRPC listener。
- 内部 gRPC 只在命令启用时把 `PlayerCommandService.Execute` 加入共享 server 的冻结方法白名单；共享接收字节和请求时限取推送与命令预算的较大值，原 PushService 接口与认证 tap 保持不变。
- 启动顺序为内部 listener/节点目录、玩家服务及 owner 续租、命令 worker。停机先关提交与读取准入，等待真实提交和 worker 调用完成，再排空内部 RPC、核心玩家处理和保存；核心释放 owner 后才关闭 Directory、RPC 客户端、Redis 与数据库。Start 与 Shutdown-before-Start 共享单向状态，Shutdown 等待并发启动完成后再释放资源。
- `/debug/stats` 增加 Redis 队列长度、失败队列长度、pending 数、最老 pending 年龄、本进程提交计数，以及离线激活尝试和成功计数。`queued` 来自工作 Stream 的 `XLEN`，包含尚未消费和已进入 PEL 的条目；`oldest_pending_ms` 由最早 pending Stream ID 的 Redis 入队毫秒时间推算，表示入队年龄，不是 `XPENDING` idle，也不是业务 `CreatedAt`。`accepted`、`result_unknown`、`busy` 是当前进程中 Submit 已确认接纳、Submit 结果未知和队列容量拒绝的计数；结果未知不包含 worker 或 RPC 的结果，进程重启后归零。各 Redis 查询和本地计数读取不是原子快照。当前 Store 没有去重观察接口，因此明确报告 `deduplication_metric_available=false`，没有推算去重数量。
- 新增配置与 app 生命周期测试，并给 Redis Queue 增加只读统计及真实 Redis 集成测试。Demo 因直接装配 Redis 客户端，在 `examples/demo/go.mod` 增加 `go-redis/v9`；该依赖的模块图要求将 indirect `testify` 更新到 1.12.1。

## 验证

以下命令均通过，race 测试使用 `-count=1` 重新执行：

```text
GOCACHE=/private/tmp/game-playercmd-go-cache go test -count=1 -race ./internal/platform/config ./internal/app ./internal/player
```

结果：三个 Demo 包通过。配置覆盖禁用 Redis、启用前置条件、URL/预算拒绝和错误不泄密；app 覆盖 worker 部分启动失败、Redis 故障明确返回 ResultUnknown、worker 排空等待、Shutdown-before-Start，以及调用方短预算超时后仍等待 worker 真实退出、使用有效 context 完成 FlushAll、保存期间持续续租并在保存后释放归属。

```text
GAME_TEST_REDIS_URL=redis://127.0.0.1:16379/0 GOCACHE=/private/tmp/game-playercmd-go-cache go test -count=1 -race ./playercmd/redis ./playercmd ./player ./notification/rpc ./server
```

结果：五个核心包通过，包含任务专用 Redis `16379` 上的真实队列集成测试与新增 Stats 快照测试。没有连接用户 Redis `6379`，没有运行 `FLUSHDB`。

## 检查点与限制

当前目录没有 Git 仓库，按任务约定未初始化。此检查点涉及：`examples/demo/internal/platform/config/commands.go`、`commands_test.go`、`config.go`、`examples/demo/internal/app/commands.go`、`commands_lifecycle_test.go`、`app.go`、`push.go`、`examples/demo/go.mod`、`go.sum`、`playercmd/redis/queue.go`、`queue_integration_test.go` 和本报告。

没有运行完整的启用态 Demo 与真实 PostgreSQL/etcd 联合启动测试；启用配置依赖检查、真实 Redis 队列和 RPC/server 组件分别通过。去重命中数及 worker 错误分类计数尚无观测来源，需后续给对应组件加真实只读计数器后再公开。
