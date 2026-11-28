# 任务 7：内部命令 gRPC 协议与适配报告

## 实施内容

- 在 `framework.proto` 新增版本 1 的 `PlayerCommandService.Execute`、完整稳定命令信封和独立结果枚举。`PLAYER_COMMAND_STATUS_UNSPECIFIED` 为零值，`APPLIED` 为非零值；既有 `PushService` 字段与方法定义未改。
- 新增 `playercmd/rpc` 客户端、服务端和状态映射。客户端复用 `notification/rpc.ValidateAddress`、TLS 证书校验和有限节点连接缓存；TLS 最低版本为 1.2，连接禁用 gRPC 策略重试/hedging，不做应用层重投。连接中断或无有效响应映射为 `ErrResultUnknown`，未知状态映射为 `ErrUnavailable`，客户端只收到稳定错误分类。
- 服务端验证共享内部 bearer 凭据、版本、信封、归属和正文总字节数；接收器错误转换为稳定结果，不返回内部错误文本。接收器超时、取消或 panic 归为 `ResultUnknown`。
- 为任务 8 的停机顺序提供可持有 `Handler`：`NewHandler`、`Handler.Register`、`StopAdmission` 和可重入 `Drain`。停止接纳与 `WaitGroup.Add` 在同一锁下线性化；Drain 只在已接纳 Receiver 实际退出后完成。保留包级 `Register` 便捷入口。
- `notification/rpc.Handler.NewServerWithMethods` 在创建 shared server 时构造不可变方法白名单，固定允许 Push，并仅接受显式列出的标准方法名。tap 仍先认证，再拒绝未知方法，最后设置已有超时；未列入的方法不会开放。
- 新增测试覆盖空/未知响应、回复丢失、认证、未知版本与超限正文、状态分类、TLS、连接上限、并发 Close、Receiver 阻塞期间 Drain 超时与重入，以及真实共享 server 上的方法白名单和正文读取前鉴权。

## TDD 与验证

- 先写 RPC 行为测试并运行；最初因新增 API 尚不存在而编译失败。随后逐项实现，再运行行为测试通过。
- `GOCACHE=/private/tmp/game-playercmd-go-cache go test -race ./playercmd/rpc ./notification/rpc ./wire -count=1`：通过。测试需绑定 `127.0.0.1` 动态端口，使用获准的本机测试权限。
- 主机默认 `/opt/homebrew/bin/protoc` 为 36.2，首次生成与检查在仓库固定版本校验处停止；随后发现 `/private/tmp/game-protoc-35/bin/protoc`，确认其版本为 `libprotoc 35.0`，未修改或绕过仓库版本检查。
- `PATH="/Users/luguanlin/GolandProjects/game/bin:$PATH" GOCACHE=/private/tmp/game-playercmd-go-cache make generate-protocol PROTOC=/private/tmp/game-protoc-35/bin/protoc`：通过，framework、Demo 与 minimal 协议均由生成器更新。
- `PATH="/Users/luguanlin/GolandProjects/game/bin:$PATH" GOCACHE=/private/tmp/game-playercmd-go-cache make check-generated PROTOC=/private/tmp/game-protoc-35/bin/protoc`：通过；gamegen、modelgen、三个 module 的协议一致性及 sqlc diff 均通过。
- 审查修复 round 1：`NewClient` 仅在未指定时设置 TLS 1.2 最低版本，保留显式 TLS 1.3；显式低于 TLS 1.2 仍拒绝。先运行 `TestCommandRPCTLSMinimumVersionIsPreserved`，修复前失败并观察到配置被从 `0x304` 降为 `0x303`；修复后 TLS 1.3-only 客户端无法连接 TLS 1.2-only 服务端，测试通过。
- 补足 shared server 覆盖：headers-only 的未认证 Execute 立即返回 `Unauthenticated`；已认证但不发送正文在服务端读取预算后返回 `DeadlineExceeded`；另验证命令服务虽已注册、但 Execute 未加入 allowlist 时仍由 tap 返回 `Unimplemented` 且不触达 Receiver。
- 修复与补测后重新运行 `GOCACHE=/private/tmp/game-playercmd-go-cache go test -race ./playercmd/rpc ./notification/rpc ./wire -count=1`：通过。
- 当前目录没有 Git 仓库，未初始化、未提交。以 `/private/tmp/game-playercmd-task7-before` 中的 `notification/rpc/server.go` 与 `framework.proto` 快照核对了本任务差异。

## 检查点与限制

- 生成产物均由固定 `libprotoc 35.0`、项目 protoc 插件及 `make generate-protocol` 更新；一致性检查通过。
- shared server 与命令 Handler 都校验同一配置的内部 bearer key；若任务 8 传入不同 key，tap 或服务处理器会拒绝命令请求。
- 未运行数据库、Redis 或完整项目集成测试；这些不属于本任务范围。
