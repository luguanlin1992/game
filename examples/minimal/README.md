# 最小独立游戏示例

> [返回统一开发入口](../../README.md)：快速开始、常用开发步骤与全部专题指南。

本目录是 `example.local/minimal` module，通过 `require/replace` 依赖公共框架。自定义协议在 `api/client/v1/score.proto`，玩家状态在 `internal/game/state/player.go`，积分业务在 `internal/game/score/handler.go`，总路由自动生成到 `internal/game/routes_gen.go`；没有引用完整示例的业务状态或消息。

在框架根目录执行：

```sh
GOWORK=off go -C examples/minimal test ./...
GOWORK=off go -C examples/minimal run ./cmd/server
```

启动前在环境中提供至少 32 字节的高熵 `GAME_AUTH_KEY`。bootstrap 服务只监听本机：WebSocket `ws://127.0.0.1:9100/ws`，管理端 `127.0.0.1:9101`。

客户端以框架登录消息和命令 `1` 提交 HMAC 票据。之后可用 N 命令 `4001001` 改进程内积分、W 命令 `4001002` 更新玩家昵称（幂等 ID 与实体延迟写回），用 R 命令 `4001003` 查询 Excel 生成的道具配置。`server_test.go` 覆盖 WebSocket 默认装配、票据登录、Excel 查询和停机写回；另一个 TCP 测试保留底层接入示例。

本地示例显式使用内存存储，进程退出后玩家实体不会保留。修改 `configs/source/Items.xlsx` 后运行 `go run game.local/server/cmd/excelgen -config excelgen.json` 更新 JSON 与不可变快照；修改 `models/` 下实体后运行 `go run game.local/server/cmd/modelgen -source models -migrations internal/storage/postgres/migrations` 更新映射与迁移。

创建新项目时复制本示例并修改 module、proto 的 `go_package` 及业务导入路径，将 `replace` 调整为框架所在路径。不要复制核心源码。正式发布框架版本后，改用真实仓库地址和版本依赖。

新增业务时，在 proto 消息上写 `// 协议号_N/R/W_说明`，为每个请求声明同号响应；无数据也声明空响应。项目配置见 `protocolgen.json`。在本目录执行：

```sh
GOWORK=off go run game.local/server/cmd/protocolgen
GOWORK=off go run game.local/server/cmd/protocolgen -check
```

第一次生成补充缺失的业务函数骨架，之后只需填写逻辑；已有业务文件不覆盖。`gen/`、`*_gen.go` 与 `.protocolgen-manifest.json` 由工具管理，不手工修改。复制项目时还须更新 `protocolgen.json` 中的 module/state_import 并重新生成，工具版本与完整配置见[多项目接入指南](../../docs/多项目接入指南.md)。

`internal/game/bootstrap.go` 的 `OpenApp` 使用生成的 Excel 快照、实体映射和项目迁移调用公共 `bootstrap.Open`；底层 `handler.go` 仍展示旧式 `player.New` / `server.New` 接入。
