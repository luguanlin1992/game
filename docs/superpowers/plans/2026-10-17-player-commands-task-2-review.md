# 任务 2：原子获取离线归属审查

结论：批准。未发现需要阻塞后续任务的实现问题。

本次只读审查 `ownership/activation.go`、Demo PostgreSQL `activation.go` 与 `activation_test.go`，并对照任务说明、设计、现有 `Claim`、`checkOwner`、条件释放及保存路径。未修改代码，未使用 Git，未重新执行全量测试。

## 核对结果

- `examples/demo/internal/storage/postgres/activation.go:28` 先以现有 `LockPlayer` 锁住玩家行，`:37` 再用数据库 `clock_timestamp()` 检查租约，避免锁等待时间导致过期判断失真；与登录 `Claim` 使用相同玩家行锁，没有新增多行锁顺序。
- `activation.go:42` 保护有效 owner，异节点返回携带当前 token 的 `OccupiedError`；本节点在 `:47` 复用代次并确认提交，不增加 epoch。空闲或过期分支在 `:53` 拒绝溢出，`:58` 原子增加 epoch 并设置租约。
- `activation.go:28` 只查询已有行，缺失返回 `ErrPlayerNotFound`；该路径不调用 `EnsurePlayer` 或其他创建语句。`activation_test.go:87` 检查缺失玩家行数不变。
- `activation.go:24` 开启同步提交；`:49` 与 `:65` 沿用现有 `commitError`，提交失败返回 token 和非 nil 错误，注释明确候选不能执行业务。`:207` 的未知提交测试覆盖实际提交与实际回滚，并验证迟到候选的条件清理不影响后续 owner；`ownership.go:171` 同时按 key、node、epoch 限定释放。
- `activation_test.go:169` 覆盖登录与离线获取两个先后顺序。旧 token 的保存屏障由既有 `checkOwner` 保证：`writeback.go:132` 在保存前持锁校验，`:233` 在提交前再次校验；`writeback_test.go:240` 已覆盖接管后旧缓存 Flush 被拒绝且数据未覆盖。新离线 token 采用完全相同的 node/epoch 格式及校验路径。

## 验证证据与范围

实施报告记录真实 PostgreSQL 定向测试、存储包完整测试、race 检测和根模块归属包检查通过；本次未重跑，以上为实施报告中的结果，不作为本次独立执行证据。

本次直接核对测试断言及夹具：夹具使用随机 schema；未知提交夹具分别真实 Commit/Rollback 后注入响应丢失。登录竞争新增测试采用两个顺序场景，并未自行构造重叠锁等待；结合实现共享同一行锁及现有锁等待、旧缓存保存测试，未发现由此导致的阻塞性缺口。
