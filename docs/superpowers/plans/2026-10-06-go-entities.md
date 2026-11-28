# Go 实体持久化实施计划

目标：以 Go struct 为业务定义，实现独立列映射、自动事务保存和增量迁移。
设计：[设计文档](../specs/2026-10-06-go-entities-design.md)。当前工作区无 Git，直接修改；用户已要求按方案实施，不另设审批步骤。

## 任务与接口

- [x] 1. entity/schema.go、session.go：Schema/Field、Register[T]、Registry、Session、Get[T]、Flush/Close。先写隔离、变更检测、错误/只读生命周期测试，再实现。
- [x] 2. internal/modelgen/entities.go、cmd/modelgen：解析标记 Go struct、生成 RegisterEntities 和增量 SQL/快照；保留显式 -schema 旧工具兼容；默认使用 Go 实体。测试新表、新列、删除/类型变化拒绝及外部 module。
- [x] 3. demo models/profile.go、storage/postgres/entities.go、store.go、state/player.go：接入通用 Session，迁移 Profile handler 和测试。新增历史 Profile 回填迁移，历史 SQL 不改。
- [x] 4. migrations 自动发现有序文件；生成工具接入 Makefile；文档改为 Go 实体流程。真实 DB 验证和全量回归。

## 重点审查

1. 持久化命名不得允许 SQL 注入/保留键碰撞。
2. 无变化写入不能覆盖未知列；复杂字段不能跨请求共享。
3. 加列默认值、JSONB null、时间/整数转换必须往返正确。
4. 迁移失败不得留下部分结构或覆盖已发布历史。
5. 校验、数据库读取失败、归属丢失和未知提交不能被误报成功。

## 执行记录

采用当前会话实施；测试先行。第一版只提供请求内缓存，避免未经实现的跨节点缓存一致性承诺。保存语义沿用当前同步事务。

- 实体会话、Go 生成、独立列接入已完成。旧 JSON 模型源与失效的 gen/models 产物已退出 demo；显式 -schema 的旧工具兼容仍保留。
- 测试 RED→GREEN：初始实体 API 缺失、Go 生成 CLI 缺失、真实 PG 缺少 player_profiles，均先观察失败再实现。后续边界回归覆盖自定义 JSON 编码、孤立历史文件、源码输出覆盖、64 列 PG 参数上限。
- 首次三个 module 的 test/race/vet、生成一致性已通过，DB 使用新建临时 Podman PostgreSQL 17，不连接现有业务库。
- 独立审查（entity_review）提出四项 P2；已各自复现后修复：嵌套 JSON 名称冲突、文本编解码、PG 系统列名、标量 Go 类型变化。最终回归已通过。
- Ruling: 缓存限定请求内、保留同步事务提交；未实现跨请求缓存和全局列表，以保留既有跨节点归属与幂等保证。代价是每个持久请求仍访问数据库，已在使用指南明确。
- Ruling: `Get[T](p.Entities)` 使用显式 Session，适配现有 callback，未把持久化状态隐式塞进 context；新增实体仍无需改 state.Player。

- 最终验证：设置 GAME_TEST_DATABASE_URL 指向专用临时 PostgreSQL 17，执行 `make check build` 返回 0；涵盖三个 module 的 test/race/vet、全部生成检查和二进制构建。原有 001–003 迁移校验和测试通过。未对现有业务数据库执行迁移。
- 独立审查的四项问题均有失败复现和修复后回归，没有遗留审查问题。临时数据库验证结束后停止并删除专用容器。
