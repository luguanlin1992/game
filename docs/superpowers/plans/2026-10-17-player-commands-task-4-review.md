# 任务 4 审查结论

日期：2026-10-17

结论：批准，未发现阻塞任务 4 验收的问题。

## 审查范围与依据

- 对照任务 4 brief、report 和已确认设计，检查 `player/submissions.go`、`options.go`、`service.go`、`submissions_test.go` 及 `playercmd/scope.go` 注释。
- 辅助检查 actor 的结果交付与取消路径、Sender 契约及既有通知测试；未修改实现，未使用 Git，未重复全量测试。

## 关键边界

- 提交 scope 仅在配置启用且 `Transient && !RetainsState` 时注入；handler 失败或 panic 不交出收集命令。默认载荷上限为 16 KiB，默认提交超时为 2 秒。
- 真实 `Sender.Submit` 只由 `Handle` 在 `CallExisting` 返回后调用；此时 handler、owner Guard 及 actor 内 admission 的 defer 已结束。阻塞入队不会占据 A 的 actor，A=B 无需等待自己的 actor 才能完成提交。
- 只有 Sender 确认成功才交出原 handler 响应。明确拒绝映射非 OK；模糊错误、超时和服务生命周期取消保守映射 `CODE_RESULT_UNKNOWN`。客户端取消导致 actor 结果未被领取时，外层不提交、不声明 Accepted。
- 已开始提交使用服务 Context 派生的超时，独立于客户端 Context。未创建后台替身提交，计数只在实际 Sender 调用返回后释放。
- `begin` 的停止检查与 `WaitGroup.Add` 受同一把锁保护；`stop` 先关闭准入再启动唯一 Wait，因此不存在 Wait 见零返回后再 Add 的窗口。Drain 超时不会伪称 Sender 已退出；再次 Drain 可继续等待。未启用配置时 Stop/Drain 安全无操作，原 `Service.Drain` 保持 actor 语义。
- 原通知仍在 actor 外按既有流程尽力发送。

## 验证证据与范围

审查时运行：

```text
GOCACHE=/private/tmp/game-playercmd-go-cache go test -race ./player -run 'TestSubmit|TestAccepted|TestHandlerFailureDiscardsSubmission|TestDrainSubmissions|TestDisabledSubmissions|TestDeferred' -count=1
ok game.local/server/player 1.414s
```

该范围验证 actor 外阻塞提交、A=B、真实接纳前不回复、明确忙碌与模糊错误、客户端取消、禁用/保留状态 scope、失败 handler 丢弃、Drain 等待并拒绝后续提交，以及既有通知回归。Read/Write scope 排除、owner Guard 释放、默认配置及超时后的未知分类通过代码路径核对；本次未新增独立测试，也未将这些静态核对表述为新增测试覆盖。
