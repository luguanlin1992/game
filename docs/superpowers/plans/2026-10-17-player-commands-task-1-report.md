# 玩家内部命令任务 1 检查点

日期：2026-10-17  
范围：信封、错误、注册表、操作去重、来源与一次性提交 scope、客户端命令编号保留。

## 完成内容

- 新增 `playercmd/message.go`、`errors.go`、`registry.go`、`scope.go` 及对应单元测试。
- `Message`、`Delivery`、`Receipt`、`Sender` 和 `Receiver` 建立内部命令契约；错误分类包含 Disabled、Invalid、Conflict、NotFound、StaleOwner、Busy、Draining、Unavailable、ResultUnknown 与 BusinessRejected。
- `Operation` 使用固定宽度身份字段和长度前缀原始操作 ID 派生 SHA-256 十六进制存储键；摘要覆盖版本、来源、目标、命令、派生键和正文，不含 `CreatedAt`。输入正文须已按 protobuf 类型规范化。`Registry.Prepare` 通过注册类型解码后 deterministic marshal，再调用 `Operation`，所以执行路径能将不同字段编码顺序的等价 protobuf 归一为同一摘要。
- `Registry` 冻结后并发只读，拒绝重复编号、重复 protobuf 类型、错误版本、身份、命令区间、载荷类型与超限正文。`Prepare` 只生成 `dispatch.Prepared` 闭包，不执行 handler；成功返回固定空结果，设置 `Mode: Write`、`RetainsState: false`，供后续玩家 Store 工作副本以 Deferred 策略执行。
- `Scope` 每个 handler 请求最多收集一条命令；使用确定性 protobuf 编码并复制正文，封存后拒绝追加，失败封存丢弃效果并清除收集正文。`WithSource`/`Source` 独立于提交 scope，便于内部 handler 读取可信来源而不具备链式提交能力；`DeferSubmit` 还校验 context 来源与 scope 来源一致。`WithSource` 仅应由认证后的框架边界调用。
- 内部命令编号采用经主会话裁定的 `0x70000000..0x7fffffff`，避免超出当前 Store/数据库正整数命令字段范围。`dispatch.Router` 所有注册模式统一拒绝 `>= 0x70000000`。

## 修改文件

- `dispatch/router.go`
- `dispatch/router_test.go`
- `playercmd/errors.go`
- `playercmd/message.go`
- `playercmd/message_test.go`
- `playercmd/registry.go`
- `playercmd/registry_test.go`
- `playercmd/scope.go`
- `playercmd/scope_test.go`
- `docs/superpowers/plans/2026-10-17-player-commands-task-1-report.md`

## 验证

先添加失败测试并执行 `go test ./playercmd ./dispatch`：`playercmd` 因新接口缺失而编译失败，dispatch 原测试通过，符合预期红测。实现后测试先暴露了空 protobuf 消息会忽略未知 wire 字段；测试改为向字符串字段提供无效 UTF-8 字节，避免误把 protobuf 允许的未知字段当作错误类型拒绝。

最终执行：

```text
GOCACHE=/private/tmp/game-playercmd-go-cache go test -race ./playercmd ./dispatch
ok  game.local/server/playercmd
ok  game.local/server/dispatch
```

本目录没有 `.git`，`git status --short` 返回 `fatal: not a git repository`；未初始化仓库，也未提交。Go 默认缓存不可写，因此测试使用了 `/private/tmp/game-playercmd-go-cache`。

## 接口约束与剩余边界

独立的 `Operation(Message)` 不含 protobuf descriptor，无法安全识别任意 `bytes` 字段是否为嵌套消息，也不能自行归一 oneof、map 等类型语义。因此它要求调用者传入已规范化的 `Body`；注册表具备类型信息并在执行去重前完成 deterministic marshal。不要对来自未注册或未解码正文直接调用 `Operation` 并假设任意 protobuf wire 编码差异均已归一。

`WithSource` 通过 API 约定只供框架认证边界使用；后续装配必须从已验证会话注入身份，不能让客户端提供的玩家 ID 直接成为该 context 值。Redis、actor、归属路由及 Deferred 提交属于后续任务，本检查点未实现这些行为。
