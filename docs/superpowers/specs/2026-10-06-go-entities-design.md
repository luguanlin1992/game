# Go 实体与关系列持久化设计

用户目标：业务只定义 Go 实体和操作字段，不写 SQL、缓存或 Save；PostgreSQL 标量独立列，复杂字段显式 JSONB。

## 接入与范围

以 `//entity:player table=player_profiles` 标注 Go struct。字段用稳定 `json` 名称映射列；复杂字段须 `db:"jsonb"`。生成器扫描 models 下 Go 文件，生成同包 RegisterEntities 注册函数、结构快照和只增不减的 SQL 迁移。快照是工具产物，不是第二份手写定义。无运行时自动 DDL。

公共 entity 包提供类型注册、事务范围 Session、泛型 Get[T](session)。框架创建 Session 放到 state.Player.Entities，业务只 Get、修改字段。保留显式 Session 以适配现有 Store callback，不改整个调度协议。支持 Init()/Validate() 可选钩子。第一版玩家单例实体；不实现全局查询、多实体任意主键、跨请求缓存或异步定时写回。

## 持久化与失败语义

Session 按需加载并缓存当前事务的工作副本；相同类型重复获取返回同一指针。每次请求独立解码，map/slice 不跨请求共享。Flush 先验证并编码全部已加载实体，再只写有变化的实体；首次获取不存在的实体在写请求成功时插入，读请求不落盘。加载错误锁存，防止业务忽略错误后提交部分成功。Close 后 Get/Flush 拒绝访问。不得跨 goroutine 使用或保留实体指针。

通用 PostgreSQL 适配器在已有玩家行锁与归属校验之内读写独立列，不自行提交；沿用请求幂等记录与提交结果未知处理。无跨请求缓存，故失败无需修复共享缓存。未知数据库列不选择、不覆盖，新增列有零值默认，支持加列后旧代码继续写已知列。

## 演进与迁移

新增表或字段生成编号 SQL；删除、重命名、SQL 类型/标量 Go 类型/存储方式变化拒绝生成，需显式迁移设计。历史迁移不可覆盖。JSONB 内部类型变化仍是业务迁移责任，不能保证旧程序保留新增嵌套字段。

Profile 首次迁移从 game_components 的 Profile v1 回填 nickname/level/tutorial_done，拒绝不兼容版本和无效数据；保留历史源表供核查，切换后新代码只读写独立列。升级必须停止旧写入服务、运行迁移、部署新代码；不支持旧 JSONB 写入程序混跑。金币、背包原有关系表继续参与同一事务，不在本次强行迁移。

## 验证

单测覆盖注册、嵌套字段变更、无变化不写、失败锁存、只读、关闭、Init/Validate。生成器覆盖外部 module、标量/JSONB、增量迁移和破坏性变化拒绝。真实 PostgreSQL 使用临时实例和隔离 schema，覆盖回填、关系列、事务回滚、幂等、节点归属和未知提交。运行三个 module 的 test/race/vet 与生成一致性检查。
