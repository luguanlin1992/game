# 多 scene-server 房间实施计划

> **执行方式：** 主会话负责协调；每项代码修改由 Luna 子智能体完成，Sol 子智能体复核。按测试先行、每项通过后再进入下一项执行。

**目标：** 同一区服启动多个独立场景进程，客户端刷新房间列表并选择其中一个进入，新房间无需重启 demo 即可出现。

**架构：** scene-server 用 etcd 租约登记房间；demo 从可信登记表读取房间、按房间 ID 路由现有 RPC；Godot 客户端展示和选择房间。旧单实例路径保留。

**技术：** Go、gRPC/protobuf、etcd v3、Bash、Godot 4 GDScript。

**设计：** [多 scene-server 房间与客户端选房设计](../specs/2026-10-20-multi-scene-rooms-design.md)

## 全局约束

- 仅暴露房间 ID、名称、人数；客户端永远不能提交内部地址或密钥。
- 每个动态房间只服务配置的区服。一个玩家必须先离开当前房间才能换房。
- `gen/` 只能通过项目已有生成命令更新；新增或实质修改的关键逻辑使用中文注释。
- 原单实例配置与现有对局、结算、排行榜语义继续可用，不中断当前正在运行的服务。

## 审查重点

- 同名房间并发启动：第二进程必须失败，不能抢占已登记房间。
- 租约丢失：旧进程不得继续接受入场；过期登记不出现在刷新结果中。
- 入场结果未知与进程重启：重试不得改投别的房间或复用旧成员凭据。
- 跨房间推送与结算：晚到的旧推送不能污染当前房间；战果须回执到来源房间。
- 列表竞态：选中房间在刷新与入场之间下线时，返回明确错误并允许重新刷新。

## 任务 1：命名进程与房间登记

**文件：** `examples/demo/scripts/start-scene-server.sh`、`stop-scene-server.sh`、`examples/demo/cmd/scene-server/main.go`、`examples/demo/internal/platform/config/scene.go`、新建 `examples/demo/internal/sceneregistry/`、相关测试与配置模板。

- [ ] 写失败测试：配置拒绝空/非法房间 ID、区服、重复 ID；登记租约丢失后不再对外服务；命名脚本不覆盖默认实例。
- [ ] 运行针对性测试确认因缺少功能而失败。
- [ ] 实现命名脚本、配置加载和带租约登记；登记唯一键使用 etcd 事务，优雅退出撤销租约。
- [ ] 运行针对性测试、脚本语法检查和 `go test ./cmd/scene-server ./internal/platform/config ./internal/sceneregistry`。
- [ ] Sol 复核启动、资源所有权、租约故障和原单实例兼容性。

## 任务 2：协议与房间列表

**文件：** `examples/demo/api/client/v1/scene.proto`、`examples/demo/internal/game/scene/`、`examples/demo/internal/app/scene.go`、协议生成输出、相关测试。

- [ ] 写失败测试：当前区服只看到已登记且健康的房间；空列表、etcd 故障、非法登记值和数量上限都得到有界结果。
- [ ] 运行失败测试。
- [ ] 新增房间列表协议和 handler；从 etcd 查询后对每项执行限时认证 Health，不把内部地址传给客户端；执行 `make generate-protocol`。
- [ ] 运行生成检查和相关 Go 测试。
- [ ] Sol 复核协议兼容、鉴权与响应数据边界。

## 任务 3：按房间路由与结算

**文件：** `examples/demo/internal/app/scene.go`、`battle.go`、`examples/demo/internal/platform/config/config.go`、客户端入场协议、相关测试。

- [ ] 写失败测试：选房入场、先离开再换房、跨房间移动与推送隔离、房间消失后的恢复、同一房间重试、各房间独立结算。
- [ ] 运行失败测试。
- [ ] 将单一连接改为按房间管理的有界连接集合；订阅保存房间 ID 和启动实例 ID，所有成员 RPC 和后台循环都按订阅路由；旧模式走默认房间。
- [ ] 运行 `go test ./internal/app ./internal/game/scene ./internal/scenerpc`，再运行 demo 全套单测。
- [ ] Sol 复核并发、取消、资源清理、幂等和结算路由。

## 任务 4：Godot 刷新和选房界面

**文件：** `examples/demo/clients/godot/scripts/{main,scene_connection,scene_protocol,scene_state}.gd`、Godot 测试。

- [ ] 写失败测试：房间列表解码、空列表与刷新失败清理、选择房间入场、进入后锁定选择、离开后重新选择。
- [ ] 运行失败测试。
- [ ] 增加刷新按钮、房间下拉列表及协议编解码；进入请求只携带选定房间 ID，断线和成员失效时清理 UI 状态。房间列表请求单独设置与服务端预算匹配的超时，不沿用当前 5 秒通用超时。
- [ ] 运行 Godot headless 测试（若本机可用）及现有 Go 单测。
- [ ] Sol 复核界面状态机和旧协议兼容。

## 任务 5：文档与端到端验收

**文件：** `docs/共享场景与Godot客户端指南.md`、`examples/demo/.env.example`、`examples/demo/instances/` 模板、`examples/demo/internal/sceneacceptance/`。

- [ ] 增加两房间多进程验收：两个房间可见、同房互见、异房隔离、停一房不影响另一房、进程重启后旧成员失效。
- [ ] 运行多进程验收；若环境禁止监听或缺少隔离依赖，记录具体未测项并保留可运行的测试。
- [ ] 更新中文启动、刷新、换房及故障处理说明。
- [ ] 运行 `go test ./...`、`make check-generated`、脚本语法检查和可用的 Godot 测试；Sol 做最终整体验收。
