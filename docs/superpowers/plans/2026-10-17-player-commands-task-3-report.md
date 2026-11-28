# 任务 3：Redis 队列实施报告

## 接口与边界

- `playercmd.Queue` 扩展 `Sender`，定义有界 `Read`、pending 恢复、退避重试、完成及失败归档。
- `Entry` 保留 `ID`、原始 `Message`、`Attempt` 和 `Lease`。为完成 fencing 与坏消息归档，增加 `Consumer`、`RawPayload`、`InvalidReason`：它们由 Redis adapter 产生，调用方不能把它们当作业务身份；`RawPayload` 让解析失败的 Stream 内容仍能原样进入失败流。
- `playercmd.ValidateMessage` 只检查信封身份和 body 字节上限，不解码业务 protobuf。`Operation` 继续只对已规范化 Body 计算摘要；队列不会校验 protobuf 类型或业务含义。
- 入队不做消息签名。任务 3 的队列是内部传输边界，身份来自上游可信构造；命令白名单和业务载荷由目标端验证，RPC 认证由后续任务负责。Redis 仍须使用受控网络与部署侧访问策略。

## Redis 与依赖

- 根模块锁定 `github.com/redis/go-redis/v9 v9.23.0`。官方 [v9.23.0 release](https://github.com/redis/go-redis/releases/tag/v9.23.0) 标注为 2026-10-05 发布的稳定版；其官方 [go.mod](https://raw.githubusercontent.com/redis/go-redis/v9/v9.23.0/go.mod) 声明 Go 1.26.0，匹配项目根模块。
- `NewQueue` 只接纳 `*redis.Client` 且要求 `Options().MaxRetries == 0`；go-redis 将调用方传入的 `MaxRetries: -1` 归一化为 0。队列不修改、不关闭借用客户端。ClusterClient 被拒绝，因为 Cluster redirect 也可能重放写命令；本期不支持 Redis Cluster 客户端，即使键带同槽 hash tag。
- 集成测试只读取 `GAME_TEST_REDIS_URL`，本次指向 `redis://127.0.0.1:16379/0` 的专用容器。任务提供的镜像为 Redis 8.10.2，digest `sha256:9bd2e561aa8ab3aaf9d40021f90d845342b979250f12edac423d80137125c022`；测试不访问 6379，也只清理每个测试的 namespace key。
- Demo 模块本任务没有 Redis adapter 使用点，因此未添加其依赖；Redis 生命周期装配留给后续 Demo 任务。

## 脚本不变量

- namespace 使用 `playercmd:{namespace}:` hash tag，使工作流、失败流及元数据在 Redis Cluster 中同槽。初始化消费组从 `0` 开始，并拒绝同一工作 Stream 上的额外消费组。
- 接纳脚本先检查 `XLEN < MaxEntries`，再 XADD；不设 `MAXLEN` 或 TTL，pending 消息始终保留。容量满明确返回 `ErrBusy`；脚本执行或回复不确定时返回 `ErrResultUnknown`。
- 每个领取都递增 entry attempt 并生成与 Consumer 绑定的 lease。终结、退避脚本先核对 pending、PEL owner、attempt 和 lease；旧 lease 返回无副作用。Read 与 Recover 对同一 Consumer 的领取/Lease 登记窗口串行化，不同 Consumer 并行。新消息登记还要求 PEL delivery count 为 1，防止过时 Read 覆盖已重领代次。生产 Consumer 名应稳定并包含进程启动 ID，禁止跨进程或跨节点复用；每个队列实例的 Consumer 锁表因此受固定 worker 数约束。
- Retry 清除旧 attempt/lease 并将条目移交给 `retry-wait` Consumer；保留 `next-at`，Recover 仅在到期后返回任务。Recover 游标持久化在 namespace 元数据中。
- Complete 在同一 Lua 脚本中 XACK、XDEL 并清除该 entry 元数据。Fail 先检查失败流容量，再 XADD 原始 payload 与截断原因，随后 XACK/XDEL；失败流满时源消息和 Lease 均保留。重复终结因源 PEL 不存在而不重复归档。
- 默认上限为工作队列 100000、失败队列 10000、Body 16 KiB；Read block 1 秒、claim idle 30 秒。单测可覆盖为更小值。

## 验证

已通过真实隔离 Redis 的容量并发、完成幂等、过期 Lease、失败容量背压、未 ACK 保留、损坏信封原样归档、retry-at 到期投递，以及 Redis 执行脚本后模拟 ACK 回包丢失并返回 `ErrResultUnknown`。

执行结果：

- `GOCACHE=/private/tmp/game-playercmd-go-cache go test ./playercmd/... -count=1`：通过。
- `GAME_TEST_REDIS_URL=redis://127.0.0.1:16379/0 GOCACHE=/private/tmp/game-playercmd-go-cache go test ./playercmd/redis -run TestQueue -count=1`：通过。
- `GAME_TEST_REDIS_URL=redis://127.0.0.1:16379/0 GOCACHE=/private/tmp/game-playercmd-go-cache go test -race -count=1 ./playercmd/redis`：通过。
- 客户端策略测试确认默认重试客户端和 ClusterClient 被拒绝，关闭重试的 standalone 客户端可用。TCP 代理将 XADD 脚本真实转发给隔离 Redis，再丢弃成功响应并断开连接；队列返回 `ErrResultUnknown`，Stream 长度为 1，没有把自动重放后的容量拒绝误报为 `ErrBusy`。
- 根模块新增 Redis 依赖后，`examples/demo` 与 `examples/minimal` 已通过各自 `go mod tidy` 同步必要的 `go.mod/go.sum` 版本；`GOCACHE=/private/tmp/game-playercmd-go-cache go -C examples/demo list ./...` 和对应的 `go -C examples/minimal list ./...` 均成功，无需再 tidy。未主动升级其他直接依赖。

当前目录没有 Git 仓库；未初始化仓库或创建提交。
