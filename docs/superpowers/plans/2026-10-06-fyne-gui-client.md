# Fyne 原生协议客户端 Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:executing-plans to implement this plan task-by-task.

**Goal:** 为 demo 增加可跨平台运行的 Fyne 原生桌面协议客户端。

**Architecture:** 在 demo module 中新增 GUI 入口和独立的协议/表单转换包。协议注册表持有命令号及 protobuf 消息构造器，表单层使用 `protoreflect` 读取字段并把文本转换为请求消息；网络层复用现有 `clientwire.Client`，GUI 只负责调度后台请求和展示记录。

**Tech Stack:** Go 1.26、Fyne、protobuf reflection、现有 `clientwire`、现有 `auth` 和配置加载代码。

**Spec:** `docs/superpowers/specs/2026-10-06-fyne-gui-client-design.md`

## Global Constraints

- 使用中文 UI 文案和新增代码注释。
- 不手工修改 `gen/` 下的生成文件。
- GUI 不接受票据输入，只使用测试玩家 ID和 `.env` 中的 `GAME_AUTH_KEY` 生成短期票据。
- 网络请求不能阻塞 Fyne 主线程；窗口关闭必须关闭连接。
- 当前只支持标量请求字段；不支持的字段必须明确提示并阻止发送。

## Review Focus

- 缺少 `GAME_AUTH_KEY` 或测试玩家 ID非法时，不能启动半连接并应展示可读错误。
- 数值溢出、非法布尔值和非法无符号数不能静默变成零值。
- 协议切换后旧字段值不能写入新请求。
- 服务端错误、超时和连接断开必须进入记录区而非触发 panic。
- Fyne 回调线程与网络读循环并发更新记录时不能竞态。

### Task 1: Add protocol registry and form conversion package

**Files:**
- Create: `examples/demo/internal/guiprotocol/registry.go`
- Create: `examples/demo/internal/guiprotocol/registry_test.go`
- Modify: `examples/demo/go.mod`

**Interfaces:**
- `type Definition struct { Command uint32; Name string; NewRequest func() proto.Message; NewResponse func() proto.Message }`
- `func Definitions() []Definition`
- `func BuildRequest(message proto.Message, values map[protoreflect.FieldNumber]string) error`
- `func FormatMessage(message proto.Message) (string, error)`

- [ ] Write tests for all supported scalar kinds, strict invalid input, empty messages, registry uniqueness, and JSON formatting.
- [ ] Run `go test ./internal/guiprotocol` and verify it fails because the package is absent.
- [ ] Add the Fyne dependency and implement the registry using generated demo message types and protobuf reflection.
- [ ] Run the focused tests and then `go test ./...` in `examples/demo`.

### Task 2: Add Fyne window and connection workflow

**Files:**
- Create: `examples/demo/cmd/gui-client/main.go`
- Create: `examples/demo/cmd/gui-client/app.go`
- Create: `examples/demo/cmd/gui-client/app_test.go`

**Interfaces:**
- `type guiApp struct { ... }`
- `func newApp() *guiApp`
- `func (a *guiApp) buildWindow() fyne.Window`
- `func (a *guiApp) connect() error`
- `func (a *guiApp) send() error`

- [ ] Add tests for test-player token configuration validation and request ID increments without creating a window.
- [ ] Run focused tests and verify the missing GUI workflow fails.
- [ ] Implement Fyne connection controls, test-player login, TLS options, protocol dropdown, dynamic scalar form, send action, and record list.
- [ ] Route background results back to the UI with `fyne.Do`; close the client on window close.
- [ ] Run focused tests and `go build ./cmd/gui-client`.

### Task 3: Wire build documentation and full verification

**Files:**
- Modify: `Makefile`
- Modify: `README.md`
- Modify: `examples/demo/README.md`

- [ ] Add `gui-client` to the normal demo build target without changing existing `bin/client` behavior.
- [ ] Document startup, `.env` requirements, and the new test-player GUI flow in Chinese.
- [ ] Run `make test`, `make vet`, and `make build`; report any environment-specific GUI build limitation explicitly.
