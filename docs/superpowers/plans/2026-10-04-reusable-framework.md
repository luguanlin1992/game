# 多项目复用框架 Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [x]`) syntax for tracking.

**Goal:** 两个独立游戏 module 能依赖相同公共框架，拥有不同业务协议和状态，并保留现有事务、归属与生命周期保证。

**Architecture:** 根 module 提供公共基础包、泛型玩家服务和显式装配入口；原业务迁入 examples/demo，examples/minimal 验证最小独立接入。数据库实现留在业务项目，生成工具保留在根 module。

**Tech Stack:** Go 1.26.0、Protobuf v1.36.6、protoc 35.0、pgx v5.11.0、sqlc v1.31.1；不新增运行时依赖。

**Spec:** [已确认设计](../specs/2026-10-04-reusable-framework-design.md)。已实施并完成验收，见同目录执行记录。

## Global Constraints

- 根 module 保留 game.local/server，本地 require/replace；不虚构托管地址或发布远程版本。
- 核心不能依赖示例、业务生成模型或具体配置表；消费项目不得引用框架 internal。
- 示例 module 路径分别使用 example.local/demo、example.local/minimal，与框架路径无前缀关系。
- 不手改生成文件；修改源文件或生成器后运行生成命令。已有 SQL 迁移内容和校验和保持不变。
- 新增类型、导出 API、并发和资源所有权边界补充中文注释。
- 保持登录命令 1、既有 protobuf 字段编号、状态码编号和帧格式；不提供原 internal API 源码兼容承诺。
- 本轮不增加推送、房间、Outbox、跨节点 RPC 或新的存储引擎。
- GOWORK=off 验证根和两个示例；根 go test ./... 不代表嵌套 module 已测试。
- 当前无 Git 元数据，不能提交；执行时重新检查，有 Git 则每个任务独立提交，无 Git 则记录完成项及验证证据。
- 数据库测试没有实际执行时，明确报告未验证；不得把 Skip 记为通过。

## Review Focus

1. 状态工厂返回 nil 或对不同玩家复用同一指针：前者隔离为构造失败，后者明确禁止共享，任务 3 测试独立状态。
2. 自定义错误码为 0、框架保留码或未批准编号：不能伪造成功或框架状态，任务 3 验证映射。
3. 上下文准备器失败、返回 nil 或在热更中切换快照：不得执行 handler，单命令快照固定，任务 3 验证。
4. Shutdown 已超时但 handler 尚未结束：不得提前关闭外部数据库或关闭 Done，任务 4 验证。
5. 示例移入嵌套 module 后测试悄悄漏跑，或生成代码仍引用 internal：任务 6、7 通过真实外部构建和测试目标覆盖验证。

## 文件布局

- 根公共目录：actor/、admission/、auth/、session/、dispatch/、persistence/、ownership/、gamedata/、modeldata/、wire/、transport/、player/、server/。
- api/framework/v1/framework.proto 与 gen/framework/v1/framework.pb.go：通用 Envelope 和登录消息。
- internal/configgen/、internal/modelgen/、cmd/gamegen/、cmd/modelgen/：生成器实现与可安装命令。
- examples/demo/：现有 cmd/server、client、ticket、db、loadtest，internal/game、app、storage、配置加载，以及业务协议、模型和配置源文件。
- examples/minimal/：独立 go.mod、cmd/server、业务 proto、自定义状态及网络集成测试。
- internal/architecture/dependencies_test.go：公共依赖边界检查。
- Makefile、README.md、docs/多项目接入指南.md：跨 module 命令及中文使用说明。

## Task 1：公开无业务依赖的基础包

**Files:** 移动 internal/platform/{actor,admission,auth,session,dispatch,persistence,ownership,gamedata,modeldata} 到同名根目录；修改全部手写导入及 internal/{configgen,modelgen}/generate.go。

**Interfaces:** 保持现有 Runtime[K,C,R]、Router[S]、Store[S]、Coordinator、Signer 和 Manager[T] 签名，只改变公开导入路径。

- [x] 增加 internal/architecture/dependencies_test.go 的 TestPublicFoundationImports：用 go list -deps -json 检查基础公共包存在，且不依赖框架 internal/game、gen/models、gen/tables；现有目录下应因公共包不存在而失败。
- [x] 运行 go test ./internal/architecture -run TestPublicFoundationImports -count=1，确认失败原因正确。
- [x] 移动上述源码及测试，更新手写导入；生成器模板改为公开 gamedata/modeldata 路径，运行现有配置和模型生成命令更新产物。
- [x] 运行 go test ./...、go vet ./... 及 make check-generated，确认包移动未改变现有行为。
- [x] 检查并记录本任务改动；有 Git 时提交。

## Task 2：拆分框架协议与业务协议

**Files:** 新建 api/framework/v1/framework.proto、gen/framework/v1/、wire/、transport/、transport/protocol.go；修改 api/client/v1/game.proto、internal/player/service.go、客户端、压测工具和相关测试；修改 Makefile。

**Interfaces:** frameworkv1.Envelope 的 command/code 为 uint32，其余字段编号和类型不变；Kind 保留 0/1/2。transport.Handler 使用框架 Envelope。通用状态码通过框架生成枚举暴露，业务使用 uint32。

- [x] 增加 wire/compatibility_test.go 的 TestLegacyEnvelopeCompatibility，保存旧版编码字节 fixture，覆盖命令 2002、错误码 11、非空 body 与 request_id；新旧方向均校验字段和字节兼容，不保留第二份 Envelope 描述符在同一 proto 包。
- [x] 运行新增兼容测试，确认缺失框架协议时失败。
- [x] 从原 proto 拆出 Envelope/Kind/LoginRequest/LoginResponse；通用码保留 0–9、13–14，框架 enum 保留 10–12 为空缺且不复用。登录编号在 transport/protocol.go 定义为 uint32 常量 1，应用命令仍由业务 proto 定义。
- [x] 迁移 wire/transport，更新登录识别和比较；修改 proto 源及生成命令，重新生成。业务保留原命令和 10–12 等业务状态码定义，调用时显式转为 uint32。
- [x] 运行 go test ./wire ./transport ./internal/player ./internal/app ./cmd/client ./cmd/loadtest；确认旧帧、请求关联、限流和 TLS 测试通过。
- [x] 记录本任务改动；有 Git 时提交。

## Task 3：泛型玩家服务和显式业务依赖

**Files:** 新建 player/{service,options,lifecycle,errors,context}.go 及相应测试；修改 internal/player 为短期示例适配层，后续迁入 demo 并删除多余适配。

**Interfaces:**

- player.Key 为 ownership.Key 的别名。
- player.Authenticator：Authenticate(context.Context, string) (ownership.Key, error)。auth.Signer 新增此方法，调用既有 Verify，继续保留 Sign/Verify。
- player.CommandContext：Context context.Context、ConfigVersion string；准备器签名 func(context.Context, Key) (CommandContext, error)。
- player.Options[S]：Authenticator、Router *dispatch.Router[S]、NewState func(Key) *S、Store persistence.Store[S]、Ownership ownership.Coordinator、Admission *admission.Gate、Runtime actor.Options、Lifecycle LifecycleOptions、MaxFrameBytes uint32、PrepareContext 上述函数、AllowClientCode func(uint32) bool、Logger *slog.Logger。
- `player.New[S any](Options[S]) (*Service[S], error)`；Handle、Drain、Stats、Sweep、LifecycleStats、AdmissionStats 保持原语义。

- [x] 写 TestIndependentPlayerState、TestNilStateFactory、TestClientCodePolicy、TestPrepareContextFailure、TestCommandSnapshotPinned；验证两个玩家状态隔离，nil 工厂结果隔离对应 actor，0/保留码/未批准业务码映射 INTERNAL，准备器错误或 nil context 不调用 handler，单条命令只准备一次上下文。
- [x] 运行 go test ./player，确认新接口缺失导致失败。
- [x] 从既有 service/lifecycle 提取泛型服务，删除对 game.Routes、state.Player、gen/tables 的依赖。构造时校验依赖，拒绝登录命令注册；默认无准备器则沿用请求 context。已通过认证但 Key 为零也必须拒绝。
- [x] 工厂在 actor 内构造独立状态，接管时重建临时状态；将 ConfigVersion 写入 persistence.Operation，错误映射保留现有框架错误优先级，公开业务码只接受调用方批准且非框架保留值的正数。
- [x] 迁移无业务依赖的生命周期测试；适配现有示例 factory、配置上下文与 Store，保留含业务资产的测试在示例侧。
- [x] 运行 go test -race ./player ./internal/player ./internal/app，覆盖重复登录、取消、回收、归属不确定、队列容量、panic 隔离与内存状态保留。
- [x] 记录本任务改动；有 Git 时提交。

## Task 4：公共 server 生命周期装配

**Files:** 新建 server/{server,options,lifecycle,health}.go 和 server/*_test.go；精简 internal/app/app.go、ownership.go、lifecycle.go。

**Interfaces:**

- server.Players 接口：Handle(context.Context,*session.Session,*frameworkv1.Envelope)*frameworkv1.Envelope；Drain(context.Context)error；Sweep(context.Context,time.Time)error；Stats()actor.Stats；LifecycleStats()player.LifecycleStats；AdmissionStats()admission.Stats。
- server.OwnershipMaintenance：Renew(context.Context)error、Release(context.Context)error、NodeID()string；与逐玩家 Coordinator 分离。
- server.Options：Players、Transport transport.Options、TCPAddr/HTTPAddr/TLSCert/TLSKey string、SweepInterval/RenewInterval time.Duration、Ownership OwnershipMaintenance、Logger *slog.Logger、ExtraStats func()map[string]any。
- server.New(Options)(*Server,error)；Start()error、Shutdown(context.Context)error、Done()<-chan struct{}、Errors()<-chan error、TCPAddr()/HTTPAddr()net.Addr。

- [x] 写 TestShutdownTimeoutKeepsDoneOpen 和 TestExternalResourcesRemainCallerOwned：使用阻塞 handler 验证超时返回后 Done 尚未关闭，释放 handler 后才完成；server 不关闭调用方资源。
- [x] 写 TestStartRollback、TestRenewFailureReadiness、TestPublicBindRequiresTLS，验证启动回滚、续租失败就绪状态及公网监听约束。
- [x] 运行 go test ./server，确认公共装配不存在时失败。
- [x] 提取已有启动、监听、维护及排空流程；停机停止接入后继续等待实际 handler 结束，再释放归属，最后关闭 Done。启动失败或未启动的停机也须正确结束，防止等待未创建的循环。
- [x] 示例 app 负责打开数据库、读取游戏配置和包装 server；关闭 pool 必须在 Done 之后。扩展统计放独立命名空间，不能覆盖框架健康字段。
- [x] 运行 go test -race ./server ./internal/app ./transport，确认生命周期和 TLS 回归。
- [x] 记录本任务改动；有 Git 时提交。

## Task 5：迁移完整示例为独立 module

**Files:** examples/demo/go.mod、go.sum、Makefile、cmd/、internal/、api/、gen/、configs/、models/、sqlc.yaml；修改根 Makefile 与 .env.example 的位置说明。

**Interfaces:** demo 使用 example.local/demo module，以 require game.local/server v0.0.0 和 replace game.local/server => ../.. 依赖核心；导入前述公共 API。

- [x] 先保存原 migrations/*.sql 校验和清单到测试 fixture；新增迁移内容一致性测试。
- [x] 增加根验收命令 check-consumers，使用 go -C examples/demo test ./... 且 GOWORK=off；module 不存在时应失败。
- [x] 移动现有游戏 cmd、业务包、配置解析、PostgreSQL 与全部配套测试和源数据。业务包改为 example.local/demo 导入，生成文件通过 proto/sqlc/gamegen/modelgen 重生成。
- [x] 将环境文件默认工作目录明确设为 demo；不移动或打印用户私有 .env 内容，文档提供显式配置路径迁移方式。根 make run 在 demo 工作目录运行，构建输出仍写根 bin。
- [x] 移除临时 internal/player 适配层，demo app 直接装配 player.New[state.Player] 和 server.New；测试改为公开接口或留在对应公共包中。
- [x] 运行 GOWORK=off go -C examples/demo test ./... 和 build ./...，再运行真实数据库专用目标；不可用则记录阻塞项，禁止 Skip 计为成功。
- [x] 对比迁移校验和；确认钱包／资料重放和多实例接管测试仍保留；记录改动，有 Git 时提交。

## Task 6：最小独立项目与外部生成器验证

**Files:** examples/minimal/{go.mod,go.sum,cmd/server/main.go,api/client/v1/game.proto,gen/client/v1/,internal/game/handler.go,server_test.go,README.md}；internal/{configgen,modelgen}/*_test.go；cmd/{gamegen,modelgen}/*_test.go。

**Interfaces:** minimal module 为 example.local/minimal，采用与 demo 相同的 require/replace；自定义 State{Score int64}、命令 4001 和独立 Request/Response；只依赖公共 API。

- [x] 写 TestMinimalTCP：实际随机端口连接、HMAC 登录、执行两次 Score 命令、验证状态累加、第二玩家从零开始、旧会话被拒绝和服务正常排空。
- [x] 运行 GOWORK=off go -C examples/minimal test ./...，确认缺失服务实现而失败。
- [x] 实现最小装配与业务 proto，生成消息，提供不含数据库依赖的最小运行方式；不引入 demo 的状态或消息。
- [x] 新增 TestGenerateInExternalModule：在临时独立 module 中执行构建出的 gamegen/modelgen，输入最小 schema/CSV，再运行 go test 编译生成包；检查无 internal 导入，连续生成字节一致，-check 能识别源变更。
- [x] 保留现有输入输出 CLI 标志，修复剩余仓库路径假设；不新增与复用无关的生成语法。
- [x] 运行 minimal 测试及生成器测试；记录改动，有 Git 时提交。

## Task 7：完整验收入口与中文接入文档

**Files:** Makefile、README.md、docs/多项目接入指南.md、现有各开发指南；internal/architecture/dependencies_test.go。

**Interfaces:** make check 显式覆盖根、demo、minimal 的 test/race/vet 和生成检查；make test-db 强制要求 GAME_TEST_DATABASE_URL 并在 demo 执行数据库测试。

- [x] 扩展 TestPublicDependencyBoundary，使用 Go 依赖图检查所有公共包不能依赖 example.local/* 或 game.local/server/internal/game、gen/models、gen/tables；不禁止库合法使用自身内部实现包。
- [x] 增加 Makefile 的显式三 module 验收目标及 check-consumers，全部设置 GOWORK=off；生成检查覆盖 protobuf、sqlc、配置和模型，缺少固定工具时清楚失败而非静默跳过。
- [x] 编写中文接入指南，给出独立 go.mod、状态工厂、认证、路由注册、准备上下文、Store 契约及 Done 资源关闭示例；说明本地 replace 与未来真实发布地址的区别。
- [x] 更新 README 和原指南的代码路径、运行工作目录与所有生成命令；记录 Go API 改动和保持的 wire/SQL 兼容性，不承诺未实现能力。
- [x] 执行 make check、make build、make test-db；保存真实结果，单独列出未执行项目。协议工具缺失可以安装项目已固定的工具，不替换为未验证版本。
- [x] 执行最终依赖边界审阅，检查认证、取消、factory、排空、存储归属及配置快照；修复有证据的问题并仅重跑相关检查。
- [x] 有 Git 时提交最终任务；交付改动摘要、两个示例入口、接入指南、验证证据和未完成限制。

## 计划自查结果

- 设计范围均对应任务：公共包 1，协议 2，状态与认证 3，装配与资源所有权 4，业务存储隔离 5，外部消费者与生成器 6，工程和文档 7。
- 五类重点失败条件均已列入对应测试任务。
- 各后续任务统一使用 player.Options[S]、server.Options、frameworkv1.Envelope，避免出现不同装配接口。
- 生成工具已有输入输出标志，本轮仅修复公开运行时依赖与工作目录问题，不重复建设 CLI。
- 已按用户确认在当前会话顺序实施，并完成独立只读代码审查。
