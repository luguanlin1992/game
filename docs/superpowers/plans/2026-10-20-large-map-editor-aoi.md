# 大地图编辑器、AOI 与障碍交互实施计划

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** 在现有 demo 中交付最大 512×512 格的 Godot 地图编辑器、按房间加载的服务端权威地图、碰撞和可破坏障碍，以及只同步变化的 AOI。

**Architecture:** 以 JSON 二维数组作为离线交换格式，`scene-server` 加载后以紧凑格子数组保存每房间原图和局内可变图。服务端用 16×16 格区块维护 AOI，入场发送完整局部快照，之后按成员发送增量补丁；Godot 缓存区块和实体，心跳核对序号并在缺口时重同步。

**Tech Stack:** Go 1.26、protobuf/gRPC、Godot 4.6 GDScript、现有 `gamegen`/`protocolgen`。

**Spec:** `docs/superpowers/specs/2026-10-20-large-map-editor-aoi-design.md`

## Global Constraints

- 单格 64 像素；地图宽、高各为 1–512 格；JSON `version=1`，格子只允许 `0/1/2`。
- 每个房间启动时加载地图；未配置时保留旧 16×12 空地图；可破坏障碍每局开始恢复。
- 爆炸距离默认每方向 3 格，可配置 1–32 格；硬障碍截断，软障碍被炸毁并截断本次射线。
- AOI 区块为 16×16 格，关注自身及周围 3×3 区块；100ms 仅为变化合并的最短发送间隔，空闲时不推送。
- 保留旧 protobuf 字段编号与成员、房间 incarnation、场景 instance 校验；只改源 `.proto`，由项目命令生成 `gen/`。
- 新类型、导出函数、非显然状态字段和关键边界使用中文注释；文档使用中文。
- 当前工作目录没有 `.git`，实施任务以可运行检查结束；不得伪称已提交。

## Review Focus

1. 512×512 格文件、截断 JSON 和单行长度不符：加载应有界并指出错误；由任务 1 的表驱动测试覆盖。
2. 玩家沿障碍角斜向移动或靠近地图边缘：圆形不得穿墙、受阻轴可滑动；由任务 2 的移动测试覆盖。
3. 同一 Tick 多枚炸弹相邻软障碍：必须基于同一爆炸前地图计算，顺序不影响结果；由任务 3 的战斗测试覆盖。
4. AOI 边界频繁进出和实体在区块边缘移动：只发对应进入、更新、退出，不能留下幽灵实体；由任务 5 的状态机测试覆盖。
5. 丢失中间补丁或最后一条补丁、旧房间迟到推送：必须拒绝错误基准并通过快照恢复；由任务 6、7 的协议与状态测试覆盖。

## 文件职责

- `examples/demo/internal/scene/map.go`：文件加载、校验、索引与区块读取；`map_test.go` 验证格式。
- `examples/demo/internal/scene/world.go`、`battle.go`：场景状态、出生、移动碰撞、爆炸与局间恢复。
- `examples/demo/internal/scene/aoi.go`：每成员 AOI、脏状态与补丁生成；`aoi_test.go` 验证序号和边界。
- `examples/demo/internal/platform/config/scene.go`、`examples/demo/cmd/scene-server/main.go`：房间地图路径与启动加载。
- `examples/demo/api/client/v1/{game,scene}.proto`、`api/internal/v1/scene.proto`：局部快照、补丁、心跳序号和批量 AOI RPC；生成文件由 `make generate-*` 维护。
- `examples/demo/internal/app/scene.go`、`internal/scenerpc/server.go`：批量取得更新、转发、失败恢复与认证。
- `examples/demo/clients/godot/scripts/{scene_protocol,scene_state,scene_view,main}.gd`：补丁解析、缓存、重同步与跟随视图。
- `examples/demo/clients/godot/addons/map_editor/`：Godot `EditorPlugin`、面板、画布与相同 JSON 格式。
- `docs/共享场景与Godot客户端指南.md`、房间配置模板：中文配置和操作说明。

### Task 1: 地图文件契约与房间启动加载

**Files:** Create `examples/demo/internal/scene/map.go`, `map_test.go`; modify `examples/demo/internal/platform/config/scene.go`, `scene_test.go`, `examples/demo/cmd/scene-server/main.go`, `main_test.go`, `examples/demo/instances/scene-server/room.env.example`.

**Interfaces:** `type Tile uint8`，`type Map struct { Width, Height int; Tiles []Tile }`；`LoadMap(path string) (Map, error)`；`DefaultMap() Map`；`Map.Validate(minOpen int) error`；`SceneConfig.MapFile string` 对应 `GAME_SCENE_MAP_FILE`。配置为空时传默认图给 `scene.NewWorld`；路径相对 `examples/demo` 进程工作目录解析。

- [ ] 写表驱动测试：合法矩形、最大 512×512、缺失文件、损坏 JSON、超限、非整数/非法 tile、行数或行宽不符、空地少于人数上限均有确定结果；两个不同文件读出独立数据。
- [ ] 运行 `go -C examples/demo test ./internal/scene ./internal/platform/config ./cmd/scene-server -run 'TestMap|TestSceneMap' -count=1`，确认新增测试先失败。
- [ ] 实现有界读取、严格 JSON 校验和启动前加载；读出的 `Tiles` 不共享可写切片。错误包含文件路径与具体校验项，不输出配置密钥。
- [ ] 重跑同一命令，确认通过。

### Task 2: 地图边界、出生与障碍碰撞

**Files:** Modify `examples/demo/internal/scene/world.go`, `battle.go`, `world_test.go`; create `examples/demo/internal/scene/collision.go`, `collision_test.go`.

**Interfaces:** `Options.Map Map`（任务 1 已实现为值类型）；`sceneState.tiles []Tile` 为每场景局内副本；`integrateMember(m *member, tiles []Tile, mapWidth, mapHeight int, now time.Time) bool`；`collidesCircle(tiles []Tile, width, height int, x, y, radius float64) bool`。`NewWorld` 在传入零值地图时使用 `DefaultMap()`；默认地图现有单人入场坐标与移动测试应保持兼容。保留现有单房间最多 192 人配置上限，本功能不提升容量。

- [ ] 写失败测试：自定义障碍图的出生格唯一且可通行，玩家半径 12 像素不越界，轴向和斜向碰墙正确滑动，连续 Tick 不穿过 64 像素障碍，放弹落在空地格中心。
- [ ] 运行 `go -C examples/demo test ./internal/scene -run 'TestWorldMovement|TestMapCollision|TestBattleStarts' -count=1`，确认失败。
- [ ] 以原图确定可用出生格，替换固定长宽与 `spawnPoint` 假设；移动在 X/Y 轴分别求合法终点，沿用输入过期与 Tick 上限；入场、Tick、放弹使用同一张局内图。
- [ ] 重跑上述测试及 `go -C examples/demo test ./internal/scene -count=1`。

### Task 3: 可配置爆炸、障碍破坏与每局重置

**Files:** Modify `examples/demo/configs/schema/game.json`, `configs/source/BattleRules.csv`, `internal/scene/battle.go`, `battle_test.go`, `internal/scene/world.go`, `cmd/scene-server/main.go`; generated `gen/tables/` only via generator.

**Interfaces:** `Rules.BlastRange int`；策划表 `BattleRules.BlastRange` 列默认值 `3`；`blastCells(tiles []Tile, width, height, centerX, centerY, rangeCells int) (hitCells []Cell, destroyed []Cell)`；`beginBattle` 将原图复制到局内图。`Cell` 为整型格坐标；客户端规则字段在任务 4 加入，不在本任务手工改生成物。

- [ ] 写失败测试：距离 1/3/32、边界截断、硬墙保留、软墙炸毁且本次不穿透、命中与伤害只结算一次、同 Tick 多弹不依赖遍历顺序、新局恢复障碍、非法配置拒绝启动。
- [ ] 运行 `go -C examples/demo test ./internal/scene ./cmd/scene-server -run 'TestBattle|TestSceneRules' -count=1`，确认失败。
- [ ] 修改 schema/CSV，运行 `make generate-config`；在场景服务中校验 1–32，按 Tick 开始时地图计算所有爆炸，合并伤害和破坏后一次提交。
- [ ] 重跑上述测试和 `make check-generated` 中可用的配置生成检查。

### Task 4: AOI 协议源文件与兼容生成

**Files:** Modify `examples/demo/api/client/v1/game.proto`, `scene.proto`, `api/internal/v1/scene.proto`, `internal/scene/scene_compat_test.go`, `clients/godot/tools/fixture/main.go`; generated `gen/client/v1/` 与 `gen/scene/v1/` only via generator.

**Interfaces:** 旧 `SceneSnapshot` 字段 1–14 保留；追加 `map_chunks=15`、`stream_seq=16`、`blast_chunks=17`；`BattleRules.blast_range=6`。`SceneMapChunk` 包含区块 x/y、边缘宽/高、修订号和按行展开的 tile `bytes`；`SceneBlastChunk` 包含同样的区块范围和逐格 little-endian `uint64` 到期毫秒（0 表示无爆炸）。`ScenePatch` 依次定义 `instance_id=1`、`base_seq=2`、`stream_seq=3`、`chunks_entered=4`、`chunks_left=5`、`tile_changes=6`、`players_entered=7`、`players_changed=8`、`players_left=9`、`bombs_entered=10`、`bombs_left=11`、`blast_chunks_changed=12`、`battle=13`；`players_changed` 中位置、血量、参战标志用 `optional` 保留 presence，`battle` 出现时完整替换阶段、规则、战果和 battle ID。`ScenePatchPush` 绑定 membership；新增 `PUSH_SCENE_PATCH=5003`。客户端心跳请求加 `last_applied_seq`、响应加 `latest_seq`。内部新增 `ViewSnapshot(Identity,membership)` 与 `PollViews(repeated ViewRef)`，返回更新时绑定 `Identity` 与 `membership`。

- [ ] 在 `scene_compat_test.go` 和 Godot fixture 加协议测试：旧字段编号不变、补丁 round trip、可选玩家字段的 presence、未知字段可跳过、区块字节数及批量大小有界。
- [ ] 运行 `go -C examples/demo test ./internal/scene -run TestSceneSnapshotKeepsLegacyWireFields -count=1`，确认新协议断言失败。
- [ ] 只修改源 `.proto`，运行 `make generate-protocol generate-internal-protocol`；不要手工编辑 `gen/`。`SceneMapChunk` 的边缘尺寸及 tile 字节顺序须与任务 1 一致；爆炸区块保存格内绝对过期时间以便客户端本地倒计时。
- [ ] 运行协议兼容测试和 `python3 scripts/check-protocol.py`。

### Task 5: 场景服务 AOI 增量状态机

**Files:** Create `examples/demo/internal/scene/aoi.go`, `aoi_test.go`; modify `world.go`, `battle.go`, `internal/scenerpc/server.go`, `server_test.go`.

**Interfaces:** `World.ViewSnapshotContext(ctx context.Context, id *scenev1.Identity, membership string) (*gamev1.SceneSnapshot, error)` 返回完整 3×3 区块视图；`World.PollViewsContext(ctx context.Context, refs []ViewRef) ([]ViewUpdate, error)` 返回有变化成员的补丁，空闲返回空切片。`ViewRef` 含 `Identity *scenev1.Identity`、`Membership string`；`ViewUpdate` 含同样身份和成员凭据以及 `Patch *gamev1.ScenePatch`。心跳返回该成员最近已发出的 `stream_seq`。每成员状态只由 World 单令牌保护，离场或身份换代即删除。

- [ ] 写失败测试：入场含 3×3 完整图；静止一分钟连续轮询无补丁；单格破坏只发一个 tile 变化；玩家跨区块产生进入/退出；玩家位置和血量字段变化；炸弹创建/消失与爆炸过期；不同房间/成员隔离；身份换代清空旧游标。
- [ ] 运行 `go -C examples/demo test ./internal/scene ./internal/scenerpc -run 'TestAOI|TestView' -count=1`，确认失败。
- [ ] 用区块索引和脏集合生成补丁；100ms 为调用方合并频率，空闲不序列化九个区块。全量快照建立新 `stream_seq` 基准；补丁使用绝对值和独立成员序号。超过单条消息上限时使用有界全量视图，批次由调用方拆分。
- [ ] 重跑上述测试，并检查 `go -C examples/demo test ./internal/scene ./internal/scenerpc -count=1`。

### Task 6: demo 转发、失败恢复与心跳序号

**Files:** Modify `examples/demo/internal/app/scene.go`, `scene_test.go`, `internal/game/scene/scenesnapshot_handler.go`, `sceneheartbeat_handler.go`, `internal/scenerpc/server.go`, `examples/demo/internal/scene/scene_compat_test.go`.

**Interfaces:** `sceneClient.ViewSnapshot` 和 `sceneClient.PollViews` 取代客户端可见路径上的按区服完整 `Snapshot`；旧 `Snapshot` 保留供兼容/管理测试。demo 每房间一次收集订阅并拆分有界批次，只把非空补丁以 `PUSH_SCENE_PATCH` 发给对应成员；显式快照返回完整 AOI。

- [ ] 写失败测试：同房两个远隔成员收到不同补丁；无变化不调用 `send`；推送失败不删成员；旧 membership/incarnation/instance 的迟到补丁被拒；显式快照能重建完整局部状态；心跳能发现最后一条丢失补丁。
- [ ] 运行 `go -C examples/demo test ./internal/app ./internal/game/scene -run 'TestSceneAOI|TestScenePatch' -count=1`，确认失败。
- [ ] 将原快照轮询切换为 `PollViews`；复用既有房间目录与订阅校验，按 protobuf 大小拆批并限制单条推送；心跳转发最后应用序号和最近发出序号。
- [ ] 重跑上述测试与 `go -C examples/demo test ./internal/app ./internal/game/scene -count=1`。

### Task 7: Godot 协议、缓存与跟随视图

**Files:** Modify `examples/demo/clients/godot/scripts/scene_protocol.gd`, `scene_state.gd`, `scene_view.gd`, `scene_connection.gd`, `main.gd`, `tests/protocol_test.gd`, `tests/state_test.gd`, `tests/connection_test.gd`.

**Interfaces:** `DemoSceneState.apply_patch(patch: Dictionary) -> bool` 仅接受当前 instance、`patch.base_seq == self.stream_seq` 且 `patch.stream_seq > self.stream_seq` 的补丁；`apply_snapshot` 清空并重建 AOI 缓存；心跳提交 `last_applied_seq`，连续两次落后触发当前 membership 的显式快照。`SceneView` 以本地玩家插值坐标为视图中心，绘制缓存的区块、实体和爆炸格。

- [ ] 写 Godot 失败测试：Go fixture 的新消息字节往返；新/旧区块、格子更新、实体移除；中间缺口立即拒绝、末尾缺口两次心跳后重同步；旧实例推送不可污染新房间；相机中心随玩家变化。
- [ ] 运行 `examples/demo/clients/godot/tests/run_headless.sh`，确认新增断言失败。
- [ ] 实现协议解码长度上限、状态补丁应用、重同步请求和局部绘制；服务端仍是碰撞/伤害权威。
- [ ] 重跑无窗口脚本，确认所有 Godot 测试和编辑器解析检查通过。

### Task 8: Godot EditorPlugin 地图制作

**Files:** Create `examples/demo/clients/godot/addons/map_editor/plugin.cfg`, `plugin.gd`, `map_document.gd`, `map_canvas.gd`, `map_panel.gd`, `examples/demo/clients/godot/tests/map_editor_test.gd`; modify `project.godot`, `tests/run_headless.sh`.

**Interfaces:** `MapDocument.create(width: int, height: int) -> bool`、`load_json(text: String) -> bool`、`set_tile(x: int, y: int, tile: int) -> bool`、`to_json() -> String`；数据结构与任务 1 的 JSON 契约一致。面板提供尺寸输入、三画笔、橡皮、拖动/缩放、打开/保存及错误提示。

- [ ] 写 Godot 失败测试：1×1 与 512×512、三类格子、保存/重开往返、拒绝越界与非法 JSON、画布坐标经缩放平移后正确定位格子。
- [ ] 运行 `/Applications/Godot.app/Contents/MacOS/Godot --headless --path examples/demo/clients/godot --script res://tests/map_editor_test.gd`，确认失败。
- [ ] 实现 `@tool` 插件与可视交互，面板启用后可直接生成任务 1 能加载的文件；文件写入失败保持原文档状态并显示错误。
- [ ] 重跑单项和 `examples/demo/clients/godot/tests/run_headless.sh`，再用 Godot 编辑器手动检查画笔、平移、缩放与保存。

### Task 9: 集成验收与中文文档

**Files:** Modify `docs/共享场景与Godot客户端指南.md`, `examples/demo/.env.example`, `examples/demo/instances/scene-server/room-1.env.example`, `room-2.env.example`; add `examples/demo/maps/README.md` and一张小型示例 JSON 地图。

**Interfaces:** 文档说明 Godot 插件启用、JSON 格子定义、`GAME_SCENE_MAP_FILE` 相对路径、按房间配置、爆炸配置、AOI 不发空闲推送、重同步与现有双房间启动命令。

- [ ] 运行 `go -C examples/demo test ./internal/scene ./internal/scenerpc ./internal/app ./internal/platform/config ./cmd/scene-server -count=1`、`make check-generated`、`examples/demo/clients/godot/tests/run_headless.sh`，记录实际通过与环境缺失项。
- [ ] 若本机 PostgreSQL/Redis/etcd 测试环境可用，运行 `make test-scene`；核对两房间各自地图、障碍破坏与重开恢复。
- [ ] 更新中文指南和模板；示例 JSON 必须由 Godot `MapDocument` 打开且 Go `LoadMap` 接受。
- [ ] 请 Sol 子智能体独立检查设计覆盖、项目约定、生成物、测试输出和剩余风险；若有问题交回原 Luna 修复后由 Sol 复审。

## 执行说明

实施和修复由 `gpt-6-luna`、`reasoning_effort: medium`、`fork_turns: none` 的 Luna 子智能体承担；代码审查与最终验收由 `gpt-6-sol`、`reasoning_effort: medium`、`fork_turns: none` 的 Sol 子智能体承担。主会话提供本规格、此计划、接口约束和验收标准，并汇总结果。当前目录无 Git 元数据，故无法执行每任务提交；如之后提供 Git 仓库，再按任务提交。
