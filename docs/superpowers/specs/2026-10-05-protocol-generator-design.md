# 注释驱动的协议与路由生成设计

日期：2026-10-05。状态：用户已确认本文及 @stateless 兼容补充；已实施，make check build 通过。

## 目标与已确认约定

开发者按业务模块编写 proto，运行一次生成命令，随后直接编写强类型 Go 业务函数，无需手写协议注册或修改中央分发逻辑。公共框架支持多个独立游戏 module，生成器不能依赖 demo 的业务类型。

用户已确认协议注释采用 `// 协议号_N/R/W_协议说明`：N 对应 `dispatch.Register`，R 对应 `dispatch.RegisterRead`，W 对应 `dispatch.RegisterWrite`。W 请求必须包含 `string operation_id`，生成器自动生成幂等键提取函数。

每个客户端请求必须有相同协议号的响应；无返回数据也必须声明空 Response，并由业务返回有效响应实例。该约束不代表连接中断、进程故障或非法传输帧时仍保证送达。业务失败保持现有 Envelope 错误码语义，不伪造成功消息。

## 当前基础与范围

已有 protoc、protoc-gen-go、Makefile、泛型 Router、玩家串行运行时及持久化读写接口。当前 demo 的业务消息集中于 game.proto，命令 enum、模块 Register 和总 Routes 手工维护；minimal 也手工维护命令号和注册。

本轮增加公共协议生成工具，迁移 demo/minimal，更新生成一致性检查与中文开发文档。继续使用 Go 与命令行工具，不引入 Java、Gradle 或图形界面。框架登录、内部节点 RPC、主动推送保持现有专用处理路径；它们不是普通业务请求，不能仅凭 Request 后缀加入业务路由。

## 协议语法与校验

```proto
// 1000100_N_心跳
message HeartBeatRequest {}

// 1000100_N_心跳返回时间
message HeartBeatResponse {
  int64 time = 1;
}
```

使用 protoc 的描述符及 SourceCodeInfo 读取消息和注释，避免用正则解析 proto 语法。只解析首两个下划线，说明可包含下划线。注释可以另有业务说明，但每个路由消息必须恰有一条协议声明。

- 协议号是非零 uint32 十进制整数；框架登录编号 1 为保留值，业务不可占用。
- 只支持顶层、同文件的 `XXXRequest` / `XXXResponse` 配对，前缀必须相同，双方协议号与模式必须一致；说明可不同。
- 一个项目内不同业务对不得重复占号；不同独立游戏可复用编号。
- 路由文件内的顶层 Request/Response 必须带声明并完成配对，不能因漏写注释而静默漏注册。辅助消息不需要协议声明。
- 不支持的模式、空说明、重复声明、嵌套路由消息、非法 Go 名称或名称冲突均报错并包含源文件、消息和定位信息。
- W 的 operation_id 必须是直接声明的普通单值 string 字段，不允许 repeated、map、oneof 或 proto3 optional；运行时内容校验继续由现有持久化代码执行。
- 输入文件清单由 proto root 下按文件名排序的递归发现产生；导入的依赖描述符不自动成为生成目标。

普通协议无需附加配置。项目一次性配置 proto root、Go module、玩家状态类型、业务输出目录、路由装配包及排除的公共 proto 文件；不在配置中重复记录协议号或 N/R/W。

## 模块与文件组织

demo 将业务拆为 ping.proto、counter.proto、shop.proto、assets.proto、profile.proto、notify.proto。辅助结构体跟随所属业务文件，跨文件引用显式 import。保留 protobuf package、go_package、消息名、字段编号及现有命令号。

框架保留命令、错误码和主动推送声明放在排除路由扫描的公共文件中。普通业务 Command enum 不再手工分配编号；生成 Go 命令常量供服务端及 Go 客户端使用。迁移全部仓库消费者；Go 符号迁移允许变更，但线上 wire 数值保持一致。其他语言客户端可从同一描述符与协议注释获取映射，本轮不生成其他语言 SDK。

一个业务 proto 对应一个 Go 业务包；新项目默认使用相对 proto root 的目录和文件名确定模块路径，同一路径下名称冲突直接报错。新 handler 默认使用去掉 Request 的消息名，例如 CounterAdd；迁移已有业务函数时可重命名以符合约定，不通过运行时反射查找函数。

## 生成器与产物

新增 `cmd/protocolgen` 和 `internal/protocolgen`。工具读取项目配置，调用 protoc 获取含注释的描述符，完成全部语义校验后，在临时目录生成 protobuf 代码和路由代码，格式化并检查输出冲突后发布。

产物分为三类：

1. protobuf 消息和协议号常量：放在项目 gen/ 下，全量再生，明确标记禁止手工修改。
2. 模块注册与总 Routes：放在业务包的 `*_gen.go` 中，由工具维护。它们依赖业务函数，不能放回消息包导致循环依赖。每个协议生成强类型函数签名校验，避免请求或响应类型误配；总路由按稳定顺序装配模块。
3. 业务函数骨架：普通 `.go` 文件，首次创建后归开发者所有。通过 Go AST 检查目标包已有函数，已有函数不覆盖；新增协议只补充缺失函数文件，不改写现有业务文件。未实现骨架返回明确错误，不能默认返回成功而造成静默空实现。

骨架函数接收 context、玩家状态指针和请求指针，返回响应指针与 error；添加中文 GoDoc 与必要的串行访问、W 幂等约束说明。成功无数据时应返回 `&XXXResponse{}`，不能返回 nil。

生成操作不自动修改已有手写代码；首次迁移由本次实现完成。删除协议后允许保留手写业务函数，生成器不删除开发者文件。生成清单记录工具拥有的文件，仅清理清单内已过期的生成文件；绝不扫描删除全部 `.go`。单文件使用同目录临时文件加 rename 替换，不承诺整个多文件生成的事务原子性；失败后可重跑恢复。

## N/R/W 与现有边界

N 默认生成 Register，R 生成 RegisterRead，W 生成 RegisterWrite 及 req.GetOperationId 提取器。生成器不改变事务范围、玩家串行调度、会话校验、取消传播或幂等回放行为。

代码检查发现 demo 的 ping 和 notify 使用 RegisterStateless：直接改为 Register 会导致它们保留临时状态标记，影响离线回收。因此采用用户已确认的兼容补充：

```proto
// 2_N_心跳
// @stateless
message PingRequest {}
```

`@stateless` 仅允许标注在 N 请求上，明确生成现有 RegisterStateless；R/W 上出现则报错。不根据名字、空请求或函数体推断。该声明承诺 handler 不依赖、不保留玩家临时状态，责任与现有手写 RegisterStateless 相同。响应仍使用相同协议号与 N 模式。普通 N 的映射完全不变。

框架登录仍由 player 专门处理，使用现有 LoginRequest/Response。主动推送没有配对响应，保持独立 PushCommand 和 RegisterPush；业务请求的 N/R/W 不用于声明推送。notify 的请求注册交给生成器，RegisterPush 留在手写业务文件中。

## 命令与开发体验

根目录 `make generate-protocol` 同时构建生成工具，生成框架消息以及 demo/minimal 的消息、常量、模块注册、总路由和缺失骨架。项目配置位于各游戏 module，独立项目通过 `go run game.local/server/cmd/protocolgen` 调用，无需知道框架源码布局。

工具支持指定配置路径及 `-check`。check 在临时目录计算预期输出，只读校验缺失、过期和清单中多余的生成文件；发现需要创建业务骨架也报错，但不修改任何文件。现有 `make check-generated` 接入该检查，协议文件列表不再硬编码为单个 game.proto。

README、开发指南、多项目接入指南及两个示例说明同步更新：分模块写 proto → 添加注释 → 生成 → 填写业务函数 → 测试。明确 gen/ 和 *_gen.go 不手改，以及 W 的 operation_id 重试规则。

## 验证与验收

- 描述符解析测试覆盖注释说明带下划线、多文件、辅助消息、导入依赖和所有配对/编号/模式错误。
- 生成测试覆盖 N/R/W、W 提取器、stateless 限制、强类型签名、骨架不覆盖、新增协议增量补全、重复生成一致、过期文件清理边界以及 check 无写入。
- 使用临时独立 Go module 编译生成结果，验证包依赖、状态类型导入、跨文件 proto 引用和注册可用。
- 运行三个 module 的测试和 vet，验证既有路由、持久化幂等、心跳、推送以及 minimal 服务仍可用；针对被影响的并发/生命周期路径运行 race。
- 验证成功空 Response 被正常编码并沿用原 command/request_id，nil 成功响应仍被拒绝；不修改已有错误响应语义。
- 执行协议生成和只读一致性检查，第二次生成无内容变化。数据库集成测试依赖现有显式环境变量，未配置时如实记录未运行。

验收结果是：新增一个符合约定的业务 proto 后，单次生成即得到可编译的消息、业务骨架和已装配路由；开发者无需补充手写命令号、Register 或中央 Routes。

## 实施前环境说明

当前 `/Users/luguanlin/GolandProjects/game` 不处于 Git 仓库中。设计可保存为本地文件，但无法提交、创建分支或 Git worktree；后续实施须保留已有文件，不声称已提交。实现前需读取适用实现计划与验证技能，并检查当前工具版本。
