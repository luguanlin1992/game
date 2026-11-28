# 共享场景炸弹混战实施计划

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** 在现有共享场景加入权威炸弹混战、demo 幂等结算、PostgreSQL 战绩、Redis 胜场榜和 Godot 展示。

**Architecture:** `scene-server` 维护战斗状态并产生待确认结果；所有 demo 实例轮询同一内部 RPC，在 PostgreSQL 按对局 ID 幂等保存并回执。排行榜以 PostgreSQL 为权威，Redis 缓存同区服前十名并可重建；Godot 只发送输入和绘制快照。

**Tech Stack:** Go、protobuf/gRPC、pgx/PostgreSQL、go-redis、策划 CSV/gamegen、Godot 4 GDScript。

**Spec:** [共享场景炸弹混战设计](../specs/2026-10-19-bomb-battle-design.md)

## Global Constraints

- 规则默认值：引信 3000 ms、同时最多 4 枚、每弹伤害 10、初始血量 100；地图 1024×768，格宽 64 像素。
- 爆炸横纵贯穿边界、宽 64 像素；包括自伤；同 Tick 到期炸弹先统一伤害后判断胜负。
- 主动离开或超时掉线不触发胜负；至少两人在场才开局；赛后展示 3 秒自动重开。
- scene-server 不连接数据库或 Redis；确认落库前不得向客户端发布胜利。
- 新增或实质修改的 Go 类型、导出函数、协议字段与关键边界加中文注释；Godot 复杂状态逻辑也加中文注释。
- 不手工修改 `gen/`；修改源 schema、CSV、proto、SQL 后运行项目现有生成命令。
- 当前目录没有 `.git`；实施时记录验证输出，不执行 Git 提交。若执行环境变为 Git 仓库，再按任务边界提交。

## Review Focus

1. 放弹响应丢失并重试同一序号：只存在一枚炸弹、名额不重复占用（任务 2）。
2. 两枚炸弹同 Tick 杀死最后所有玩家：只产生一次平局结果、无人加胜场（任务 2、4）。
3. 爆炸后所有客户端离场：无本地订阅时 demo 仍抓取待确认结果（任务 5）。
4. PostgreSQL 已提交但 ACK 丢失：重复处理同一 `battle_id` 不加第二次胜场（任务 4、5）。
5. Redis 丢键、更新失败和旧回填并发：榜单来自 PostgreSQL，旧修订不能覆盖新缓存（任务 6）。

---

## 文件与职责

| 文件 | 职责 |
|---|---|
| `examples/demo/configs/schema/game.json`、`configs/source/BattleRules.csv` | 战斗规则源表；生成 `gen/tables` 和发布包。 |
| `examples/demo/api/client/v1/scene.proto`、`api/internal/v1/scene.proto` | 客户端及内部 RPC 契约；由现有命令生成器生成路由。 |
| `examples/demo/internal/battle/types.go` | 结算与排行榜跨包值类型和校验。 |
| `examples/demo/internal/scene/world.go`、`battle.go` | 成员生命周期、权威对局、炸弹与结果状态。 |
| `examples/demo/internal/scenerpc/server.go` | 内部 RPC 的认证服务端和客户端。 |
| `examples/demo/internal/storage/postgres/migrations/007_battle.sql`、`battle.go` | 幂等结果事务、胜场汇总和排行榜查询。 |
| `examples/demo/internal/app/scene.go`、`battle.go` | 已认证玩家请求转发、全局结果轮询与 ACK。 |
| `examples/demo/internal/leaderboard/cache.go` | Redis 榜单缓存、修订比较和 PG 回退。 |
| `examples/demo/internal/game/scene/` | 放弹与排行榜无状态命令处理。 |
| `examples/demo/clients/godot/scripts/` | 协议编码、状态应用、输入与绘制。 |

## Task 1：配置和协议契约

**Files:** Modify `configs/schema/game.json`, `api/client/v1/scene.proto`, `api/internal/v1/scene.proto`; create `configs/source/BattleRules.csv`; generated outputs in `gen/tables/`, `gen/client/v1/`, `gen/scene/v1/`, `internal/game/`.

**Interfaces:** `BattleRules` 表仅有 `ID=1,FuseMs=3000,MaxBombs=4,Damage=10,InitialHP=100`。客户端新增命令 `1009006 ScenePlaceBomb(membership,input_sequence)`；内部 RPC 新增 `PlaceBomb`、`PendingResults(limit)`、`AckResult(realm_id,battle_id)`。`SceneSnapshot` 增加规则、阶段、炸弹、爆炸和已确认结果；`ScenePlayer` 增加 HP 与参战标志。内部待确认结果含 realm/battle ID、配置版本、开始结束时间、胜者 ID 与参与者最终结果。排行榜命令留给任务 6 生成，避免未实现的 handler 阻断前序包编译。

- [ ] 写配置加载与协议兼容测试：断言默认四个值、非法值拒绝、旧快照字段仍可解码、新字段编号不冲突。
- [ ] 执行 `GOWORK=off go test ./gen/tables ./internal/scene`（在 `examples/demo`），确认新测试先失败。
- [ ] 修改 schema、CSV 和 proto；执行根目录 `make generate-config generate-protocol generate-internal-protocol`，只通过生成器更新 `gen/` 与路由。
- [ ] 执行根目录 `make check-generated`，并执行 `GOWORK=off go test ./gen/tables ./internal/scene`。

## Task 2：权威世界与爆炸

**Files:** Modify `internal/scene/world.go`, `world_test.go`; create `internal/scene/battle.go`, `battle_test.go`; modify `cmd/scene-server/main.go`。

**Interfaces:** `scene.Rules{Fuse time.Duration, MaxBombs int, Damage int, InitialHP int, ConfigVersion string}`；`scene.Options` 增加 `Rules`，零值沿用生成表 ID=1 的默认规则以保持现有测试兼容；`World.PlaceBombContext(ctx,*scenev1.PlaceBombRequest,time.Time)`、`PendingResultsContext(ctx,limit)`、`AckResultContext(ctx,realm,battleID,now)`。场景启动从生成表 ID=1 构造并验证 `Rules`，本局固定规则值。

- [ ] 写失败测试：双人开局不同出生格；3 秒到期前后；十字宽 64、四边命中、自伤；每弹一次与多弹叠加；第 5 弹拒绝、同序号重放不重复；死亡禁操作；跨区服隔离；全灭平局；离开不记胜；结果确认后 3 秒满血重开；待确认结果在无人订阅时保留。
- [ ] 执行 `GOWORK=off go test ./internal/scene -run 'TestBattle|TestBomb' -count=1`，确认测试因缺实现失败。
- [ ] 实现对局、炸弹、快照和结果状态；沿用 `World` 的可取消单令牌准入，Tick 对同一时刻到期炸弹统一结算；玩家离场清理炸弹，待确认结果不随空场景删除。
- [ ] 执行 `GOWORK=off go test ./internal/scene -count=1` 和 `GOWORK=off go test -race ./internal/scene`。

## Task 3：内部 RPC 与客户端放弹通路

**Files:** Modify `internal/scenerpc/server.go`, `server_test.go`, `internal/app/scene.go`, `internal/app/scene_test.go`, `internal/game/scene/gateway.go`, `handlers_test.go`; create `internal/game/scene/sceneplacebomb_handler.go`。

**Interfaces:** `sceneClient` 增加 `PlaceBomb`、`PendingResults`、`AckResult`；`sceneRuntime.PlaceBomb(ctx,identity,*gamev1.ScenePlaceBombRequest)` 使用可信身份和本地 membership 检查；放弹请求序号由客户端递增，世界再防重放。

- [ ] 写失败测试：无认证／旧 membership／过期身份拒绝；合法请求进入世界；RPC 超时与取消不产生迟到放弹；内部待确认结果和 ACK 只能经现有 loopback Bearer 门禁访问。
- [ ] 执行 `GOWORK=off go test ./internal/scenerpc ./internal/app ./internal/game/scene -run 'Test.*(Bomb|Result)' -count=1`，确认测试先失败。
- [ ] 补齐 RPC 服务端／客户端和 app gateway；实现放弹 handler；更新测试假客户端以满足新接口。
- [ ] 执行 `GOWORK=off go test ./internal/scenerpc ./internal/app ./internal/game/scene -count=1`。

## Task 4：PostgreSQL 战绩和幂等性

**Files:** Create `internal/battle/types.go`, `internal/storage/postgres/migrations/007_battle.sql`, `internal/storage/postgres/battle.go`, `battle_test.go`; modify `internal/storage/postgres/queries/game.sql` and由 sqlc 生成的 `dbgen/`。

**Interfaces:** `battle.Result{RealmID,BattleID,ConfigVersion,StartedAt,EndedAt,WinnerID,Players}`；`battle.WinEntry{PlayerID,Wins}`；`postgres.NewBattleStore(db Database) *BattleStore`；`(*BattleStore).SaveBattleResult(ctx context.Context, result battle.Result) (firstCommit bool, revision int64, err error)`、`LeaderboardRevision(ctx context.Context, realmID uint32) (int64,error)`、`TopWins(ctx context.Context, realmID uint32, limit int) (revision int64, rows []battle.WinEntry, err error)`。结果、参与者、胜场与区服修订号处于同一事务；相同 `(realm_id,battle_id)` 重放返回既有修订号。

- [ ] 写真实 PostgreSQL 测试：胜者仅加一次、平局不加、并发重复提交、提交后响应丢失重放、不同区服隔离、非法结果整笔回滚、胜场倒序及 ID 升序。
- [ ] 在设置真实 `GAME_TEST_DATABASE_URL` 的环境中执行 `GOWORK=off go test ./internal/storage/postgres -run TestBattle -count=1`，确认新测试先失败；没有测试库时记录未运行，继续单元实现。
- [ ] 新增前向迁移与查询；实现事务、值校验和结果未知语义；执行根目录 `make generate-storage`，不修改历史迁移。
- [ ] 执行 `GOWORK=off go test ./internal/storage/postgres -count=1`；有测试库时再次运行 `TestBattle`。

## Task 5：结果轮询、持久化和确认

**Files:** Create `internal/app/battle.go`, `internal/app/battle_test.go`; modify `internal/app/app.go`, `internal/app/scene.go`。

**Interfaces:** `sceneRuntime` 的后台循环每 100 ms 调用 `PendingResults(limit=64)`，不依赖订阅表；每条结果调用任务 4 的 `SaveBattleResult`，确认已提交后调用 `AckResult`。数据库失败保留结果并在下一轮重试；ACK 失败重试同一对局 ID。

- [ ] 写失败测试：无订阅仍抓取；两个 demo 实例并发处理只记一次胜场；PG 失败不 ACK；PG 已提交但 ACK 丢失后重试；ACK 前客户端快照没有已确认胜利；关闭时轮询停止。
- [ ] 执行 `GOWORK=off go test ./internal/app -run TestBattleSettlement -count=1`，确认测试先失败。
- [ ] 将存储接口注入 scene runtime，补轮询、结果转换和 ACK；避免在 `World` 锁内进行网络或数据库调用。
- [ ] 执行 `GOWORK=off go test ./internal/app -count=1` 和 `GOWORK=off go test -race ./internal/app -run TestBattleSettlement -count=1`。

## Task 6：Redis 排行榜与查询命令

**Files:** Create `internal/leaderboard/cache.go`, `cache_test.go`, `internal/game/scene/sceneleaderboard_handler.go`; modify `api/client/v1/scene.proto`, `internal/platform/config/config.go`, `scene.go`, `internal/app/app.go`, `internal/game/scene/gateway.go`, `handlers_test.go`, `.env.example`；生成 `gen/client/v1/` 和场景路由。

**Interfaces:** 客户端命令 `1009007 SceneLeaderboard()` 返回前十名；`leaderboard.Source` 包含 `LeaderboardRevision(context.Context,uint32) (int64,error)` 与 `TopWins(context.Context,uint32,int) (int64,[]battle.WinEntry,error)`；`leaderboard.New(source Source, cache redis.UniversalClient, namespace string) (*Service,error)`；`(*Service).Top(ctx context.Context, realmID uint32) ([]battle.WinEntry,error)`。Redis 存 `{revision,entries}`，回填以 Lua 原子比较修订号；每次读取从 PG 取得修订号，缓存缺失／不一致时读取 PG 榜单。客户端命令从可信登录身份获取 realm ID，不接受任意区服参数。无 Redis 连接时仍从 PG 返回。

- [ ] 写失败测试：空榜、同胜场稳定排序、Redis 丢键与不可用回退、旧修订回填不能覆盖新值、多个区服和命名空间隔离、查询不能越区服。
- [ ] 执行 `GOWORK=off go test ./internal/leaderboard ./internal/game/scene -run 'Test.*Leaderboard' -count=1`，确认测试先失败。
- [ ] 在 `scene.proto` 增加排行榜命令并执行根目录 `make generate-protocol`；实现缓存、配置校验与 handler；结算成功后尽力刷新缓存，失败不影响 PostgreSQL 提交。
- [ ] 执行 `GOWORK=off go test ./internal/leaderboard ./internal/game/scene ./internal/platform/config -count=1`。

## Task 7：Godot 客户端与使用文档

**Files:** Modify `clients/godot/scripts/scene_protocol.gd`, `scene_connection.gd`, `scene_state.gd`, `scene_view.gd`, `main.gd`; modify `clients/godot/tests/protocol_test.gd`, `state_test.gd`, `connection_test.gd`; modify `docs/共享场景与Godot客户端指南.md`, `examples/demo/README.md`。

**Interfaces:** 空格仅在本局存活且已进入场景时发送 `ScenePlaceBomb`；请求序号独立递增。快照绘制 64 像素十字、炸弹倒计时、血量和阶段；榜单查询显示同区服前十名。场景实例变化清除旧战斗状态，旧版本推送不回退数据。

- [ ] 写 Godot 失败测试：放弹编码／响应解码、扩展快照字段、旧版本不回退血量、断线清状态、榜单解码和 UI 状态切换。
- [ ] 执行 `GODOT=/Applications/Godot.app/Contents/MacOS/Godot examples/demo/clients/godot/tests/run_headless.sh`，确认新测试先失败。
- [ ] 实现输入、协议解析、状态应用与绘制；更新中文使用说明、配置项和本机验收步骤。
- [ ] 再运行 Godot 无窗口测试；从根目录执行 `make check build`，修复生成物或编译问题。
- [ ] 有 PostgreSQL、Redis、etcd 可用时执行 `make test-scene` 并以双 Godot 客户端验证放弹、结算、重开、Redis 清空后恢复；记录缺失依赖及未验证项。

## 执行与验收

按 Task 1→7 顺序由 Luna 子智能体实施代码与测试；主会话检查阶段结果，最后交 Sol 子智能体按规格、项目注释约定和实际测试输出审查。Sol 发现问题时交回原 Luna 修复，再由 Sol 复审。`AGENTS.md` 指定的 Luna／Sol 模型和 medium 推理级别必须在创建子智能体时显式设置。
