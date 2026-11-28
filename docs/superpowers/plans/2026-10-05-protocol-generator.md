# 注释驱动的协议生成实现计划

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [x]`) syntax for tracking.

**Goal:** 开发者定义带协议注释的业务 proto 后，一次生成得到消息、命令常量、注册、总路由和不会被覆盖的业务骨架。

**Architecture:** protoc 负责语法与描述符，internal/protocolgen 负责注释语义、Go 代码生成和文件所有权，cmd/protocolgen 提供独立项目命令入口。路由生成在业务包中，消息与常量在 gen/ 中，复用现有 dispatch 和持久化运行时。

**Tech Stack:** Go 1.26+；项目已有 google.golang.org/protobuf；protoc 35.0；protoc-gen-go v1.36.6；Go AST、go/format、标准库 JSON 与文件操作。无需新增第三方依赖。

**Spec:** [已确认设计](../specs/2026-10-05-protocol-generator-design.md)。用户已确认计划，采用当前会话顺序执行；实施与最终验证已完成。

## 全局约束

- 协议声明为 `// 协议号_N/R/W_协议说明`，按前两个下划线切分。
- 非零 uint32 协议号；1 为框架登录保留值；同项目业务不能重复占号。
- 同文件顶层 XXXRequest/XXXResponse 必须配对、同号、同模式；无数据也定义空响应。
- N/R/W 分别使用 Register/RegisterRead/RegisterWrite；仅 N 请求可使用 @stateless。
- W 请求必须有普通单值 `string operation_id`，排除 optional、oneof、repeated 和 map。
- 保留线上 protobuf 包名、消息名、字段编号及协议号；登录、推送和内部 RPC 不进入普通业务路由。
- 新增导出类型、函数与关键边界使用中文注释；生成文件只能从源文件或生成器更新。
- 不覆盖或删除开发者业务文件；单文件替换原子化，多文件失败可重跑恢复；check 模式不写工作区。
- 当前目录不是 Git 仓库，各任务记录验证结果代替 commit，不运行 git init，不声称已提交。

## 审查重点

1. 配置路径、生成清单和符号链接越过 module 根目录：拒绝，避免读写其他项目。任务 1、4 覆盖。
2. import 依赖与被排除文件也有 Request 消息：生成消息代码但不误注册。任务 2、5 覆盖。
3. 业务函数仅存在于测试文件、方法或受构建条件限制的文件：不得错误认为普通业务实现已存在；任务 3 明确报错策略。
4. 用户手工创建同名骨架/生成文件或修改旧生成文件：报告冲突，不覆盖未知文件；任务 4 覆盖。
5. 业务签名返回了另一协议的 Response：生成结果应编译失败，不能通过泛型推导悄悄注册。任务 3、5 覆盖。

## 文件职责与固定接口

新增 `internal/protocolgen/{config,descriptor,render,publish,run}.go` 及对应测试，每个文件分别负责配置、语义模型、纯代码生成、文件发布、工具编排。新增 `cmd/protocolgen/main.go` 与 CLI 测试。扩展外部 module 架构测试，新建两个示例的 `protocolgen.json`。

配置 JSON 固定字段：`proto_root`、`module`、`state_import`、`state_type`、`business_dir`、`routes_dir`、`routes_package`、`exclude`。路径以配置文件所在目录为根；module 必须匹配同目录 go.mod。state_import 是独立状态包路径，state_type 是导出的非泛型类型名。exclude 是相对 proto_root 的精确文件路径，仅排除路由解析，不排除 protobuf 生成。

固定内部接口：

```go
type Config struct {
    ProtoRoot, Module, StateImport, StateType string
    BusinessDir, RoutesDir, RoutesPackage string
    Exclude []string
}
type Protocol struct {
    ID uint32
    Mode, Description, ResponseDescription string
    Name, RequestGo, ResponseGo string
    Stateless bool
}
type Module struct {
    Source, RelativeDir, Package, MessageImport, MessagePackage string
    Protocols []Protocol
}
type Output struct { Path string; Data []byte; CreateOnly bool }
func LoadConfig(path string) (Config, string, error) // 返回配置和绝对项目根目录。
func Parse(set *descriptorpb.FileDescriptorSet, sources []string, cfg Config) ([]Module, error)
func Render(cfg Config, modules []Module) ([]Output, error)
func PlanHandlers(root string, cfg Config, modules []Module) ([]Output, error)
func Publish(root string, outputs []Output, check bool) error
func Run(ctx context.Context, configPath, protoc string, check bool) error
```

RequestGo/ResponseGo 与导入包信息通过 protogen 从描述符取得，不能自行猜测 protobuf 到 Go 的命名转换。Render 返回相对项目根目录的确定性输出；PlanHandlers 单独读取开发者代码并生成 CreateOnly 输出。Publish 拥有固定的 `.protocolgen-manifest.json`，不把手写骨架纳入可删除清单。

### 任务 1：项目配置和输入发现

**文件：** 新增 config.go、config_test.go。
**接口：** 实现 Config、LoadConfig；额外提供 `Discover(root string, cfg Config) ([]string, error)`，返回相对 proto_root 的排序文件清单。

- [x] 写 `TestLoadConfig`：合法配置成功；module 不匹配、未知 JSON 字段、非法 Go 名、绝对输出路径、`../` 越界和路径符号链接逃逸失败。state_import 不得等于业务包或路由包，避免循环导入。
- [x] 写 `TestDiscover`：递归扫描两个业务目录，稳定排序；空目录报错；exclude 不存在或重复时报错；不跟随目录符号链接扫描外部文件。
- [x] 执行 `go test ./internal/protocolgen -run 'TestLoadConfig|TestDiscover'`，确认测试因实现缺失失败。
- [x] 实现配置解码、路径验证及发现，注释明确项目根目录与路径所有权。
- [x] 重跑同一命令，要求 PASS，记录结果。

### 任务 2：描述符注释解析和协议校验

**文件：** 新增 descriptor.go、descriptor_test.go。
**接口：** 实现 Protocol、Module、Parse，消费任务 1 的配置与文件清单。

- [x] 写 `TestParseProtocols`，使用含 SourceCodeInfo 的描述符构造 N/R/W、空响应、说明中下划线、辅助消息、被排除文件和 import 依赖，断言编号、Go 名称及模块路径。
- [x] 写表驱动 `TestRejectInvalidProtocols`：0、1、溢出、缺注释、重复声明、缺配对、同号异模式、跨模块重复号、跨文件配对、嵌套路由消息、重复模块路径、非法模式与空说明均报错，错误包含源文件及消息名；有 source span 时包含行号。
- [x] 写 `TestWriteOperationID` 验证普通 string 通过，缺失、bytes、repeated、oneof、optional 失败；写 `TestStatelessAnnotation` 验证仅 N 请求允许，并拒绝重复或拼错的指令。
- [x] 执行 `go test ./internal/protocolgen -run 'TestParse|TestReject|TestWrite|TestStateless'` 确认失败。
- [x] 实现描述符解析；将相对源路径去扩展名作为业务目录，相应目录末段必须是合法且非保留的 Go 包名。消息和常量名称冲突必须在生成前报告。
- [x] 重跑测试要求 PASS，记录结果。

### 任务 3：强类型注册、总路由与业务骨架

**文件：** 新增 render.go、render_test.go。
**接口：** 实现 Output、Render、PlanHandlers。固定生成 API 为每个业务包 `Register(*dispatch.Router[state.Type]) error`，总包 `Routes() (*dispatch.Router[state.Type], error)`。

- [x] 写 `TestRenderRegistration`：N/R/W/stateless 分别生成对应调用；W 使用 GetOperationId；每个函数含精确请求响应的函数类型赋值约束；协议常量为消息包中的 `Command<Name> uint32`，例如 CommandCounterAdd。
- [x] 写 `TestRenderRoutes`：业务模块稳定排序，首个注册错误直接返回；源文件枚举顺序改变不影响输出；相同消息 Go 包的常量合并写入 `commands_gen.go`。
- [x] 写 `TestPlanHandlers`：普通顶层业务函数存在则不补骨架；不存在则生成 `<消息前缀小写>_handler.go`；测试函数和方法不作为实现；同名声明只在带 build constraint 文件中存在时明确报错，要求提供普通源文件或人工处理构建配置；Go 语法错误不得忽略。
- [x] 执行 `go test ./internal/protocolgen -run 'TestRender|TestPlanHandlers'` 确认失败。
- [x] 实现生成和 AST 检查；骨架返回 `fmt.Errorf("协议 <Name> 尚未实现")`；中文注释说明状态访问及 W 幂等要求。生成文件统一带 `Code generated ... DO NOT EDIT.` 标记，使用 go/format。
- [x] 重跑测试要求 PASS，记录结果。错误响应类型导致编译失败的验证在任务 5 的真实外部 module 完成。

### 任务 4：安全发布、清单和只读检查

**文件：** 新增 publish.go、publish_test.go。
**接口：** 实现 Publish，消费任务 3 的 Output。清单 version=1，记录生成文件相对路径及 SHA-256；不含自身和 CreateOnly 骨架。

- [x] 写 `TestPublishRepeatAndCheck`：两次生成内容一致；check 发现缺失、过期、残留产物或缺失骨架并返回错误；check 前后目录内容和文件修改时间不变。
- [x] 写 `TestPublishOwnership`：已有手写骨架、没有工具标记的同名生成文件、被修改的旧生成文件、恶意清单路径、符号链接父目录均不得被覆盖或删除；所有冲突在第一次写入前报告。
- [x] 写 `TestPublishRemoval`：仅删除清单记录且内容 hash 匹配的过期生成文件；手写 handler 保留。模拟中途失败后重跑，认可内容等于新预期的已发布文件并完成恢复。
- [x] 执行 `go test ./internal/protocolgen -run TestPublish` 确认失败。
- [x] 实现预检查、单文件临时文件 rename、骨架独占创建和最后发布清单。清单首次不存在时，只接管有 protoc 或本工具生成标记、且位于配置允许输出范围内的明确目标；禁止全目录删除。
- [x] 重跑测试要求 PASS，记录结果。

### 任务 5：CLI 与独立项目端到端生成

**文件：** 新增 run.go、run_test.go、cmd/protocolgen/main.go、main_test.go、internal/architecture/protocolgen_test.go。
**接口：** 实现 Run；CLI `run(args []string, stderr io.Writer) error`；参数 `-config` 默认 protocolgen.json、`-protoc` 默认环境 PROTOC 或 protoc、`-check` 默认 false。

- [x] 写 `TestCLIArguments`：帮助、无效 flag、多余位置参数和配置缺失均有明确退出语义；写 `TestRunToolFailure`：protoc 失败保留 stderr、上下文取消终止子进程、工作区无产物。
- [x] 写 `TestProtocolGenerateInExternalModule`：临时 module 引用框架，独立 state 包，至少两个 proto 互相 import；执行工具后 go test 验证 N/R/W/stateless 的 Prepared.Mode/RetainsState 以及 W 的 OperationID。
- [x] 扩展外部测试：空响应执行成功、nil 响应报 ErrInvalidResponse；修改业务骨架后重跑内容不变；新增协议一次生成后可编译；错误返回类型构建失败；删除协议保留手写函数；check 发现过期但不写入。
- [x] 执行 `go test ./cmd/protocolgen ./internal/protocolgen ./internal/architecture -run 'TestCLI|TestRun|TestProtocol'` 确认失败。
- [x] 实现编排：先构建描述符和全部语义校验，再在临时目录执行 protobuf 生成，最后统一 Publish；命令使用 exec.CommandContext 参数数组，保持含空格路径正确。不要在检查时安装工具。
- [x] 工具版本检查沿用项目固定版本；外部测试仅在缺少所需 protoc/plugin 时明确 Skip，不能伪装测试通过。配齐工具后重跑上述命令，要求生成测试实际执行并 PASS。

### 任务 6：迁移 demo/minimal 并接入生成命令

**文件：** 新增两个示例 protocolgen.json；拆分 demo/api/client/v1/game.proto；新增 minimal/api/client/v1/score.proto、minimal/internal/game/state/player.go 与 score/handler.go；修改 Makefile、examples/demo/Makefile、scripts/check-protocol.py；迁移示例 handler、routes 及使用旧常量/函数名的消费者和测试。
**接口：** 两项目 business_dir=internal/game，routes_dir=internal/game；demo 状态保持 state.Player，minimal 改为独立 state.State，避免 score 包反向导入总路由包。

- [x] 为迁移补回归断言：demo 的 2、1001–1003、2001–2003、3001–3002、4001 各保持原模式；minimal 4001 为 N；ping/notify 不保留临时状态。复用既有业务测试，不为机械重命名单独编写测试。
- [x] demo 拆为 ping/counter/shop/assets/profile/notify.proto；game.proto 保留登录命令、错误码、PushCommand/NoticePush 并在配置中 exclude。N：Ping、CounterAdd/Get/Reset、ShopGet、NotifySend；R：AssetsGet、ProfileGet；W：ShopBuy、ProfileRename；Ping/NotifySend 加 @stateless。
- [x] 重命名业务函数为请求前缀，删除手写 Register 与中央 Routes 后由生成器生成；保留 notify.RegisterPush。消费者迁移到 CommandPing 等生成常量，登录保留原有公共常量。minimal 移动业务与状态，NewServer 调用 Routes。
- [x] 更新根 generate-protocol：框架保持直接 protoc；两个示例调用 protocolgen。check-protocol.py 的框架校验继续使用临时目录，业务通过 protocolgen -check；Makefile build/clean 包含 protocolgen，demo 转发 generate-protocol。
- [x] 检查工具实际版本，必要时按项目现有 make tools 安装固定插件。执行 `make generate-protocol`，只通过命令生成 gen/ 和 *_gen.go；旧 game.pb.go 随源文件重新生成。迁移前记录旧生成文件清单，仅清理确认由旧流程拥有的过期产物。
- [x] 执行 `make test` 与 `make vet`，要求三个 module PASS；运行 `PROTOC=protoc python3 scripts/check-protocol.py`，要求框架和两示例一致；再次生成比较内容 hash，要求不变。

### 任务 7：开发文档和最终验证

**文件：** 修改 README.md、docs/开发指南.md、docs/多项目接入指南.md、examples/demo/README.md、examples/minimal/README.md；按实际文件移动修正文档中的失效链接。
**接口：** 对外开发流程固定为 proto → make generate-protocol → 实现业务函数 → 测试；独立项目使用 go run game.local/server/cmd/protocolgen。

- [x] 添加中文 N/R/W 示例、空响应、operation_id 重试规则、@stateless 契约、配置字段、生成文件所有权及 check 用法；删除“协议生成不会自动生成 handler 或路由”等过时说明。
- [x] 从仓库示例复制出临时项目，按文档新增协议后一次生成并编译，验证不需要手写注册。
- [x] 执行 `make race`；若先前测试/vet 后又修改实现，重跑受影响测试；运行 `make check-generated`，环境工具或数据库缺失时记录具体未完成项，不声称全量通过。
- [x] 审查协议号兼容、生命周期与幂等边界、手写文件保护和生成清单；发现问题先加回归测试再修复。执行前读取相应 review/verification 技能。
- [x] 更新本计划的任务勾选和验证记录，交付实际生成入口、文件链接、验证结果和仍未运行的环境依赖检查。

## 自审与执行交接

已将已确认设计的协议格式、模块拆分、生成边界、兼容行为、独立项目消费及验证要求映射到上述七个任务。五项审查重点均有对应测试。任务按配置 → 语义 → 渲染 → 发布 → CLI → 迁移 → 验证顺序依赖，建议在当前会话由同一执行者顺序实施，减少接口交接。

用户确认后采用当前会话顺序执行。七个任务已完成；独立审查提出的两项 Important 已通过回归测试修复，无未解决审查项。验证记录见下文。

## 完成记录（2026-10-05）

- `make check build` 通过：三个 module 的 test/race/vet、生成一致性、消费项目构建及全部二进制构建。
- 新生成器的外部 module 测试实际执行 protoc 与 Go 编译，覆盖模式、operation_id、空响应、错误响应类型、骨架保护、增量协议和只读检查。
- 复制 minimal 到临时目录，修改 module 并添加 1000100 心跳协议：一次生成、check、go test 通过。
- 重复生成两个示例，清单所列全部生成文件 SHA-256 一致。
- 独立审查的清单外文件覆盖和条件编译漏检均先复现失败再修复；自查的前缀配对、相对编译器路径与短横线文件名亦有回归测试。
- 未运行需显式 PostgreSQL/etcd 环境的专项集成测试；其既有测试按环境跳过。
- 当前无 Git 仓库，未创建分支或提交；本地执行记录、测试日志与迁移前源文件保存在 `.superpowers/sdd/2026-10-05-protocol-generator/`。
