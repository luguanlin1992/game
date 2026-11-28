# Go 游戏服务器框架

面向多个独立游戏项目的公共 Go 库。核心提供 TCP/TLS、WebSocket 和 KCP 传输、强类型 Protobuf 分发、单玩家串行运行时、会话校验、容量与生命周期治理、持久化契约和配置快照；各游戏自行定义协议、玩家状态和数据库模型。

当前根 module 为 `game.local/server`，用于本地开发，**不是已发布的公网下载地址**。示例使用 `require/replace` 引用根目录；配置真实托管地址后才能发布供远程 `go get` 使用。

## 从这里开始

本文是统一开发入口，包含快速运行、常用开发步骤和全部使用指南。首次接触项目，按下面的顺序阅读即可：

1. **先跑通服务端与客户端**：按照下方“快速开始”体验登录、计数器和商品查询。
2. **开始写业务**：按照“快速开发”新增配置、数据模型、协议与 handler。
3. **创建自己的游戏项目**：阅读[多项目接入指南](docs/多项目接入指南.md)，参考[最小独立示例](examples/minimal/README.md)。

## 快速开始

### 1. 准备环境与配置

需要 **Go 1.26 或以上**。普通构建使用已有生成文件，不需要 protoc/sqlc；计数器和商品查询不需要数据库。

下面从框架根目录执行，进入完整示例目录后再运行二进制：

```sh
make build
cd examples/demo
# 保留已有的本机配置。
if [ ! -f .env ]; then
  cp .env.example .env
fi
chmod 600 .env
```

在 `.env` 中设置 `GAME_AUTH_KEY`，值为至少 32 字节的高熵密钥，可用 `openssl rand -hex 32` 生成。密钥只留在服务端和签票工具中，不发给客户端、不提交仓库。首次体验可不设置 `GAME_DATABASE_URL`；已配置数据库时，需先完成下述迁移。系统环境变量优先于 `.env`。

### 2. 启动服务端与客户端

终端一在 `examples/demo` 中启动服务端：

```sh
../../bin/server
```

终端二也进入 `examples/demo`，签发测试票据并发起请求：

```sh
../../bin/ticket -player 42 -realm 1 -ttl 5m
../../bin/client -delta 7
curl --fail http://127.0.0.1:9001/readyz
```

默认 TCP 地址为 `127.0.0.1:9000`，管理地址为 `127.0.0.1:9001`。可选 `GAME_WEBSOCKET_ADDR` 会在独立 listener 的 `/ws` 路径启用 WebSocket；每条 binary message 必须恰含一个 wire 帧。可选 `GAME_KCP_ADDR` 启用 KCP 流传输，客户端以 `kcp.DialWithOptions(addr, nil, 0, 0)` 建连；配置 TLS 时在 KCP 连接外使用 `tls.Client`。三类游戏监听共享连接上限、会话 ID、请求处理与推送队列；非回环地址必须配置 `GAME_TLS_CERT` 和 `GAME_TLS_KEY`。客户端依次执行登录、心跳、计数器增加／查询和商品查询；`ticket` 自动写入 `.env_client`，票据过期后重新签发。服务端按 `Ctrl+C` 优雅退出。

根目录已有的 `.env`、`.env_client` 不会自动迁移到示例目录；配置中的相对文件路径以运行目录为准。完整参数见[完整示例 README](examples/demo/README.md)。

### 3. 按需开启持久化

购买、钱包／背包、玩家资料需要 PostgreSQL。在示例 `.env` 配置 `GAME_DATABASE_URL` 后，于 `examples/demo` 执行；已有服务须先停止，迁移后再启动：

```sh
../../bin/db migrate
# 演示充值仅对尚不存在的玩家生效，必须在该玩家首次登录前执行。
../../bin/db init-player -realm 1 -player 42 -coins 1000
../../bin/server
```

若玩家 42 已在数据库模式登录，应换一个未使用的玩家 ID，并用相同 ID 初始化和签发票据。另一终端在相同目录签票后执行：

```sh
../../bin/ticket -player 42 -realm 1 -ttl 5m
../../bin/client -buy-offer 1001 -quantity 1 -operation-id demo-buy-001
```

相同操作重试保持 operation ID 和请求内容不变；新的购买使用新的 ID。服务端只检查数据库版本，不自动迁移。详细流程见[持久化开发指南](docs/持久化开发指南.md)。

## 快速开发

以下路径均相对于 `examples/demo`；本节所有 `make` 命令在**框架根目录**执行。配置和模型单独生成不需要 protoc；修改协议或运行完整生成／检查前，先准备“构建与验证”中列出的工具。

### 1. 配置表：声明结构、填数据、生成并读取

- 在 `configs/schema/game.json` 声明表和字段，在 `configs/source/<表名>.xlsx` 填数据。
- 执行 `make generate-config`，生成强类型 Go 查询代码和 JSON 配置包。
- handler 通过 `tables.FromContext(ctx)` 获取本次请求固定的快照，再用 `snapshot.Offers(id)` 等方法查询。
- 数值热更需要设置 `GAME_DATA_FILE` 指向外部包；发布新包后向服务发送 SIGHUP。修改表结构则需重新生成、编译。

demo 使用 Excel 工作簿作为配置源；独立项目仍可用 `gamegen -format csv` 兼容旧 CSV 流程。新增表、字段约束及热更步骤见[策划配置开发指南](docs/策划配置开发指南.md)。

### 2. 持久数据：定义 Go 实体，由框架自动保存

- 在 `examples/demo/models` 新增带 `//entity:player table=表名` 的 Go struct，字段以稳定 `json` 标签映射数据库列。
- 执行 `make generate-storage` 生成注册代码、增量迁移和 sqlc 产物，发布时通过 `db migrate` 执行迁移。
- 业务通过 `entity.Get[models.Profile](p.Entities)` 获取实体并修改字段，不写 SQL、不调用 Save。
- 框架在请求工作副本中校验并检测变化。Demo 的资料、钱包、背包和购买先提交内存，默认每 1 分钟扫描保存脏数据与幂等响应；关键命令可显式同步持久化，只读请求的修改不会保存。

普通标量是独立列，复杂字段显式使用 `db:"jsonb"`；钱包／背包现有关系表仍参与同一事务。当前支持玩家单例实体、请求工作副本与跨请求玩家缓存，字段重命名或类型变化需显式迁移设计。完整接入及旧 Profile 升级步骤见[Go 实体与分布式归属指南](docs/自动模型与分布式归属指南.md)。

### 3. 协议：按业务模块定义，注释携带编号与模式

- 在 `api/client/v1/<模块>.proto` 定义同名的 `XXXRequest` / `XXXResponse`。
- 两个消息上都写 `// 1000100_N_协议说明`。`N` 为普通内存操作，`R` 为持久化读取，`W` 为持久化写入；`W` 请求必须包含普通单值 `string operation_id`。
- 在框架根目录执行 `make generate-protocol`，同时生成消息、`CommandXXX` 常量、模块注册、总路由和缺失的业务函数骨架。
- 请求和响应共用编号；无返回数据也声明空 Response 并返回有效实例。编号 `1` 保留给框架登录。

`gen/` 和 `*_gen.go` 不得手工修改。业务骨架创建后归开发者维护，后续生成不覆盖已有实现。生成器从 `protocolgen.json` 获取项目路径，不需要为每条协议配置路由。

### 4. 业务逻辑：填写生成的 handler

例如 `counter.proto` 中的 `CounterResetRequest` 对应 `internal/game/counter` 包的 `CounterReset` 函数。新协议会生成 `counterreset_handler.go`；已有函数可以继续放在 `handler.go` 中。填写业务代码即可，无需再写 Register 或修改中央 Routes。

普通内存 handler 不自动回滚，应先校验再修改。玩家状态只能在 actor 内访问，不得启动 goroutine 修改它或将状态指针留给后台任务。无状态命令可在 N 请求上显式添加 `// @stateless`，由开发者保证不依赖或保留临时玩家状态。完整示例、配置和错误处理见[开发指南](docs/开发指南.md)。

### 5. 验证与跨节点通知

新增业务应覆盖正常、非法输入、玩家隔离场景；持久写入还应覆盖回滚和幂等重放。在根目录运行 `make check build`；真实数据库验收单独运行 `make test-db`，真实共享场景多进程验收运行 `make test-scene`。

需要向指定在线玩家推送时，后台使用 `notification.Service.Send`，handler 使用 `notification.Defer` 收集事务后通知。两节点运行和调用示例见[跨节点推送指南](docs/跨节点推送指南.md)。

需要验证跨 demo 共享场景或运行两个 Godot 客户端时，参阅[共享场景与 Godot 客户端指南](docs/共享场景与Godot客户端指南.md)。Godot 可选择本机测试登录并在进程内签发短期票据，无需手工提取票据；真实 PostgreSQL/etcd 多进程验收使用 `make test-scene`，缺少依赖时会直接失败。

需要让在线或离线玩家执行可容忍回档的内部互动命令时，先阅读[玩家内部命令开发指南](docs/玩家内部命令开发指南.md)。该功能默认关闭，启用需要 Redis Streams、PostgreSQL owner 和 etcd/RPC；`Accepted`、目标 `Applied` 与后续数据库保存是不同阶段。带真实测试依赖的任务验收使用 `make test-commands`。

## 文档导航

| 想做什么 | 阅读入口 |
|---|---|
| 跑一个无数据库的独立游戏项目 | [最小示例](examples/minimal/README.md) |
| 运行完整业务、配置服务端和客户端 | [完整示例](examples/demo/README.md) |
| 接入新游戏、了解公共 API 和资源所有权 | [多项目接入指南](docs/多项目接入指南.md) |
| 新增协议和业务、理解并发与会话约束 | [开发指南](docs/开发指南.md) |
| 新增配置表、查询与热更 | [策划配置开发指南](docs/策划配置开发指南.md) |
| 接入数据库、实现事务和幂等 | [持久化开发指南](docs/持久化开发指南.md) |
| 新增持久模型、处理跨实例归属 | [自动模型与分布式归属指南](docs/自动模型与分布式归属指南.md) |
| 向其他节点的在线玩家发送通知 | [跨节点推送指南](docs/跨节点推送指南.md) |
| 向在线或离线玩家投递可回档内部命令 | [玩家内部命令开发指南](docs/玩家内部命令开发指南.md) |
| 跟踪登录和购买的调用链 | [登录与购买服务端流程](docs/登录与购买服务端流程.md) |
| 压测连接与业务吞吐、理解指标 | [压测使用指南](docs/压测使用指南.md) |
| 启动共享场景和 Godot 客户端、进行真实多进程验收 | [共享场景与 Godot 客户端指南](docs/共享场景与Godot客户端指南.md) |

## 项目布局

| 路径 | 职责 |
|---|---|
| `actor/`、`admission/` | 有界串行执行、全局排队预算、数据库准入 |
| `auth/`、`session/` | 默认 HMAC 票据、可信身份和连接代次 |
| `dispatch/`、`player/` | 泛型强类型路由和 `Service[S]` |
| `wire/`、`transport/`、`server/` | 长度帧、TCP 背压、显式应用装配与排空 |
| `persistence/`、`ownership/` | 单玩家工作单元、幂等和归属契约 |
| `gamedata/`、`modeldata/` | 配置校验、不可变快照与受限 JSON 编解码 |
| `api/framework/`、`gen/framework/` | 通用 Envelope 与登录契约 |
| `cmd/gamegen/`、`cmd/modelgen/`、`cmd/excelgen/`、`cmd/protocolgen/` | 可由独立游戏项目调用的共享生成工具 |
| `examples/demo/` | 完整业务项目，module 为 `example.local/demo` |
| `examples/minimal/` | 最小业务项目，module 为 `example.local/minimal` |

公共库不依赖示例、钱包背包、具体配置表或生成的玩家模型。库不读取环境变量、不接管系统信号、不自动打开或关闭数据库。这些由游戏项目入口处理。

## 在新游戏项目中调用共享生成器

在消费项目的 Go module 根目录运行以下命令。项目在 `go.mod` 引用框架后，可直接调用配置表和协议生成器，无需复制生成器源码；Excel 配置文件由项目自行定义：

```sh
go run game.local/server/cmd/excelgen -config config/excelgen.json
go run game.local/server/cmd/protocolgen -config protocolgen.json -protoc /path/to/protoc
```

`excelgen` 支持 `-mode both|json|go` 和工作簿文件名参数；`protocolgen` 支持 `-check` 只读核对产物。协议配置中可分别指定项目根、服务端、协议源和客户端目录，以及 `protoc`、`protoc-gen-go` 和可选的 `protoc-gen-es` 路径；`protoc_version` 与 `protoc_gen_go_version` 可固定前两者的版本，ES 插件版本由客户端 npm lockfile 管理。工具按配置检查输出路径和生成清单，旧式单 module 配置继续使用框架固定的 protoc 35.0 与 protoc-gen-go v1.36.6。新项目的目录示例见[最小独立示例](examples/minimal/README.md)。

## 新游戏使用默认启动装配

新项目可以直接使用 `game.local/server/bootstrap` 装配玩家实体、配置快照、项目登录命令、PostgreSQL 与 WebSocket。项目保留自己的 Go module、Excel 文件、协议、实体、迁移和业务 handler；无需复制框架源码。当前 module 路径用于本地或企业内引用，尚非公网发布地址：在项目 `go.mod` 中加入 `require game.local/server v0.0.0` 和指向框架源码的 `replace`，并用 `GOWORK=off` 验证独立构建。

典型项目入口将生成结果和部署参数传给 `bootstrap.Open`：

```go
app, err := bootstrap.Open(ctx, bootstrap.Options[state.Player, *configdata.Snapshot]{
    Player: player.Options[state.Player]{Router: routes, NewState: newPlayer},
    EntityRegistry: registry,
    NewEntityState: newEntityBackedPlayer,
    ConfigFS: configFS,
    LoadSnapshot: configdata.LoadSnapshot,
    Login: loginRegistry,
    PublicCommands: publicCommands,
    SyncCommands: []uint32{api.CommandCreateRole},
    DatabaseURL: databaseURL,
    ProjectMigrations: projectmigration.Files,
    Server: server.Options{WebSocketAddr: "127.0.0.1:8080"},
})
```

上例展示接口形状，`registry`、`newEntityBackedPlayer`、登录和命令注册都由项目实现。持久化部署须先用显式迁移命令建表；`bootstrap.Open` 会检查框架和项目迁移版本，不会在服务启动时执行 DDL。没有 PostgreSQL 的本地开发需显式设置 `DevelopmentMemory: true`；默认不会在数据库缺失时静默切换到内存。普通 `W` 默认延迟写回，默认扫描周期为一分钟；`SyncCommands` 中的命令会同步提交本命令和该玩家先前待写回的状态。关键流程（例如建角）应列入该集合。

使用 `cmd/excelgen` 生成完整 Go 配置快照后，以 `configdata.LoadSnapshot` 和项目 JSON 的 `fs.FS` 提供给入口。模型由 `cmd/modelgen` 从 Go 实体声明生成注册代码和增量 SQL；协议由 `cmd/protocolgen` 生成消息与路由。项目在 handler 中通过 `entity.Get[T](p.Entities)` 读写请求实体工作副本。Cocos 客户端连接二进制 WebSocket `/ws`，沿用四字节大端帧和 Protobuf v1 Envelope。命令注册、配置、迁移和完整启动示例见[多项目接入指南](docs/多项目接入指南.md)。

## 构建与验证

以下命令均在框架根目录执行。

需要 Go 1.26 或以上。普通构建使用已保存的生成结果，不需要 protoc/sqlc。

```sh
make build
make test
make race
make vet
```

这些目标显式覆盖三个 module，并设置 `GOWORK=off`。单独在根执行 `go test ./...` 只验证核心。

完整检查和重新生成需要固定工具：protoc 35.0、protoc-gen-go v1.36.6、protoc-gen-go-grpc v1.5.1、sqlc v1.31.1。先自行安装 protoc 35.0，再执行下列命令安装 Go 插件与 sqlc：

```sh
make tools storage-tools
make generate
make check
```

`make check` 同时检查测试、race、vet、三个 module 的协议产物、配置、模型、SQL 生成一致性及独立消费项目构建。新增生成内容必须修改源文件或生成器，不能直接编辑生成文件。

真实 PostgreSQL 验收单独执行，测试创建随机隔离 schema：

```sh
# 通过受控环境提供 GAME_TEST_DATABASE_URL，勿把凭据写入版本管理。
make test-db
```

未配置数据库时普通测试会跳过数据库集成项；`make test-db` 会明确失败，不能把跳过视为已验证持久化。

## 兼容性和边界

- 版本 1 的长度帧和 Envelope 字段编号保持 wire 兼容；登录命令 `1` 保留给框架。
- 原 `internal` 导入路径已迁移，Go 源码需按接入指南调整；不提供旧内部包兼容层。
- 完整示例的数据库迁移原文和校验和不变；示例 PostgreSQL Store 不是通用 ORM。
- 业务错误码由项目显式批准；通用输入错误返回 `dispatch.ErrBadRequest`，内部错误不会直接发给客户端。
- 持久化工作副本、结果未知、owner epoch、会话代次、排空和离线保留语义保留。
- 已提供基于 etcd 目录、PostgreSQL 归属校验和内部 unary gRPC 的跨节点在线推送，见[跨节点推送指南](docs/跨节点推送指南.md)。
- 尚未提供离线可靠通知、客户端 ACK、无感重连、房间战斗、Outbox 和生产容量保证。
