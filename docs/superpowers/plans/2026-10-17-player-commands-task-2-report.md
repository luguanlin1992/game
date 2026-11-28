# 任务 2：原子获取离线归属检查点

## 实现

- 新增 `ownership/activation.go`：提供 `IdleAcquirer`、`ErrOccupied`、`ErrPlayerNotFound` 和携带当前 owner token 的 `OccupiedError`。占用错误支持 `errors.Is(err, ErrOccupied)` 与 `errors.As`。
- 新增 `examples/demo/internal/storage/postgres/activation.go`：`TryAcquireIdle` 在玩家行锁内检查数据库租约时间；缺失玩家不创建行，有效 owner 不被抢占，同节点有效 owner 复用原 token；空闲或过期归属递增 epoch，并检查 epoch 溢出。写入使用同步提交；提交错误沿用 `commitError`，返回候选 token 供条件清理，但错误仍表示归属未确认。
- 新增 `examples/demo/internal/storage/postgres/activation_test.go`：覆盖两个节点竞争、缺失玩家、锁等待期间租约过期、epoch 溢出、登录 Claim 的先后竞争及提交结果未知（已提交和已回滚）场景。

## 验证

- TDD 红灯：新增测试首次编译因 `TryAcquireIdle` 和归属错误类型尚不存在而失败。
- 真实 PostgreSQL 定向集成测试：`go -C examples/demo test -count=1 ./internal/storage/postgres -run TestTryAcquireIdle` 通过。
- 真实 PostgreSQL 存储包完整测试：`go -C examples/demo test -count=1 ./internal/storage/postgres` 通过。
- 真实 PostgreSQL race 检测：`go -C examples/demo test -race -count=1 ./internal/storage/postgres` 通过。
- 根模块归属包编译：`go test ./ownership` 通过（该包目前没有独立测试）。
- 所有 Go 命令使用 `GOCACHE=/private/tmp/game-playercmd-go-cache`。数据库 URL 由 Python 从 `examples/demo/.env` 读取并仅注入测试进程；测试夹具创建、清理随机 schema，未改动应用数据。

## 文件检查点与限制

本目录没有 Git 仓库，未初始化或提交。任务文件为 `ownership/activation.go`、`examples/demo/internal/storage/postgres/activation.go`、`examples/demo/internal/storage/postgres/activation_test.go` 和本报告。

提交结果未知时返回的 token 不能用于执行业务。调用方只能把它当作候选，用带 key 与完整 token 的条件释放做清理；若归属状态尚未解决，应避免并行继续激活。`OccupiedError.Token` 是当前有效 owner，调用方应通过 `errors.As` 提取。
