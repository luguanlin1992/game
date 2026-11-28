# 任务 7 独立审查

日期：2026-10-17

最终结论：**通过。原 P2 已在 fix round 1 修复并复审关闭；本轮修复与新增测试范围未发现新的阻塞问题。** 未修改实现、测试或生成文件；当前无 Git，按任务 7 的改前文件快照审查。

## 已关闭 P2：保留调用方更高的 TLS 最低版本

位置：`playercmd/rpc/client.go:65`。

首轮实现的 `NewClient` 克隆调用方的 TLS 配置并拒绝低于 TLS 1.2 的显式配置，但随后无条件设置 `opts.TLS.MinVersion = tls.VersionTLS12`。调用方要求 TLS 1.3 时，实际连接允许 TLS 1.2，静默弱化其安全策略。既有 notification 客户端会保留传入的更高下限，因此这也不符合任务 7 的“不复制弱化认证”要求。

仅在 `/private/tmp/game-playercmd-rpc-tls-policy-probe.go` 写入外部探针，调用公开构造函数并只读检查内部克隆的配置；未改动项目代码。命令 `GOCACHE=/private/tmp/game-playercmd-go-cache go run /private/tmp/game-playercmd-rpc-tls-policy-probe.go` 退出码为 0，输出：

```text
requested minimum=0x304 stored minimum=0x303 caller minimum=0x304
```

其中 `0x304` 为 TLS 1.3，`0x303` 为 TLS 1.2。原审查要求原 Luna 实施者仅在未指定最低版本时补 TLS 1.2 默认值，保留调用方已经指定的更高下限，并增加 TLS 1.3-only 客户端不能连接 TLS 1.2-only 服务端的回归。构造函数继续拒绝显式低于 TLS 1.2 的配置也符合本任务要求。修复结果见下方 fix round 1 复审。

## 已核对的规格与边界

- `framework.proto` 与改前快照的差异仅为追加独立命令消息、枚举和服务；Push 的字段、编号、枚举与方法未改变。命令协议版本为 1，`UNSPECIFIED=0`、`APPLIED=1`；生成服务方法与消息字段对应源协议。
- 客户端只有收到版本正确的 `APPLIED` 才返回成功；空响应/未知版本返回 ResultUnknown，未识别状态含零值状态返回 Unavailable。服务端将已知错误转为固定枚举，不传回内部错误文本；超时、取消、panic 返回结果未知。
- 服务端先检查独立 bearer 凭据，随后限制并发、完整 protobuf 大小、版本、身份、命令编号、操作 ID 和预期 owner；无效请求不会进入 Receiver。正文由服务端复制后传递，避免保留请求缓冲的资源所有权歧义。
- 地址复用 `notification/rpc.ValidateAddress`：只允许明确 IP 与有效端口，禁止用户信息、路径、query、fragment；跨主机必须 HTTPS。证书校验不可跳过。除上述最低版本降级问题外，未发现新增明文跨主机或解析器重定向路径。
- 节点缓存有明确上限；同一节点地址变化时只替换空闲连接，缓存满时只淘汰无在途引用的连接，无空闲项返回 Busy。缓存、引用数与 Close 受同一互斥锁保护；Close 后拒绝新借用，已有 release 引用旧 entry 也不会访问已删除 map 项。
- 客户端只发起一次 Execute，不做应用重投；禁止 service config 与策略重试/hedging。传输错误（认证失败单独分类）与确认丢失返回 ResultUnknown，原始信封操作 ID 不变。gRPC 未交付应用时的透明重试属于既有框架传输行为，不等于应用重投。
- `notification/rpc.Handler.NewServerWithMethods` 在构造时复制方法名进入私有 map，返回后没有可变白名单入口。Push 固定允许，其他方法必须显式列出；tap 保留正文读取前认证、精确方法匹配、超时设置的顺序。未发现放开所有服务或绕过 tap 的实现。
- 命令 `Handler.StopAdmission` 与接纳路径的 `wg.Add` 使用同一把锁：一旦停止，后续请求不能增加工作。Receiver 同步调用，完成后才执行 `wg.Done`；`Drain` 等待真实 Receiver 退出，超时后可重入。注册与停止也共用锁，停止后不能迟到注册。任务 8 应持有 Handler 并等待 Drain 成功，再释放 Receiver 借用的资源。

## 首轮非阻塞的测试覆盖建议（已补测）

`TestSharedServerAllowsOnlyFrozenMethodsBeforeBodyRead` 使用完整 unary 请求；未认证请求即使直到 Handler 才被拒绝，该测试也可能通过。其未知方法没有注册，即使 tap 放宽方法，gRPC 默认也会返回 Unimplemented。因此该测试尚不能独立锁定“命令扩展仍在正文前认证”以及“已注册但未显式允许的方法仍被 tap 拒绝”两项保证。

首轮建议补充共享 server 上的 Execute headers-only 认证/读取预算测试，以及默认 allowlist 下已注册 Execute 仍被拒绝的测试。原 Luna 已补充测试，复审情况见下节。现有 Push 半包测试验证通用读取预算，源码也保留正确 tap 顺序；本项作为覆盖建议，不另记产品缺陷。

## 首轮验证范围与证据

- 已阅读 task-7-brief、task-7-report、progress、确认设计相关条款，以及本任务 RPC 实现、测试、共享 server 差异、协议差异和生成的命令接口。
- 采用实施者报告中的 `go test -race ./playercmd/rpc ./notification/rpc ./wire -count=1` 及固定 `/private/tmp/game-protoc-35/bin/protoc` 的 generate/check-generated 通过证据；按派发要求未重复完整测试或生成。
- 本审查仅额外运行上述无网络、无真实凭据的定向 TLS 配置探针，明确复现最低版本降级。未运行数据库、Redis 或完整项目集成测试。
- 修复由原 Luna 子智能体完成；本报告不代改实现，也不把已有测试通过报告视为该新缺陷已修复。

## Fix round 1 复审

- `NewClient` 现在仅在克隆后的 `MinVersion == 0` 时补 TLS 1.2；显式 TLS 1.3 保持不变，显式低于 TLS 1.2 仍被拒绝。配置继续克隆，修改默认值不会改变调用方配置；连接创建时继续克隆这一已验证的配置。中文注释同步说明默认与更高下限的处理规则。原 P2 关闭。
- `TestCommandRPCTLSMinimumVersionIsPreserved` 检查构造后的 TLS 1.3 下限，并使用证书受信任、只允许 TLS 1.2 的真实 gRPC 服务端验证调用失败且 Receiver 未被触达；它针对原降级路径，且没有通过使用不受信任证书制造无关失败。
- `TestSharedServerAuthenticatesCommandHeadersBeforeBody` 只发送 Execute headers，不发送正文。未认证请求必须返回 Unauthenticated，因此可区分 tap 前置认证与正文解码后的 Handler 认证。认证正确的半包请求不会进入 Receiver。
- `TestSharedServerRejectsRegisteredCommandMethodWithoutAllowlist` 在只允许 Push 的真实 server 注册 Execute，使用合法内部认证调用，要求 Unimplemented。该方法已注册，因此本断言可排除“仅由 gRPC 未知方法默认拒绝”的首轮测试盲区。
- 保留一个非阻塞的覆盖说明：已认证 headers-only 分支同时设置客户端 1 秒截止时间，仅断言 DeadlineExceeded；如果 50 毫秒服务端读取预算被移除，客户端截止也可能产生相同状态。该分支不能单独证明服务端预算来源。可在以后改成无客户端 deadline、以外部有界 select 等待，或要求在客户端截止前收到结果；现有 Push 无客户端 deadline 半包测试与未弱化的共享 tap 实现仍提供通用预算依据。本项不影响此次 TLS 修复验收。
- 本轮独立复跑原外部 TLS 配置探针，命令 `GOCACHE=/private/tmp/game-playercmd-go-cache go run /private/tmp/game-playercmd-rpc-tls-policy-probe.go` 退出码 0，输出 `requested minimum=0x304 stored minimum=0x304 caller minimum=0x304`，确认原复现已消失。
- 已阅读更新后的实施报告：原 Luna 记录 TLS 回归 RED/GREEN 与修复后 `go test -race ./playercmd/rpc ./notification/rpc ./wire -count=1` 通过证据。本次依派发要求只复审 TLS 修改及新测试，未重复全套测试、生成或数据库/Redis 集成验证。
