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

