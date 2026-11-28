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


## 执行前接口补充

任务1已完成：WithSource与Scope分离，InternalCommandMin=0x70000000、Max=0x7fffffff；Registry.Prepare返回Write/RetainsState=false，按类型规范化后生成幂等摘要。内部执行先固定配置上下文，再注入可信来源和目标身份，不让PrepareContext无意丢掉它们。

区分“目标账号不存在”和“本地actor不存在”：只有ownership.ErrPlayerNotFound才是永久NotFound；本地actor缺失不能让worker将合法命令送入永久失败队列。ExecuteInternal可在CallExisting得到ErrNotFound后，经ActivateIdle进行同runtime受控恢复并重试一次；必须核对入站预期owner，不能接受旧epoch并在新epoch执行。ActivateIdle因Occupied返回当前token/错误供Router刷新。退休占位只能背压。对预期owner过时的请求先返回StaleOwner，避免无谓激活。

存在有效本节点归属但actor缺失时，必须通过TryAcquireIdle确认，不伪造登录；存在旧代actor时，只有在Flush确定旧归属失效后才能丢弃脏缓存，不能用Evict绕过正常保存。任务2的OccupiedError包含Token且支持errors.Is。
