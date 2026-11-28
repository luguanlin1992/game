# SDD ledger — plan: docs/superpowers/plans/2026-10-17-player-commands.md

## 执行约定

用户已批准设计与实施计划。实现模型固定 Luna/high/独立上下文；主会话审查验收。当前无 Git，原地执行，不初始化仓库。

Ruling: Git 工作区脚本依赖 git rev-parse，已运行并失败；使用本进度文档及同目录任务报告记录检查点，不删除记录 — 已批准计划明确无 Git 时原地实施 — 代价是没有提交级回滚，需依靠文件审查。

## 预检

| 任务/关联 | 产物与使用者检查 | 结论 |
| --- | --- | --- |
| 1 | 信封/Scope/Registry→3、4、5、6、7、9 | 统一从 playercmd 读取类型，不复用客户端编号 |
| 2 | IdleAcquirer→5，登录 Claim 共享 DB 行锁 | 禁止隐式建玩家、抢占有效 owner |
| 3 | Queue→6、8，Entry Lease→Retry/Complete/Fail | 旧尝试必须无副作用 |
| 4 | Scope→player result→Handle、8 Sender 注入 | 仅 actor 外提交，确认入队后回复 |
| 5 | Registry/IdleAcquirer→ExecuteInternal/ActivateIdle→6/7/8 | 共享 runtime，内部命令不伪造会话 |
| 6 | Router/Worker→7 Forwarder、8 生命周期 | fake 先行，无循环依赖 |
| 7 | Receiver→gRPC→8 server 装配 | 零值响应不是成功 |
| 8 | 各组件→可选 app 资源 | 禁用不增加依赖；关闭保持资源所有权 |
| 9 | Social→模型/协议生成→8 注册 | 1008001/2 未占用，内部产物避免 Go internal 导入限制 |
| 10 | 全组件→故障测试/容量报告 | 不将 skip 或未执行声明为通过 |
| 1/4/5 | scope 身份注入与内部处理 | 来源和目标身份分别提供；内部不得链式 DeferSubmit |
| 2/5/8 | owner 续租、激活、关闭 | 保存完成前保持续租 |
| 3/6/10 | 重领、确认、进程故障 | 明确允许回档，正常重试仍幂等 |
| 4/5/8/9 | player/service.go 共享 | 串行编码任务，后续读取最新接口 |
| 7/8/9/10 | proto/Makefile/生成检查共享 | 后续任务保留此前生成入口 |

## 进度

- Task 1: complete — 无 Git 提交；/root/command_contracts 实施，/root/review_contracts 独立审查通过，主会话复验 `go test -race ./playercmd ./dispatch` 通过。
- Task 2: complete — /root/idle_ownership 实现；真实 PostgreSQL 定向/全包/race 测试通过；/root/review_idle_resumed 独立审查通过。
- Task 3: complete — /root/redis_queue 完成，真实 Redis/race 与TCP丢回复验证通过；review_queue 修复复验批准，Demo/minimal依赖同步完成。
- Task 4: complete — /root/submissions 实现；/root/review_submissions 审查批准，提交生命周期及通知定向 race 测试通过。
- Task 5: complete — /root/internal_execution 实现与两轮修复；/root/review_internal 复审通过，内部/客户端/Flush串行及换代失败旧会话拒绝回归、相关race通过。
- Task 6: complete — /root/command_worker 实现与启停修复；/root/review_worker 复审通过，race及100轮生命周期定向race通过。
- Task 7: complete — /root/command_rpc 实现及TLS修复，/root/review_rpc 限定复审通过；固定protoc生成检查与相关race通过。
- Task 8: complete — /root/command_app 实现与保存context修复；/root/review_app 复审通过，实际端口权限下停机定向race通过。
- Task 9: complete — /root/social_demo 实现点赞模型、协议、内部命令注册、CLI与真实双节点用例；独立复审通过，显式业务拒绝分类P1已关闭。generate/check-generated、Demo/minimal 构建、相关包测试与真实 Redis/PostgreSQL/etcd 场景通过；检查点见 [task-9-report](2026-10-17-player-commands-task-9-report.md)。
- Task 10: complete — /root/command_acceptance 完成故障验收、容量测量与中文文档；/root/final_review 独立审查通过，主会话最终带真实依赖完整检查与专项复验通过。

Final review fix round 1/5: 已确认 P1：成功取得但尚未 adopt 的本地 token 在 expected 不符或 Flush/Evict 失败时丢失清理跟踪，actor 回收后 PostgreSQL 仍按 node 续租。另确认 P2：目录不健康或停止接纳后缺少离线激活准入，RPC 恢复路径也可进入。由 /root/command_error_fix 负责回归与最小修复，待 /root/final_review 限定复审。

Task 9: fix round 1/5 — 已确认跨任务P1：内部handler任何错误被分类永久BusinessRejected，Social实体缓存miss的临时DB读取失败也会被永久归档。原task5 agent本轮不可用，由/root/command_error_fix（Luna/high）接替最小修复：仅显式业务拒绝永久，未知基础设施错误重试，Social溢出显式标记并补回归。

Task 9 ruling: 双节点集成暂停 B worker，仅由 A 消费来确定覆盖跨节点 RPC；相同原操作 ID 跨不同目标通过 Operation 派生不同持久键，不作为冲突；同目标异载荷冲突通过空 LikeReceived 的未知 protobuf 字段验证。集成数据使用随机 schema/namespace，测试清理自身 Redis work/failed/meta key，不执行 FLUSHDB。

Task 8: fix round 1/5 — 排空超时后仍把过期ctx传core.Shutdown导致FlushAll跳过，原Luna修复独立收尾预算并补续租/真实保存回归。
Task 8: fix round 1/5 complete — 独立收尾ctx与短预算后续租保存回归通过；minor(deferred): timeoutWorkerStub在尚未Start时Drain也阻塞，端口绑定失败会挂住测试，最终验收补测试清理，真实Worker无此问题。
Ruling: 命令启用时App后台最终core.Shutdown使用独立有效context，调用方仍按原ctx及时返回；每玩家保存预算沿用Writeback.Timeout — 等待超时不等于强制退出，不应主动跳过已ACK状态保存 — 收尾可能超出调用方等待预算，但保持资源与归属到真实操作结束。
Task 8: observability limitation — 去重命中与worker/RPC错误计数暂未暴露，Submit计数仅本进程；queued含pending，oldest_pending为最老pending任务自Redis入队起年龄。后续文档与最终验收明确，不伪造缺失指标。

Ruling: 任务7除Register便捷入口外提供可持有Handler及StopAdmission/Drain — 任务8必须等待RPC接收回调实际退出，grpc.Server.Stop或连接关闭不能证明其停止访问DB — 增加少量生命周期API，避免停机提前关闭借用资源。
Task 7: fix round 1/5 — 独立审查发现TLS MinVersion无条件设1.2导致降级用户1.3策略，交原Luna修复及补TLS/共享tap回归。固定工具实际路径为/private/tmp/game-protoc-35/bin/protoc；生成与check-generated已通过。
Task 7: fix round 1/5 complete — 保留TLS1.3配置，复审探针确认；minor(deferred): shared headers-only DeadlineExceeded测试带客户端截止，单靠状态不能区分服务端读取预算，最终审查评估加强计时断言。

Task 6 范围补充：当前message.go缺少task3适配器与已有测试引用的ValidateMessage，原task3实现agent已不可用；由当前Luna恢复最小导出校验函数（身份与正文上限，不解码protobuf），纳入task6审查。无Git，缺失来源尚不能确认。
Task 6: fix round 1/5 — 独立审查发现Start前Stop/Drain不封闭后续启动，由原Luna加入单向停止状态及并发回归。
Task 6: fix round 1/5 complete — Start/Stop/Drain同锁线性化且单向关闭，复审通过。

Task 5: fix round 1/5 — 审查发现 Occupied 候选误记、冲突 token 丢失、干净缓存换代无法恢复、跨节点预期 token 错误分类，待原 Luna 修复。
Task 5: fix round 1/5 complete — 原4项已关闭；复审发现换代后业务失败时旧会话generation未失效，进入fix round 2/5，由原Luna修复并增加排队旧请求回归。
Task 5: fix round 2/5 complete — 会话屏障与owner变化绑定，不依赖业务成功；独立复审通过。

Ruling: 旧代替换在 TryAcquireIdle 已明确确认新本地 token 后，Flush 旧 token 返回 nil 或 ErrLost 均允许继续按旧 token Evict；其他错误阻止切换 — 现有 Store 对无缓存或干净缓存 Flush 返回 nil，不能要求必须 ErrLost；新权威 token 加成功 Flush/Evict 已满足安全清理条件 — 不改变 Store 契约，也不允许绕过脏状态保护。

Ruling: Operation(Message) 只对规范化 Body 求摘要，Registry.Prepare 按类型解码并确定性编码后调用；不自行重排未知 protobuf wire 字段 — 没有描述符无法正确理解嵌套消息/oneof — 若有调用方绕过 Registry 并自行使用 Operation，必须遵守规范化输入前提。

Ruling: 内部来源身份使用独立 WithSource context 注入，与可提交 Scope 分开；Prepared.RetainsState=false — 内部命令操作 Store 工作副本，不保留 actor 临时状态，也不能链式提交 — 业务需显式在客户端入口产生后续命令。

Ruling: 内部编号保留区间从计划原 0x80000000..0xffffffff 改为 0x70000000..0x7fffffff，点赞为 0x70000001；客户端拒绝 >=0x70000000，内部同时校验上下界 — 现有 PostgreSQL command 为正 integer 且 Store 拒绝超过 MaxInt32，原计划不能保存 — 代价是缩小内部编号空间，但避免修改已有列及全部持久化接口；已检查现有业务编号未占用。

Ruling: Entry 增加导出的 Consumer、RawPayload 和解码失败标记用于 Redis 适配器与 worker 交接 — 跨包适配器需核对 pending 所属者并归档损坏消息，不能依赖无限增长的进程内映射 — 代价是更宽的内部传输结构，业务不能自行伪造这些队列元数据。

Task 3: fix round 1/5 — /root/review_queue 发现 go-redis 默认自动重试可能把已成功入队误报为 Busy；交回 /root/redis_queue 修复并增加真实连接丢回复回归。

Task 3: fix round 1/5 complete — P1已关闭。minor(deferred): TCP代理测试XLEN=1不能单独证明脚本从未重放；实际禁重试构造契约与测试覆盖生产前提，最终审查评估是否增加脚本调用计数。

Ruling: 本期 Queue 只支持禁用自动重试的 *redis.Client（包含 Sentinel Failover），拒绝 ClusterClient 和不透明 UniversalClient；输入 MaxRetries=-1 在 v9.23 归一化为0，构造时校验该值 — Cluster额外重定向重试未经本期故障语义验证，不能只靠文档约定 — 代价是本期不支持 Redis Cluster，hash tag布局仍保留便于后续扩展。

## 环境证据

- git status: not a git repository；sdd-workspace 脚本同样失败。
- Go 实际版本 go1.27.1 darwin/arm64；项目 go.mod 为 1.26.0。
- minimal 基线测试通过。
- Demo 默认缓存路径出现 sandbox operation not permitted；正在以 GOCACHE=/private/tmp/game-playercmd-go-cache 重跑，不能视为业务失败。
- 根模块基线通过；Demo 使用临时缓存并获得本地端口监听权限后通过（数据库集成测试未启用）。
- 本机 PostgreSQL 17、etcd v3.6.15 已运行；原 Redis 要求认证，不使用其数据。
- 新建本任务临时 Redis 容器 `game-playercmd-test-20261017`，127.0.0.1:16379，Redis 8.10.2；镜像 ID `9bd2e561aa8ab3aaf9d40021f90d845342b979250f12edac423d80137125c022`，AOF everysec、noeviction、256 MiB；不挂载现有目录，结束后清理该专用容器。

Task 9: fix round 1/5 complete — /root/command_error_fix完成显式业务拒绝修复，/root/review_social限定复审通过；核心与Social定向race通过，真实联合场景留任务10复验。minor(deferred): 断线联合测试应等服务端Detach屏障再提交，当前由task5显式Detach单测补足。

Task 10 final minors: /root/command_acceptance 已补原 notification/rpc headers-only 读取超时的耗时断言（服务端 50ms，客户端 1s），定向 race 通过；容量报告明确固定无 route 的 Directory 导致全部命令走 PostgreSQL fallback，未测真实 etcd 命中。最终审查员已确认这两项。

## 最终验收（2026-10-18）

- Final review fix round 1/5 complete：归属候选遗漏 P1 与离线激活准入 P2 已由 Luna 修复，并通过独立定向 race 复审。所有本轮重要发现已关闭，详见 `2026-10-17-player-commands-final-review.md`。
- 完整检查启用真实数据库后发现两个旧版迁移夹具遗漏新表清理。仅修正隔离 schema 的旧版布局构造，未修改生产迁移；原资产/Profile 保留断言继续通过，真实 PostgreSQL 全包 race 与独立复审通过。
- 主会话最终实际执行 `make check build PROTOC=/private/tmp/game-protoc-35/bin/protoc` 与 `make test-commands`，两者退出码均为 0；两轮均注入真实 PostgreSQL、etcd、专用 Redis 测试环境。完整检查包含三个模块普通/race 测试、vet、生成一致性与构建；专项用 `-count=1` 再跑真实联合场景。
- 最终日志：`/private/tmp/game-playercmd-final-check-build.log`、`/private/tmp/game-playercmd-final-commands.log`。GUI 构建仅保留既有重复 `-lobjc` 链接警告。
- 架构决策维持：etcd 路由提示、PostgreSQL 权威归属与批量保存、Redis 短期队列；Applied 后 ACK 允许未保存状态及去重记录回档；不承诺严格一次、跨玩家事务或可靠完成通知。配置默认关闭，Demo 不支持 Redis Cluster 或 Sentinel 自动发现。

- 最终验证完成后已停止并自动删除本任务专用容器 `game-playercmd-test-20261017`；未停止或清理既有 PostgreSQL、etcd、Redis 服务。
