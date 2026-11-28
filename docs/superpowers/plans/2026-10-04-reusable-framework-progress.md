# 执行记录 — 2026-10-04-reusable-framework.md

基线：go test ./... 通过；数据库测试默认可能跳过，后续单独验证。
Ruling: 无 Git 元数据，按已确认设计在原目录实施；源文件快照保存 /tmp/game-reuse-before-20261004.tar.gz，不含密钥文件。无法提供提交历史。
Pre-flight: 任务 1→2 公共路径；2→3 Envelope；3→4 玩家接口；4→5 装配；5→6 工具命令；6→7 多 module 验收，接口一致。

Task 1: complete — go test ./...、go vet ./...、make check-generated 通过。新增架构测试经历缺包失败→公开包通过。
Task 2: 协议拆分中；固定字节 fixture 的帧长度手算校正为 16。原业务码映射依赖全集枚举，迁移阶段保留原有效范围，任务 3 改为显式策略。

Task 2: complete — go test ./... 通过，兼容 fixture 验证旧字节解码和重编码。
Task 3: complete — go test -race ./player ./internal/player ./internal/app 通过。
Ruling: 工厂首次创建失败直接拒绝创建、不占容量，与 actor 原有行为一致；不建立 poisoned 空实体。接管时失败仍隔离现有 actor。
Ruling: 保留示例 internal/player 薄装配层以复用业务注册和回归测试，只转发公共 Options/Service，不复制运行时；代价是额外一个示例装配包。
Task 4: complete — go test -race ./server ./internal/app ./internal/player 通过；原私有字段停机测试迁为公共 server 行为测试。

Task 5: complete — GOWORK=off go -C examples/demo test ./... 通过；迁移校验和测试通过。真实 make test-db 已执行，postgres 与 app 均通过。
Task 6: complete — minimal 独立 module 的真实 TCP 测试经历缺实现失败→通过；临时第三 module 的生成器编译和模型 roundtrip 通过。
Task 7: 实现完成待最终审查 — make check 和 make build 通过，公开依赖图覆盖全部核心包；中文接入指南和示例文档已更新。
Ruling: 不自动移动现有私有 .env，避免覆盖或悄悄改变运行配置；示例以工作目录加载环境，文档说明手工迁移。
追加边界修复：TestFailedReplacementFactoryDoesNotClaim 复现工厂 panic 后已 Claim，改为 Claim 前准备状态，go test -race ./player 通过。

Final review: 独立只读审查完成，发现 uint32 业务码上限问题；已有 TestClientCodePolicy 以 MaxUint32 复现失败，移除 int32 上限并补充 1<<31 边界。
Final: fixed HTTP 回调资源生命周期 — TestShutdownWaitsForStatsCallback RED→GREEN；stopped 锁下接纳 HTTP handler，Done 等待已受理回调退出。
Final: 注释审查纠正 NewState 首次调用持注册锁的事实，不修改调度语义。
Final: Ruling: 共享可变工厂状态和脱离请求的准备 context 由公开调用方契约禁止，不加入无法可靠判定的运行时检查；违反契约仍可能破坏隔离或取消。

Task 7: complete — 最终 make check、make build 通过（三 module test/race/vet、生成一致性、独立构建）；没有未处理代码审查问题。
最终边界测试：TestClientCodePolicy 包含 1<<31 和 MaxUint32；TestShutdownWaitsForStatsCallback 保证超时后不提前释放依赖。
Ruling: 工作目录仍无 Git 元数据，finishing-a-development-branch 的合并/PR 菜单不适用；在原目录交付，不发布远程、不清除源快照与执行记录。

最终真实数据库回归再次通过：make test-db；example.local/demo/internal/storage/postgres 与 internal/app 均成功（非跳过）。验证日志保存在 /tmp/game-reuse-final-{check,build,db}.log。
