# 玩家内部命令任务 8 独立审查

日期：2026-10-17

## 结论

**限定复审通过，原 P1 已关闭。** 配置、可选依赖、共享 RPC 装配及实际执行退出后再关资源的主体实现符合任务 8。命令启用时最终核心停机已使用独立有效的 context，调用方原有预算仅约束等待；新增回归验证超时后仍保存、保存期间续租以及保存后释放归属。下文保留原问题与审查范围，另记录一项不阻塞本次产品验收的测试健壮性问题。

本次只读审查实现与任务检查点，对照 `/private/tmp/game-playercmd-task8-before` 检查增量；未初始化 Git，未修改实现。已阅读任务报告中的 Demo race、核心 race 与专用真实 Redis 验证证据，未重复运行全套测试。

## 已关闭的修复

### P1（已关闭）：命令排空超过调用方预算后，最终保存继承已经到期的 context

位置：`examples/demo/internal/app/app.go:210–228`，以及调用到的 `server/server.go`、`player/writeback.go`。

`App.Shutdown` 在提交或 worker 排空超时后，正确地用 `context.Background()` 等待实际执行退出；但随后仍将原调用方 `ctx` 交给 `a.Server.Shutdown(ctx)`。如果命令执行或提交跨过该预算，此时 context 已到期，核心最后调用的 `FlushAll(ctx)` 在进入保存循环前即可返回错误，随后停止续租、释放 owner 并关闭数据库。已成功执行、ACK、仅 Deferred 发布的状态因此没有获得最终保存尝试。调用方停止等待不代表请求强制退出，不能隐式把后续后台收尾变成放弃保存。

修复要求：命令启用时，后台排空完成后的核心停机使用独立且有效的收尾 context；调用方仍由 App 最外层 select 按原预算返回，并保留此前排空错误。`FlushAll` 已有每玩家 writeback 超时，不需要把调用方已到期的 context 继续传下去。续租必须持续至实际保存尝试结束，完成后再释放归属和连接。可保留命令禁用时原有行为。

原回归缺口：此前 `TestCommandsShutdownKeepsLeaseUntilFlush` 用 Background 调用停机，未覆盖跨调用方截止时间的路径。

复审结果：`App.Shutdown` 仅在命令启用时使用 Background 调用核心 Shutdown，原调用方依旧由外层 select 按截止时间返回，已记录的提交/worker 排空错误继续参与最终结果。更新后的 `TestCommandsShutdownKeepsLeaseUntilFlush` 阻塞 worker 跨过 25 ms 调用方预算，验证调用方返回 DeadlineExceeded、worker 未退出时尚未进入保存；释放 worker 后检查 FlushAll 的 context 有效、保存阻塞期间续租增加且 owner 未释放，最后才释放保存并检查 owner 已释放、App.closed 关闭。

独立定向验证（允许测试绑定本机临时端口）通过：

```text
GOCACHE=/private/tmp/game-playercmd-go-cache go test -count=1 -race -v -timeout 15s -run '^TestCommandsShutdownKeepsLeaseUntilFlush$' ./internal/app
--- PASS: TestCommandsShutdownKeepsLeaseUntilFlush (0.05s)
ok example.local/demo/internal/app 1.609s
```

未重复全套 race 测试；本次限定复审未发现修复引入新的产品问题。

## 已确认符合的主要边界

- 命令默认关闭，禁用路径在构造 Redis 客户端前返回；启用依赖由完整 Config.Validate 联合检查，不回显 Redis URI 或密码。
- 命令复用玩家 Service、PostgreSQL owner、etcd Directory 与内部 gRPC listener；命令方法只在启用时加入冻结白名单，共享字节和读取/执行预算能容纳推送与命令。
- Redis 构造禁用自动重试并开启 ContextTimeoutEnabled；初始 Ping/消费组初始化失败均释放客户端；Redis 故障没有隐式内存降级。
- 启动按内部 listener/目录、核心服务与 owner 续租循环、worker 排列。App 单向启动状态和 startDone 屏障处理 Shutdown-before-Start 及并发启动收尾。
- 停机先 StopSubmissions 和 worker StopAdmission，再等实际提交与任务返回；超时后继续后台等待。共享 gRPC 停止收流后，命令 Handler.Drain 等待接纳的 Receiver 调用，核心还会排空实际 actor。
- 核心 Done 之后才关闭目录、RPC 客户端、Redis 和数据库；HTTP 在途统计请求亦纳入核心退出等待。部分构造失败释放命令拥有资源、push 拥有资源和数据库，借用资源不重复关闭。

## 统计语义与验证限制

- `queued` 是工作 Stream 的 XLEN，包含未 ACK 的 pending，不是“尚未领取条数”；`failed` 是当前失败 Stream 长度，不能当作进程累计失败数。
- `oldest_pending_ms` 当前使用最小 pending Stream ID 的 Redis 入队时间计算任务年龄，不是 XPENDING 的 idle 时间，也不是消息 CreatedAt 所代表的业务发生时间。实施报告现已明确该语义。
- accepted/result_unknown/busy 是当前进程观察到的 Submit 结果计数；result_unknown 不覆盖 worker/RPC 的全部未知执行结果。跨 Redis 命令读取的快照也不保证原子一致。
- 去重命中没有伪造数值，`deduplication_metric_available=false` 已明确；worker 重试/错误分类等尚无真实指标来源，任务报告已经披露，后续观测扩展应继续如实标注。
- 当前测试没有真实 PostgreSQL、etcd、Redis 联合启动及关闭验证；报告已明确这一限制。部分启动失败测试目前仅直接测试 commandRuntime.start 返回错误，不能单独证明完整 App 的逆序释放；本次同时通过源码核对释放链路。

## 次要项：测试 stub 在启动失败时应允许未启动 Drain

新增 timeoutWorkerStub.Drain 无论 Start 是否成功均等待 release。如果环境禁止本机监听，核心 Start 失败后 App.Start 会调用 Background Shutdown，测试就停在 stub.Drain，无法及时显示真正的端口错误。受限环境复验以 `-timeout 15s` 确认堆栈：`App.Start → App.Shutdown → commandRuntime.drain → timeoutWorkerStub.Drain`；允许本机监听后上述定向 race 立即通过。

真实 Worker 的未启动 Drain 会直接返回，产品没有同一问题。按最终验收安排后续改善 stub 的未启动处理和异常清理，避免测试环境错误表现为长时间挂起；此项不扩大当前产品修复循环。
