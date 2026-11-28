# 玩家内部命令任务 10 验收与容量实测

日期：2026-10-18（Asia/Shanghai）

## 测试结果

| 项目 | 结果 | 证据与范围 |
|---|---|---|
| `make check build PROTOC=/private/tmp/game-protoc-35/bin/protoc` | 此前无集成变量的运行通过；真实依赖复验先失败，fixture 修复后的整套命令尚未重跑 | 无集成变量时根、Demo、minimal 测试/race、三个 module vet、生成一致性检查和构建通过，GUI 有原有重复 `-lobjc` warning。随后带三个真实测试依赖的完整检查发现两个 migration fixture 遗漏清理 `player_social`，见下文；修复后整个 `storage/postgres` race 集成包已在真实 PG 下通过。 |
| `make test-commands` | 此前运行通过，退出码 0；本次 fixture 修复后未重跑 | 使用显式三个 `GAME_TEST_*` 环境变量；核心命令/Redis/RPC/玩家包 race，真实 PostgreSQL 归属测试及真实双节点 Redis/PostgreSQL/etcd 社交场景，容量 harness 均执行。该目标未把缺环境的集成测试 Skip 当作通过。 |
| Redis 专用容器重启恢复 | 通过 | 只重启 `game-playercmd-test-20261017`。AOF `everysec` 生效；随机 Stream 中的 pending 在容器重启后仍存在，并由新 consumer `XAUTOCLAIM` 领回。最后仅删除该随机 Stream key。 |

无集成变量的 `make check build` 中，可选外部集成 fixtures 按项目约定跳过；真实集成验收由 `make test-commands` 单独运行。之后带真实依赖的完整检查揭示了 migration fixture 问题：`TestForwardMigrationPreservesExistingAssets` 与 `TestLegacyProfileMigrationAndValidation/preserve` 都从已应用全部迁移的 fixture 回退 schema 版本，但漏删版本 006 创建的 `player_social`，重放迁移时出现 `relation "player_social" already exists`。修复仅在这两个测试 fixture 中增加精确 `DROP TABLE player_social`；未放宽或修改生产迁移。修复后实际运行 `go -C examples/demo test -race -count=1 ./internal/storage/postgres`，真实 PostgreSQL 下通过（5.111s）。修复后的整套带依赖 `make check build` 与 `make test-commands` 尚未重跑。测试数据库 URL 由 Python 解析 `examples/demo/.env` 的 `GAME_DATABASE_URL` 并仅传给子进程；没有输出或 source 密钥。

## 故障覆盖

| 故障 | 验证方式与结果 | 限制 |
|---|---|---|
| 消费者领取后、执行前退出 | 真实 Redis Stream：旧 consumer 只领取不确认，等待 lease 超时，新 consumer 重领到相同 entry、操作 ID，attempt 增加。通过。 | 进程退出以不执行确认操作的测试构造模拟，未杀死完整游戏进程。 |
| Applied 后响应丢失 | 真实 Redis Worker + 故障 executor：第一次模拟业务已产生效果但返回 `ErrResultUnknown`，原操作 ID 重试后 ACK，效果计数仍为 1。通过。RPC 层的已处理回复丢失分类也由现有 RPC 测试覆盖。 | 目标效果用去重 executor 构造；不是在两节点 TCP 链路上丢弃应用 RPC 响应。 |
| ACK 后、批量保存前状态丢失 | 两节点真实用例先等 Redis work/pending 归零，再确认玩家 55 的 PostgreSQL 值仍为 0；另一个节点登录强制接管后读取 0。通过，说明 ACK/Applied 不谎称持久化。 | 通过真实 owner 接管展示允许回档，没有强杀完整进程；没有保证每次此时点一定丢失。 |
| 登录强制接管 | 上述两个真实 App 节点使用共享 PostgreSQL owner 和 etcd；测试确保接管节点与当前 owner 不同，持久化前的工作副本被回档。通过。 |
| Redis 重启 | 仅重启本任务专用 Podman 容器；AOF 中 Stream、consumer group 与 pending 保留，重启后可重领。通过。 | 验证单容器重启，不代表主机断电、磁盘损坏或副本故障转移保证。 |
| 数据库故障造成积压 | Worker 故障注入 `ErrUnavailable`，真实 Redis 队列保持 `queued=1/pending=1/failed=0`；解除故障后重试并清空。通过。 | 这是数据库依赖错误分类注入，没有停止共享 PostgreSQL 服务。 |
| DLQ 满 | 真实 Redis、DLQ 容量 1：第二条失败命令返回 Busy，源 Stream entry 保留，已有 DLQ 不被覆盖。通过。 |
| Redis 写回复丢失不透明重放 | 真实 Redis TCP 代理丢弃 Lua 成功回复，Submit 返回 ResultUnknown；代理统计确认 EVAL/EVALSHA 只调用一次，Stream 仅一条。通过。 |

同时收尾四项审查 minor：`notification/rpc/shared_server_test.go` 的 headers-only 半包测试将共享 tap 的服务端读取预算设为 50ms、客户端 deadline 设为 1s，并断言实际耗时在 25–500ms 内；定向 race 通过，证明这条半包请求由服务端预算先终止。playercmd 完整正文 handler 的 timeout 测试是另一项覆盖，不代替此证据。未启动的 timeout worker stub 的 Drain 立即返回；真实断线用例等待目标服务生命周期状态从 Online 转 Offline 后才提交；上表 Redis TCP 代理记录脚本调用次数，证明无透明重放。

## 容量实测

测试 harness 使用 `pgxpool.NewWithConfig` 注入仅存在于测试文件的 `pgx.QueryTracer`；所有场景使用真实 Demo `Player`、PostgreSQL `Coordinator`/`Writeback`、Redis `Queue`/`Worker` 和单节点 `Router`。测试 Directory 固定返回无 route，因此所有命令均通过 PostgreSQL owner fallback 定位；未测真实 etcd 路由命中，热在线 7 次 DB 调用/命令不能视为默认生产成本。没有新增生产测试开关或 hook。机器为 macOS 26.5.2、Darwin arm64、Go 1.27.1、8 个逻辑 CPU。依赖为 PostgreSQL 17、etcd 3.6.15、Redis 8.10.2；Redis 为 AOF `everysec`、`noeviction`。每个场景固定 120 个命令，worker 并发 4；均使用随机 PostgreSQL schema 和 Redis namespace。

`Accepted` 是调用 `Queue.Submit` 到 Redis 返回接纳的延迟；它不是客户端 TCP handler 的端到端延迟。`Applied` 从 Submit 前记录时间，到真实 Worker 的 Router/目标 actor 成功返回；包含命令排队等待，但不等待 PostgreSQL 批量保存。吞吐以 120 条从首次 Submit 到全部 Applied 且队列/pending 清空的总时长计算。积压排空是最后一次 Submit 到 queue/pending 均归零的时长。DB 调用数由 pgx tracer 统计，排除了 schema 迁移、玩家预置和热在线登录/预热；包含路由归属查询、离线激活、Store 加载和命令相关 SQL。每条命令值是合计调用数除以 120。

| 场景（seed 20261017） | 目标负载 | Accepted P50 / P95 / P99 | Applied P50 / P95 / P99 | 吞吐 | 最后 Submit 后排空 | DB 调用 / 每命令 |
|---|---|---|---|---:|---:|---:|
| 热在线 | 一个玩家已登录，并预热 Social 实体；120 条发往同一在线目标 | 207 / 541 / 613 µs | 71.40 / 126.61 / 132.26 ms | 716.6 条/秒 | 136.79 ms | 840 / 7.00 |
| 冷离线 | 120 个不同、已存在且无 actor 的玩家，各首次离线激活一次 | 147 / 399 / 488 µs | 141.09 / 241.53 / 247.64 ms | 432.3 条/秒 | 252.90 ms | 2880 / 24.00 |
| 热点 | 一个离线玩家首次激活后，120 条集中到同一 actor | 191 / 310 / 518 µs | 68.49 / 149.24 / 154.17 ms | 641.8 条/秒 | 161.85 ms | 857 / 7.14 |
| 均匀 | 固定随机种子，从 120 个已存在离线玩家中均匀随机选目标 | 138 / 345 / 466 µs | 141.63 / 230.32 / 234.77 ms | 449.7 条/秒 | 243.87 ms | 2234 / 18.62 |

这些小样本用于描述该机器和配置下的工作量，不代表负载极限、生产容量或与不同持久化等级的方案比较。测量没有覆盖多节点扩展、长时间稳定性、租约续期竞争、真实 PostgreSQL 断连恢复，也没有测量 ACK 后 Save 的端到端延迟。`GAME_COMMAND_BATCH_SIZE=16` 当前不会导致 worker 预取 16 条；队列每个 worker 每次请求 1 条。

## 可观测性和边界

`queued` 包含待读和 pending；Redis Queue 的 accepted/result_unknown/busy 计数只来自当前进程。当前没有去重命中及 Worker/RPC 错误计数，也没有按 operation ID 查询的结构化 worker 日志。`oldest_pending_ms` 表示最老 pending entry 从 Redis 创建到现在的年龄。运行指南中的 DLQ 查看方式使用 `XRANGE` 只读检查 `reason` 与 `payload` 字段。

该方案仍允许最后一次玩家保存后的状态和去重记录回档。Redis AOF `everysec` 同样可能丢失最近尚未刷盘的数据；没有严格 exactly-once、固定丢失窗口、全局消费顺序或公平性承诺。本期仅支持 standalone Redis；Demo URL 装配不自动发现 Sentinel，Cluster 不支持。Redis 状态和业务数据的持久性边界应与具体互动业务的容错要求一起评估。

## 最终复验补记（2026-10-18）

归属清理、激活准入及旧版迁移夹具修复后，主会话已同时注入三项真实依赖环境，重新执行 `make check build PROTOC=/private/tmp/game-protoc-35/bin/protoc` 和 `make test-commands`，退出码均为 0。完整检查包含真实 PostgreSQL 迁移测试和三个模块的 race 检查；专项包含真实 Redis、owner、双节点点赞及容量采样。上文“尚未重跑”仅描述修复检查点当时状态，此最终补记为准。最终独立审查无未关闭 P1/P2，详见 [最终审查](2026-10-17-player-commands-final-review.md)。
