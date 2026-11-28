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

