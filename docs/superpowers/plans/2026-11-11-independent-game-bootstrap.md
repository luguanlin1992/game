# 独立游戏项目接入框架实施计划

> 实施使用 superpowers:subagent-driven-development。按 `game/AGENTS.md` 由 Luna 编码、Sol 审查与最终验收。每项先复现目标行为缺失，再实现和复验。

**目标** 让独立游戏通过公共启动入口使用现有 Excel、PostgreSQL 玩家实体和 Cocos WebSocket，并以 pj0 的现有客户端和旧数据库为验收对象。

**架构** 复用配置快照、实体工作单元、玩家 actor、路由和 WebSocket 服务。补齐公共 PostgreSQL 与内存存储，再将生成的表、实体和项目登录命令接入默认装配。

**技术栈** Go 1.26、pgx/v5、Excelize、Protobuf、Gorilla WebSocket、Cocos TypeScript。

**设计** [独立游戏项目接入框架设计](../specs/2026-11-11-independent-game-bootstrap-design.md)

## 共同约束

- 首版默认组合是 PostgreSQL、Cocos 二进制 WebSocket、pj0 现有 Excel 格式和单实例。公共包只依赖框架包，独立模块只导入公共包。
- 现有底层调用者保持提交默认值和协议语义。新装配的普通 `W` 默认延迟写回，关键命令显式同步，默认刷盘周期一分钟。
- 项目自有 Excel、实体、协议、登录规则和部署参数。生成文件由工具更新。历史迁移原文与校验和保持不变。
- 保护 pj0 现有未提交改动。`game` 当前没有初始提交，执行时仅在确有基线的仓库使用隔离工作树，不创建包含整个未跟踪工作区的初始提交。
- 数据库验收用临时 PostgreSQL 实例或专用测试库。通过已运行的 Podman 机器启动临时实例时使用随机本机端口，并在测试后清理。

## 审查重点

- Excel 表名和公共模板名与生成入口冲突时，任务 1 检查生成失败且现有产物可继续使用。
- 同一玩家先延迟改资料、再执行同步命令时，任务 2 验证两批状态和幂等响应一起持久化。
- 数据库实际完成提交但连接中断时，任务 2 验证重新确认后可重放且不重复执行。
- 同账号重登与旧连接交错时，任务 3 验证旧连接写入被拒绝，失败的登录读取不返回成功。
- 已建角的旧库升级时，任务 4 验证相同 ID 的旧请求重放、不同内容冲突以及新登录看到迁移后的角色名。

---

## 任务 1 · Excel 统一快照与查询

**文件** `gamedata/directory.go`、`internal/excelgen/{generate,gogen,snapshot}.go`、`internal/excelgen/generate_test.go`、`gamedata/directory_test.go`。

**接口** 公共 `gamedata.ReadDirectory(fsys fs.FS, names []string) (map[string][]byte, string, error)` 返回读取结果和按排序文件名、内容确定的稳定版本。整目录生成 `LoadSnapshot(fsys fs.FS) (*Snapshot, error)`、`(*Snapshot).Version() string`，以及 `(*Snapshot).LookupItem(id int32) (Item, bool)` 这类强类型查询方法。多层表保留完整索引路径，例如 `LookupFeatureShowcase(id, level, tier ...)` 由真实表字段类型决定。

- [ ] 增加 `TestGenerateSnapshot` 和 `TestReadDirectoryVersion`。用两张表和嵌套数组验证按键查询、查询结果变更不影响原快照、文件顺序不改变版本、改一个值会改变版本、缺表报出文件名。覆盖公共模板、表名和生成保留标识的冲突。
- [ ] 运行 `go test ./internal/excelgen ./gamedata -run 'TestGenerateSnapshot|TestReadDirectoryVersion' -count=1`，确认新增断言暴露能力缺失。
- [ ] 为逐表加载器提取生成的字节解码入口，由单表加载和整套加载复用。生成快照私有索引与查询方法，隔离返回数据中的可变容器。整目录生成更新快照，按工作簿名生成继续更新原有逐表产物，冲突检查在发布前完成。
- [ ] 运行 `go test ./internal/excelgen ./gamedata -count=1`。用 pj0 两张现有表生成到临时目录，校验 JSON 与原产物一致并编译新的 Go 包。

## 任务 2 · 公共玩家实体存储

**文件** `persistence/postgres/{store,cache,commit,migrate}.go`、`persistence/postgres/migrations/001_players.sql`、`persistence/memory/store.go`、必要的共享工作单元放在 `internal/entitystore/`。测试放在各包及 `persistence/postgres/integration_test.go`。

**接口** `postgres.New[S any](pool *pgxpool.Pool, registry *entity.Registry, newState func(persistence.Key, *entity.Session) *S, limits postgres.Limits) (*postgres.Store[S], error)`。`memory.New[S any](registry *entity.Registry, newState func(persistence.Key, *entity.Session) *S, limits memory.Limits) (*memory.Store[S], error)`。两个存储实现 `persistence.WritebackStore[S]` 及 `EnsurePlayer(context.Context, persistence.Key) error`。`postgres.Migrate(ctx context.Context, pool *pgxpool.Pool, project fs.FS) error` 和同参数的 `postgres.CheckVersion` 支持无项目迁移时传 nil。

- [ ] 增加共享存储契约和 `TestPostgresWriteback`。断言玩家和实体类型隔离、内存提交后 `R` 即可读、flush 前数据库仍是旧值、失败请求及只读修改不发布、同步写合并此前延迟操作、失败重试保留状态、相同 ID 重放和冲突、容量超限不发布、数据库提交未知可确认。用独立 PostgreSQL 和可控事务故障注入验证。
- [ ] 运行 `go test ./persistence/... -count=1` 和设置专用测试 DSN 后的 `go test ./persistence/postgres -run TestPostgresWriteback -count=1 -v`，确认预期失败。
- [ ] 实现基础表、迁移与版本校验。框架和项目各有版本记录，按框架基础表再项目实体表的顺序执行，使用事务锁和校验和。沿用 `modelgen` 的复合主键以及 `entity.Schema.SelectSQL/UpsertSQL`，SQL 只使用经校验的标识和参数化数据。内存实现不连接数据库。
- [ ] 实现工作单元与写回。使用 `entity.Session` 收集验证后的修改，把同一请求的改动与已编码响应一起发布到跨请求缓存。持久提交在同一事务写实体、版本和幂等记录，按版本确认未知结果。沿用 `ErrUnavailable`、`ErrConflict`、`ErrResultUnknown`、`ErrCapacity` 等错误语义。
- [ ] 运行 `go test -race ./persistence/... ./entity ./player -count=1`，并在专用 PostgreSQL 上确认集成测试实际执行、无跳过。

## 任务 3 · 默认装配、登录适配与 WebSocket

**文件** `bootstrap/{bootstrap,config,login}.go`、`player/{options,service}.go`、需要复用的 `server/` 生命周期入口、`bootstrap/bootstrap_test.go`、`examples/minimal/`。

**接口** `bootstrap.Open[S, T any](ctx context.Context, opts bootstrap.Options[S,T]) (*bootstrap.App[T], error)`。Options 提供 Router、实体注册表、工作状态工厂、配置目录与 `LoadSnapshot`、登录和无状态命令注册、同步命令号、数据库连接和监听参数。App 提供 `Start() error`、`Errors() <-chan error`、`WebSocketAddr() net.Addr`、`ReloadConfig(fsys fs.FS) error`、`Shutdown(ctx context.Context) error`。`bootstrap.SnapshotFromContext[T any](ctx context.Context) (T, bool)` 提供本次请求快照。

登录注册接收项目的强类型认证函数 `func(context.Context, *Req) (player.Key, *Res, error)` 和可选响应补全函数 `func(context.Context, *S, *Res) error`。无玩家键且无错误表示直接返回项目业务结果。有效玩家键由框架在玩家串行路径中创建或加载记录、读取只读实体并绑定会话，认证结果不暴露给网络侧的保留命令。原票据登录依旧可用于底层调用者。

- [ ] 增加 `TestDefaultWebSocketLogin`、`TestRequestPinsSnapshot`、`TestShutdownFlushesDeferred`。通过真实 WebSocket 验证预登录心跳、业务认证失败结果、角色读取失败不返回成功、重登后旧连接写入被拒、热更期间旧请求保留旧快照、坏快照保留当前版本及停机写回。添加独立 module 接入测试。
- [ ] 运行 `go test ./bootstrap ./player ./server -count=1`，确认新增场景暴露缺口。
- [ ] 实现默认装配和登录回调。复用既有请求校验、玩家队列、刷盘和停机机制。普通 `W` 默认 Deferred，项目标记的关键命令走 Durable。显式开发选项使用内存存储。初始化失败或停机后按依赖顺序释放连接池，返回刷盘错误。
- [ ] 更新最小示例为独立 module 的公共装配示范。示例应包含一张可查询配置、一个实体和一条延迟写入命令，并保留原底层接入覆盖。
- [ ] 运行 `go test -race ./bootstrap ./player ./server ./transport -count=1` 和 `GOWORK=off go -C examples/minimal test ./... -count=1`。

## 任务 4 · pj0 接入和旧库迁移

**文件** pj0 的 `server/{cmd/server,cmd/db,internal/app,internal/game,internal/storage/postgres,models}`、`Makefile`、`README.md`、`config/README.md`、`server/README.md` 和工具管理的生成文件。

**接口** 使用任务 1 的生成快照与任务 3 的 `bootstrap.Open`。以原 `RealmID=1` 和原账号 `player_id` 映射公共玩家键。保留 pj0 密码/快捷账号存储、登录业务枚举及现有 `CreateRole` 协议。项目注册 `CreateRole` 为同步。普通资料字段与 `Item` 查询用项目 handler/测试覆盖；首版验收可通过测试路由，不要求增加 Cocos 界面或公开新协议。

- [ ] 扩展 `TestPostgresAccountSurvivesRestart`，用旧结构和历史版本数据验证既有密码哈希、角色、操作摘要及响应逐项保留。覆盖建角同 ID 相同/不同请求、未登录错误、重复登录、重启读取和迁移重跑。增加 `TestPJ0BusinessUsesTablesAndEntities` 以真实 PostgreSQL 验证普通资料延迟写回和重启读取。
- [ ] 在独立库执行新增用例并记录失败。保留 Go 和 TS 现有编解码测试。
- [ ] 生成 pj0 实体迁移并增加前向数据迁移。迁移命令先完成已有 pj0 历史迁移，再执行公共基础与项目实体迁移，最后在项目版本记录下事务回填玩家、角色和建角幂等记录。重新运行不得覆盖已写入的新角色或把历史操作重复写入。登录统一从绑定后的只读实体填充响应。启动校验要求全部迁移已应用。
- [ ] 切换 pj0 启动入口和 handler，删掉被公共框架替代的本地 WebSocket、玩家存储和维护代码。保留本机 Cocos 预览所需的同源/loopback 行为，继续使用原 `/ws` 和现有业务命令。更新工具命令和中文接入文档。
- [ ] 在专用库运行 `go -C server test ./... -count=1`，确认 PostgreSQL 用例实际通过。运行 `npm --prefix client test` 和 `./proto/protocolgen -check`。用临时目录验证 Excel 与模型生成结果。

## 任务 5 · 跨项目验收与文档

**文件** 框架 `README.md`、`docs/多项目接入指南.md`、最小示例说明以及 pj0 接入说明。

- [ ] 按文档从独立模块执行「新增 Excel → 生成 → 查询」「新增实体 → 迁移 → handler 改字段 → 刷盘和重启」「新增协议 → 生成 → handler」三条流程，检查接入层只需要声明和部署参数。
- [ ] 在临时 PostgreSQL 上复跑旧库迁移和新库启动，在 pj0 用现有 Cocos 客户端验证心跳、登录和建角，并运行各模块全量测试。记录任何因环境只能通过 WebSocket 集成测试覆盖的客户端行为。
- [ ] 由 Sol 检查完整变更及测试证据，覆盖底层兼容性、真实 PostgreSQL、快照隔离和旧库迁移。发现问题由原 Luna 修复后复审。
