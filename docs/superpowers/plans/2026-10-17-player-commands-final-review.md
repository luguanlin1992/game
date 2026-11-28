# 玩家内部命令最终独立审查

日期：2026-10-18。按 `requesting-code-review` 的审查要求执行；当前无 Git，按最终文件及任务检查点审查，未修改产品实现、测试或生成文件。

## 审查结论

- **Task 10：通过限定审查。** 故障测试、容量采样、测试入口和中文接入文档符合其实际验证范围；原四项延后 minor 已核对闭合。测试没有覆盖的完整进程故障和生产容量已明确披露。
- **整体功能：通过，可按已确认设计验收，无未关闭的 P1/P2。** 本轮归属清理 P1 和激活准入 P2 已修复并通过独立限定 race 验证；扩大真实数据库覆盖发现的两处迁移夹具也已修复并独立通过真实 PostgreSQL 定向 race。主会话已完成修复后的带真实依赖全量检查和专项测试，均退出码 0。

## 本轮发现与处理

### P1（已关闭）：归属获取成功后早退，遗漏条件清理候选

原位置：`player/activation.go` 的 `activateActor` 获取 token 后、预期 token 检查前；`player/commands.go` 的 `reconcileInternalEpoch` 对应路径。

可达路径是旧投递预期代次到达时本地 actor 不存在：`ExecuteInternal → activateForDelivery → TryAcquireIdle` 在租约过期后成功登记新本地 token，随后因与旧预期不符返回 StaleOwner。另一路径是已有旧代 actor 取得新 token 后，旧缓存 `Flush` 或 `Evict` 暂时失败。两条路径原先都在绑定 `rec.owner` 前退出，又只对获取报错的 token 记录 `rec.uncertain`。

`player/lifecycle.go` 的 Sweep 只释放 `rec.owner` 与 `rec.uncertain`；`examples/demo/internal/storage/postgres/ownership.go` 的 Renew 按整个 `owner_node` 续租，不依赖 actor 记录。因而该新归属即使对应 actor 被回收仍继续续租，不会自然过期。这是具体的生命周期遗漏，不是对数据库提交未知状态的推测。

修复要求：确认取得的本地新 token 在任何预期校验/缓存换代早退前进入有界候选记录；成功绑定后清除候选；外节点 Occupied 不得作为本地待释放候选。回归需要验证实际 Sweep 调用了新 token 的条件释放，以及成功接纳新代不会重复释放。

限定复审：`player/activation.go:60` 与 `player/commands.go:152` 现在都在后续校验前保存成功取得、尚未绑定的本地 token。首次绑定和成功换代继续清除候选，既有最多保留最新 epoch 及前代的规则仍有界。新回归分别覆盖两条入口的 mismatch、Flush/Evict 失败及 Sweep 条件释放、成功绑定清候选、外节点 Occupied 排除；独立 race 全部通过，原问题关闭。

### P2（已关闭）：目录未就绪或已开始停机时仍可获取新归属

原位置：`examples/demo/internal/app/commands.go` 的 `activationObserver.ActivateIdle` 与 `playerOption`；核心 `player/activation.go`、`player/commands.go` 的所有 `TryAcquireIdle` 入口。

原装配只在 `/readyz` 检查 etcd Directory 健康。Worker 路由在目录读取失败/缺失后仍可回退 PostgreSQL 并激活空闲玩家；直接内部 RPC 无 actor 恢复也未检查目录健康。目录租约失效但 PostgreSQL、Redis 仍通时，节点因此可以登记其他节点无法寻址的新 owner。停机停止 worker 领取后，已领取任务到核心 Drain 前也仍可启动新激活。两者违反设计的激活准入约束。

修复要求：在核心实际获取归属前统一检查激活准入，覆盖显式 ActivateIdle、无 actor 投递恢复及现有 actor 换代；Demo 注入节点目录健康、启动就绪和单向停止状态。已有有效本地 token 的命令继续排空，不应被该激活门禁一并拒绝。

限定复审：核心 `player/activation.go:34` 与 `player/commands.go:126` 在实际 TryAcquireIdle 前检查新配置回调。Demo `examples/demo/internal/app/commands.go:131` 注入 `ready && !stopped && directory.Healthy()`，start/stop 通过同一锁维护单向停止。无 actor 的直接 ExecuteInternal 恢复和已有 actor 换代均已覆盖，匹配当前 owner 的业务仍可继续。直接入口、装配及 start/stop 竞争回归独立 race 全部通过，原问题关闭。

### 补充验证修正（已关闭）：旧版本迁移夹具残留新增 Social 表

位置：`examples/demo/internal/storage/postgres/components_test.go:57`、`examples/demo/internal/storage/postgres/entities_test.go:25`。fixture 已建成最新 schema，测试回退迁移历史时却漏删迁移 6 的 `player_social`，重跑迁移因此报表已存在。两处回退 SQL 现仅在随机隔离 schema 中同步删除该表；资产与 Profile 数据保持、非法旧数据拒绝和事务回滚断言均保留。生产 `006_entities.sql` 与迁移器未通过 `IF NOT EXISTS` 放宽检查。独立真实 PostgreSQL 定向 race 通过，确认该修正关闭了本次故障。

## Task 10 核验

- Redis 丢回复代理现在统计执行过的 EVAL/EVALSHA 调用，除返回 ResultUnknown、XLEN 为 1 外，还断言脚本仅执行一次。
- 原 `notification/rpc/shared_server_test.go` 的 headers-only 分支现在使用 50ms 服务端 tap 预算和 1s 客户端 deadline，并断言 25–500ms 内结束且 Receiver 未进入。完整正文 handler 的超时测试被正确区分，未再冒充半包读取预算的证据。
- 未启动 `timeoutWorkerStub.Drain` 立即返回，并有定向回归；断线集成在服务端 LifecycleStats 确认 Offline 后才提交下一条命令。
- `scripts/test-player-commands.sh` 显式要求三项测试连接变量，分别运行核心 race、真实 PostgreSQL 归属、双节点联合场景和容量采样；缺环境不会默默以 Skip 作为该目标通过。
- DB 故障积压是 ErrUnavailable 注入；Applied 丢应答是使用真实 Redis Worker 的故障 executor；ACK 后未保存由真实跨节点强制接管展示回档。报告均准确标注，不等同于停止数据库、TCP 丢包或杀死完整游戏进程。
- 容量 harness 使用真实 Player/Store/Coordinator/Queue/Worker，但 Directory 固定无 route，全部走 PostgreSQL fallback。结果文档已明确这一点；热在线 7 次 DB 调用/命令不能直接代表生产默认成本。Accepted、Applied、吞吐、最后提交后排空、DB tracer 的采样边界与实现相符。
- 每场景仅 120 条，未测后续保存时延、长期稳定性、多节点扩展或故障转移；没有把小样本吞吐宣传为容量上限。专用 Redis 重启为实施者的独立实测记录，本审查未重复重启容器。

## 跨组件核验与优点

- 来源由认证会话注入；Scope 仅允许无状态客户端入口收集一条命令，实际入队位于 actor 返回之后。内部执行使用独立入口、共享同一玩家 runtime，不伪造会话，也不在 A actor 内等待 B。
- 操作键覆盖来源、目标、内部编号和原操作 ID；摘要覆盖规范化载荷，排除重试时间。内部编号不超过 PostgreSQL integer 上限，客户端入口拒绝保留区间。
- PostgreSQL 空闲获取使用与登录相同的玩家行锁和数据库当前时间，不创建不存在玩家、不抢占有效外节点 owner。预期代次、旧缓存逐出和旧会话 generation 屏障共同约束换代。
- Deferred 发布成功后才报告 Applied，worker 才调用 Complete；暂时依赖错误继续重试，只有显式业务拒绝等永久错误进入 DLQ。Redis 终结脚本校验 pending consumer 与尝试 lease，失败流满时保留源消息。
- RPC 使用独立方法、认证、方法允许清单、消息预算和非零 Applied 状态；TLS 保留调用者更高最低版本，跨主机地址遵循 HTTPS 限制。连接缓存与 worker 并发均有上限。
- App 超时只结束调用方等待，后台等提交、worker、RPC 回调和 actor 真正退出；最终保存使用有效 context，续租与借用连接覆盖保存，随后才释放归属和资源。

## 验证证据与剩余限制

修复前主会话已实际运行 `make check build PROTOC=/private/tmp/game-protoc-35/bin/protoc` 与带三项真实依赖变量的 `make test-commands`，均通过；本审查核对了相应报告及测试实现，不重复全量验证。最后两项修复后独立执行以下限定检查，均使用 `GOCACHE=/private/tmp/game-playercmd-go-cache`、`-race -count=1 -v`，没有 Skip：

| 范围 | 本次实跑结果 |
|---|---|
| `./player` 的 11 个归属候选/激活门禁回归，包含 activation 与 reconcile 各自的 Flush/Evict 子用例 | 退出码 0，1.763s |
| Demo `./internal/app` 的 `TestCommandActivationAdmissionTracksDirectoryAndStopsOneWay`、`TestCommandsStartStopActivationGateIsOneWayUnderRace`、`TestTimeoutWorkerStubDrainBeforeStartReturns` | 退出码 0，1.506s |
| `./notification/rpc` 的 `TestSharedServerAuthenticatesCommandHeadersBeforeBody`，获准绑定本机临时端口 | 退出码 0，1.586s；用例 0.06s |
| Demo `./internal/storage/postgres` 的 `TestForwardMigrationPreservesExistingAssets`、`TestLegacyProfileMigrationAndValidation`，真实 PostgreSQL 随机隔离 schema | 退出码 0，1.682s；preserve/reject 子用例均通过 |

数据库定向复验只由 Python 读取 Demo 环境文件并向 Go 子进程注入测试 URL，未输出连接串，未清理共享服务。本审查上述四组新增验证均已实际完成。

主会话最终确认以下命令在全部修复后、同时启用三项真实依赖环境变量运行，均退出码 0。本审查已只读核对完整落盘日志的末尾结果：

- `make check build PROTOC=/private/tmp/game-protoc-35/bin/protoc`：根、Demo、minimal 的全量检查/race、真实 PostgreSQL 迁移、生成一致性、vet 和构建通过；仅保留原有 GUI 重复 `-lobjc` warning。日志：`/private/tmp/game-playercmd-final-check-build.log`。
- `make test-commands`：核心 race、真实 PostgreSQL owner 测试、真实双节点命令生命周期及容量采样全部通过。日志：`/private/tmp/game-playercmd-final-commands.log`。

尚无去重命中、worker/RPC 错误分类和按 operation ID 关联的结构化 worker 日志；文档如实披露，不把这些缺失指标视为零。Redis 仅支持本期已验证的 standalone 客户端配置，Demo 不提供 Sentinel 自动发现，Cluster 不支持。

## 不作为本期缺陷的行为

- ACK 后未保存状态及去重记录在崩溃/强制接管后回档：设计明确允许。
- 不保证跨故障严格一次、跨玩家事务、业务全局顺序或玩家公平性：明确不在本期范围。
- 不支持可靠完成通知和永久操作状态查询：Accepted 的承诺限于 Redis 已接收。
- 没有完整进程强杀、真实 PostgreSQL 断连及生产级容量上限实测：保留为明确验证限制，未据此推断这些场景已获保证。
