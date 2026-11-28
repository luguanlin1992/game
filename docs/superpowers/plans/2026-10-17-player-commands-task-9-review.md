# 玩家内部命令任务 9 独立审查

日期：2026-10-18

## 结论

**限定复审通过，原跨任务 P1 已关闭。** 任务 9 的模型、协议、业务装配、CLI 与联合集成测试主体符合计划。Social 首次按需读取真实实体暴露的内部 handler 错误分类问题，已由 Luna 修复并通过独立定向 race 复验；本次未发现修复引入的新产品问题。任务 10 尚未实施，本次不将其性能、进程故障及部署文档交付算作任务 9 缺陷。

本次对照任务 9 brief、report、progress 与已确认设计作只读源码审查；使用 `/private/tmp/game-playercmd-task9-before` 核对 Makefile、协议检查脚本、模型和客户端 proto 的增量，其余按报告文件清单检查。未初始化 Git，未修改实现或生成文件。阅读了已有固定 protoc 生成一致性、Demo/minimal 构建和真实 PostgreSQL/Redis/etcd 双节点通过证据，未重复整套测试。

## 已关闭的修复

### P1（已关闭）：handler 内部的暂时数据库故障被转换成永久业务拒绝

相关位置：`examples/demo/internal/game/social/handler.go` 的 `entity.Get[models.Social]`，`examples/demo/internal/storage/postgres/cache.go` 的 `cacheBackend.Load`，`player/commands.go` 的 `executeInternalActor`，以及 `playercmd/worker.go` 的 `permanentError`。

Social 按需加载实体时原样返回加载错误。实体尚未进入缓存时，`cacheBackend.Load` 会开启事务、检查版本与 owner，并查询实体；因此先前 Touch、Store 基础加载和操作记录查询成功，并不保证这里不会出现临时数据库故障。审查时 `executeInternalActor` 将 `prepared.Run` 返回的任意错误包装成 `internalBusinessError`，随后转换为 `ErrBusinessRejected`，丢失原始分类。本节点 worker 会立即按永久错误 Fail；跨节点则先映射成 RPC `BUSINESS_REJECTED`，仍立即归档。因此已 Accepted 的正常点赞可能因一次临时实体读错误被永久移出工作队列，与数据库故障应退避重试的设计冲突。

修复要求：只有显式业务拒绝可进入该永久业务拒绝分类；未知 handler 错误、实体读故障及基础设施错误须保留可重试语义。Social 溢出仍应显式拒绝且不发布副本，其他既有永久错误（如非法请求和操作冲突）保留其原分类。

复审结果：`executeInternalActor` 已删除无条件包装，handler 错误原样交回 Store，只有显式包装 `ErrBusinessRejected` 才转换为稳定业务拒绝。Social 的 `entity.Get` 错误继续原样返回；缺少可信来源、缺少实体会话及负值/溢出则显式标记拒绝。Registry 和 sentinel 的中文契约同步更新。原 Store 在 run 返回错误时不发布工作副本或登记成功操作，保持原 ID 可重试的前提；成功操作的既有去重路径未改动。

新增回归分别验证 Social backend 的临时错误原样返回、经过内部 actor 后仍保留同一错误且不误带业务拒绝、显式 handler 拒绝仍被识别、溢出仍保持 MaxInt64。worker 测试验证显式拒绝调用 Fail 而非 Complete，已有临时失败退避测试继续通过。跨节点分类按未修改的 `statusForError`/`errorForStatus` 核对：未知错误变为 UNAVAILABLE，context 超时变为 RESULT_UNKNOWN，均不会进入 worker 的永久分支；明确业务拒绝仍为 BUSINESS_REJECTED。本次没有另建真实数据库读故障注入场景，分类结论来自上述分层测试及源码调用链核对。

## 已确认符合的主要边界

- `Social.Likes int64`、生成注册、schema lock 与 `006_entities.sql` 一致。快照中原有 Profile 和客户端协议没有被覆盖，新增点赞编号为 `1008001/1008002`，保留 `1006001/1006002`。
- `SocialLike` 只验证参数并 `DeferSubmit`，使用 `@stateless` 生成 `Transient/RetainsState=false` 路由。handler 构造的 `Accepted=true` 是候选响应：`Service.Handle` 在 actor 释放后调用真实 Sender，失败则丢弃候选 body 并返回对应错误，成功后才向客户端交出成功响应。直接 handler 单测仅证明收集，真正提交时序由框架的阻塞 Sender 与失败测试补足。
- 内部 `LikeReceived` 载荷为空、编号 `0x70000001`，来源从 `playercmd.Source(ctx)` 获取；来源与目标由内部执行边界可信注入。业务不接受客户端自报来源，也不发起内部链式提交。
- 加一前检查负值和 `math.MaxInt64`，不会发生 int64 回绕；`entity.Get` 操作请求工作副本，业务或保存失败不会发布 next。查询走 `RegisterRead`，读取 Store 当前实体工作状态。
- Registry 在 `player.New` 前登记 Social，在 attach 阶段冻结。`api/internal` 不在客户端 `proto_root=api/client/v1` 内，生成目标为 `gen/command/v1`；客户端自动注册文件只含 SocialLike/SocialGet，不含 LikeReceived。
- Makefile 增加独立内部协议生成目标并接入 `generate`；`check-protocol.py` 在临时目录重新生成并逐字节比对内部产物，继续保留 framework、Demo 和 minimal 检查。内部产物没有通过手工编辑维护。
- CLI 要求显式 `-like-operation-id`，提示重试保持不变，检查区服 uint32 边界，支持点赞和查询；打印命令响应，不打印登录请求或票据。
- 操作 ID 的存储身份包含来源、目标、命令及原始 ID；同原始 ID 发往不同目标产生不同存储键，符合已记录裁定。对同目标异载荷，未知 protobuf 字段仍保留于摘要，能触发冲突隔离。

## 联合集成测试的证明力度与隔离

- 测试启动两个真实 App，停止并排空 B 的命令 worker 后才产生消息。22 号玩家登录 B，而任务仅能由 A 消费；计数增长因此需要 A 的 Router 经内部 RPC 进入 B 的 actor，不能由 B 自消费掩盖远端路径。
- 同节点不同玩家、A=B、重复原操作 ID、断开连接后的追加点赞、从未登录的 33 号玩家离线激活和重新登录查询均有最终计数断言。重复请求后先等待工作 Stream 和 pending 均为零，避免“尚未消费就看到旧计数”的假阳性。
- 同目标异载荷冲突和溢出分别先记录失败 Stream 基线，再等待其增长，随后读取目标计数。前一步正常命令均已完成；失败归档与源消息移除由队列原子脚本完成，因此最终计数断言位于相关失败处理之后。
- PostgreSQL 使用测试自身创建的 `like_test_<UnixNano>` schema，并以转义 Identifier 创建/删除，连接 `search_path` 指向该 schema。Redis 与 etcd namespace 从同一专用 schema 名派生；Redis 只 DEL 本测试三个精确 key，未使用 FLUSHDB、通配清理或生产 namespace。App 清理先于 Redis key 清理及 schema 删除，etcd 目录只撤销自身 lease。
- 小范围证明限制：断线段在客户端 `Close` 后立即提交，没有等待服务端完成 Detach，也没有断言前后 owner/actor 身份完全不变。因此该段单独能证明连接关闭后最终计数保留，不能单独证明消息一定在“服务端已观察断线”的状态执行。任务 5 已有显式 Detach 的 `TestDisconnectedDirtyStateReused` 补充覆盖；可在最终测试整理时增加断线屏障以强化联合场景，不作为新的产品阻塞项。
- namespace 后缀使用时间纳秒而非加密随机数；测试仅清理自身成功创建的精确 schema/key，未发现会扩大清理范围的路径。

## 独立定向验证

以下实际运行通过：

```text
GOCACHE=/private/tmp/game-playercmd-go-cache go -C examples/demo test -count=1 ./internal/game/social ./internal/game -run 'TestLike|TestGeneratedRouteModes'
GOCACHE=/private/tmp/game-playercmd-go-cache go test -count=1 ./player -run 'TestSubmitAfterActorReleased|TestAcceptedRequiresEnqueue|TestSubmitClientDisconnect'
```

首次 Demo 定向运行因默认 Go cache 的沙箱权限失败，改用上述任务缓存后通过，不将环境失败算业务失败。

P1 修复后，本审查独立运行以下定向 race 验证并通过：

```text
GOCACHE=/private/tmp/game-playercmd-go-cache go test -race -count=1 ./player ./playercmd -run 'TestInternalHandler|TestWorker'
ok game.local/server/player 1.501s
ok game.local/server/playercmd 1.896s

GOCACHE=/private/tmp/game-playercmd-go-cache go -C examples/demo test -race -count=1 ./internal/game/social -run 'TestLike'
ok example.local/demo/internal/game/social 1.315s
```

同时阅读 [错误分类修复检查点](2026-10-17-player-commands-error-fix-report.md) 中完整 core 与 Demo 业务 race 的通过证据。未在本次审查重新启动真实数据库联合场景；原 task-9-report 的真实双节点验证早于本次修复，不能表述成修复后已重跑真实集成。完整 app/真实双节点的最终有权限环境复验仍随任务 10 进行，不影响本次范围内已修复分类问题的限定结论。
