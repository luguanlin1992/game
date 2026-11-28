# 玩家命令任务 4 检查点

日期：2026-10-17

## 完成内容

- `player.Options` 增加可选 `SubmissionOptions`；默认提交超时为 2 秒、单条载荷上限为 16 KiB。
- 仅 `Transient && !RetainsState` handler 获得一次性 `playercmd.Scope`。可信来源身份单独注入；没有提交 scope 的 handler 调用 `DeferSubmit` 会失败。
- 成功 handler 将封存命令作为 actor 结果交给 `Handle`。`Handle` 已离开 actor 后才调用真实 `Sender.Submit`，成功后返回 handler 的原响应；明确忙碌/停机/非法等错误映射为协议码，模糊错误映射为 `CODE_RESULT_UNKNOWN`。
- 提交使用 `SubmissionOptions.Context` 与超时，不继承客户端取消。handler 失败时不提交。原通知 effects 仍在 actor 返回后走原有尽力发送流程。
- 新增 `StopSubmissions` 与 `DrainSubmissions`。接纳状态锁保护停止检查及 `WaitGroup.Add`，避免 Drain 与 Add 竞争；无提交配置时两者安全无操作。
- 修正 `playercmd.Source` 注释，说明可信来源可独立于提交 scope 存在。

## 验证

- 先运行新增测试，确认因缺少 `SubmissionOptions` 与 Drain/Stop 接口而失败。
- focused 测试覆盖 actor 外阻塞入队、A=B、只有真实入队成功才返回 handler 响应、Sender 失败分类、客户端断开、禁用/保留状态 handler 禁止提交、handler 失败丢弃命令，以及 Stop/Drain 等待与拒绝新入队。
- `GOCACHE=/private/tmp/game-playercmd-go-cache go test -race ./player ./playercmd` 通过。

## 文件检查点

当前目录没有 Git 仓库，未初始化仓库。此次任务修改文件为：

- `player/submissions.go`
- `player/submissions_test.go`
- `player/options.go`
- `player/service.go`
- `playercmd/scope.go`（仅修正注释）
- `docs/superpowers/plans/2026-10-17-player-commands-task-4-report.md`
