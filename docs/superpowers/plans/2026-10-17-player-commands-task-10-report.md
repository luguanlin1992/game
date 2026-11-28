# 玩家内部命令任务 10 检查点

日期：2026-10-18（Asia/Shanghai）

## 实施

- 新增 make test-commands 和 scripts/test-player-commands.sh。脚本强制要求 GAME_TEST_DATABASE_URL、GAME_TEST_ETCD_ENDPOINTS、GAME_TEST_REDIS_URL 非空并校验 URL 格式；连接地址由调用者传入。测试夹具自行创建随机 PostgreSQL schema 和 Redis namespace，不执行 FLUSHDB。
- 补充真实 Redis Worker 故障测试：消费者执行前退出后重领；Injected ErrUnavailable 模拟存储故障时队列保留 pending，恢复后处理；Applied 后丢失应答时用原操作 ID 重试且效果只发生一次；DLQ 满时源消息保留。
- 扩展真实双节点 Demo 场景：断线测试等待目标服务确认 Online 降为 Offline 后再提交；新玩家命令在队列确认后检查 PostgreSQL 仍未保存，随后强制由另一个 owner 节点登录并观察持久副本值。
- 补充专用 Redis 重启故障验证：只重启 game-playercmd-test-20261017，确认 AOF everysec 恢复 pending 并允许新 consumer 通过 XAUTOCLAIM 领回。按随机 key 精确清理。
- 新增测试内容量 harness，pgx QueryTracer 只在 _test.go 中统计数据库调用；直接复用现有 Player、Coordinator、Writeback、Queue、Worker、Router，不加生产测试 hook。四种固定种子场景为热在线、冷离线、热点单玩家和均匀玩家。
- 关闭四个先前延后 minor：TCP 丢回复代理记录脚本调用数；`notification/rpc/shared_server_test.go` 的 headers-only 半包测试使用 50ms 服务端读取预算、1s 客户端 deadline，并断言实际耗时在 25–500ms 内，以证明服务端先结束（定向 race 通过）；未启动 worker stub 的 Drain 即时完成；task9 断线后等待服务端生命周期屏障。另有 playercmd 完整正文 handler deadline 测试，不作为半包读取证据。
- 新增玩家内部命令开发指南和任务10实测结果，更新 README 导航与 Makefile。

## 验证

此前运行且退出码为 0：

    GOCACHE=/private/tmp/game-playercmd-go-cache make check build PROTOC=/private/tmp/game-protoc-35/bin/protoc
    make test-commands

`make check build` 当时未注入集成连接变量，因此可选外部集成 fixtures 按项目约定跳过；GUI 链接构建仅出现原有重复 `-lobjc` warning。之后主会话在注入三个真实测试依赖后重跑完整检查，storage/postgres 中两个旧版 schema migration fixture 因未清理迁移 006 新增的 `player_social` 而失败。根因确认后，只在 `components_test.go` 与 `entities_test.go` 的旧 schema fixture 中增加 `DROP TABLE player_social`，未改生产迁移。随后使用真实 PostgreSQL 执行整个 storage/postgres 包的 race 集成测试，退出码 0（5.111s）；覆盖 forward migration 保留 assets、legacy Profile 保留与拒绝路径。带三个真实环境变量的整套 `make check build` 尚未在该 fixture 修复后重跑；`make test-commands` 本轮也未重跑。

`make test-commands` 此前通过核心包 race、真实 PostgreSQL 归属测试、真实 Redis 队列集成、真实 etcd+Redis+PostgreSQL 双节点社交场景及四类容量采样。详细故障覆盖和实测数据见结果文档。

测试 URL 由 Python 读取 examples/demo/.env 的 GAME_DATABASE_URL 并仅注入子进程；Redis 固定使用该任务独享的 redis://127.0.0.1:16379/0，etcd 为 http://127.0.0.1:2379。没有打印 URL 或密钥，没有执行全库清理。当前目录没有 Git，未初始化；未更新任务进度账本的状态，供主会话审阅后验收。

## 限制

- 真实 PostgreSQL 服务未被停止；积压测试通过队列 Worker 的暂时存储故障注入 ErrUnavailable 验证重试边界。
- Applied RPC 回复丢失由真实 Redis Worker 和测试 executor 模拟“已生效后返回 ResultUnknown”，没有在两节点应用 gRPC 链路插入丢包代理。
- ACK 后未保存使用真实跨节点 owner 接管验证允许回档，没有强杀整个应用进程；测试不要求每次该窗口都实际丢失。
- 容量样本每种场景 120 条，仅用于记录指定本机与配置下的观察结果，不代表容量上限或生产 SLA。指标口径和去重/worker 指标缺口见实测结果文档。

## 最终复验补记（2026-10-18）

归属清理、激活准入及旧版迁移夹具修复后，主会话已同时注入三项真实依赖环境，重新执行 `make check build PROTOC=/private/tmp/game-protoc-35/bin/protoc` 和 `make test-commands`，退出码均为 0。完整检查包含真实 PostgreSQL 迁移测试和三个模块的 race 检查；专项包含真实 Redis、owner、双节点点赞及容量采样。上文“尚未重跑”仅描述修复检查点当时状态，此最终补记为准。最终独立审查无未关闭 P1/P2，详见 [最终审查](2026-10-17-player-commands-final-review.md)。
