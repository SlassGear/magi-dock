# DSH 开发采用 TDD：现有测试基础与执行约定

- 适用分支：`feat/dsh-agent`，M1–M4
- 盘点日期：2026-12-23；代码基线 `34dd0f0` + M0 提交 `ade5277`
- 结论：**原仓库已有成熟的 Go + TypeScript/Vitest 自动化测试体系；DSH 新开发按测试先行进行。**

## 1. 原仓库已有的测试模块

测试不是集中在一个目录，而是与实现同包/同目录放置：

| 层 | 现有资产（2026-12-23 在基线统计） | 位置/运行方式 |
|---|---|---|
| Go 后端 | **103** 个 `*_test.go`，**533** 个 `Test*` 函数，1 个 benchmark | `cmd/magi-dock/*_test.go`、`internal/workbench/*_test.go`；`go test ./...` |
| Go 测试数据 | Claude 的真实 live/transcript/view 用例等 | [`internal/workbench/testdata`](../../internal/workbench/testdata) |
| 前端 | **91** 个 `*.test.ts(x)`，其中 `transcript` 下 17 个 | `web/src/**`，框架为 Vitest；`cd web && npm test` |
| 跨 Go/前端夹具 | 同一份 Claude `*.view.json` 同时被 Go 与 [records.test.ts](../../web/src/transcript/records.test.ts) 检查 | Go testdata 被 Vitest `import.meta.glob` 直接读取 |
| 真实 ACP 相关既有测试 | [`agy_test.go`](../../internal/workbench/agy_test.go) 约 2015 行，覆盖生命周期、审批、取消、恢复/缓存、fork、子代理等 | 用 `fakeAgyProc` 录制/断言协议输入并按脚本回发帧，不启动真实模型 |
| 通用 Manager 测试工具 | [`workbench_test.go`](../../internal/workbench/workbench_test.go) 的 `fakeProcess`、`fixture(t)`；多个测试文件中的 fake Process/临时 Store | `NewManager(store, launchFn, ...)` 注入内存/脚本引擎 |

已经在本机验证测试可执行：

- `go test ./internal/workbench -run '^TestAgyEngineLifecycleApprovalAndQueue$' -count=1` → `ok ... 0.299s`
- `web/node_modules/.bin/vitest.cmd run src/transcript/agy.test.ts` → 1 文件、4 测试通过
- 运行环境：Go 1.27.5 便携工具链、Node 24.16/npm 11.13、Vitest 5.1.0、Windows amd64。

CI 在 [`.github/workflows/ci.yml`](../../.github/workflows/ci.yml#L43-L72) 运行前端构建、`go vet ./...`、Linux/macOS 的 `go test -race ./...`、Windows 的 `go test ./...`，Linux 还运行 `npm test`。本次为盘点只跑了上面的聚焦示例，未声称全量基线已跑完。

## 2. TDD 规则（每个 M1–M4 行为切片）

1. **先写失败测试（Red）。** 在写对应生产代码前提交/保留独立 `red(dsh): ...` 变更；必须运行该测试并确认失败是因为缺少目标行为（断言失败或编译缺少新符号/分支），不是环境、路径或测试本身写错。
2. **最小实现转绿（Green）。** 只写让当前测试通过的最小生产代码；运行该聚焦测试及直接相关测试。提交 `green(dsh): ...`。
3. **在绿的保护下重构（Refactor）。** 抽公共 ACP 层、整理状态机、替换重复代码；不改变行为，改后同一测试和回归必须仍绿。提交 `refactor(dsh): ...`。
4. **一个切片一个行为。** 不同时写整套大抽象再补测试；不为追求覆盖先写一个会调用不存在实现的空壳。允许为编译而先建最小签名，但断言必须先红。
5. **不伪造绿灯。** 不把真实模型输出、网络、系统时间、机器凭据放进默认单元测试。外部不确定性用 M0 的真实帧 fixture、fake `Process` 或临时目录隔离。不允许以 `t.Skip`/暂时禁用旧测试作为完成标准。
6. **真实 DSH 只做验收/可选集成。** 真实进程测试用环境变量显式启用（例如 `MAGI_DOCK_DSH_E2E=1`），不属于普通 CI 的必需条件；结果不替代确定性单测。每个 Gate 仍须按计划做手工/脚本真实 DSH 演示。
7. **先回归最接近的旧测试。** 改 Agent 注册、通用协议或前端 reducer 前，先确保现有 agy ACP / transcript 测试为绿；新分支保持旧三 Agent 不倒退。

本地运行命令（Windows 本机使用工作区便携 Go；有 PATH Go 的环境可直接 `go`）：

```powershell
go test ./internal/workbench -run '^TestDsh' -count=1 -v
go test ./...                 # CI Windows
go test -race ./...           # 非 Windows / CI 其他平台
go vet ./...
cd web
npx vitest run src/transcript/dsh.test.ts
npm test                      # 全前端；CI Linux 执行
npm run build                 # tsc -b && vite build
```

## 3. DSH 的测试金字塔与拟新增文件

下列文件是 M1 测试先行的落点；在对应测试红之前不创建产品实现文件。

| 层/切片 | 预期的失败测试（先写） | 被测生产代码（之后才写） | 判据 |
|---|---|---|---|
| ACP 帧与初始化解析 | `internal/workbench/dsh_test.go`：`TestDshParseInitializeAndNew` 等，读取 M0 `initialize-new.jsonl` | DSH 协议解码：按帧有 `method`/`result`/`error` 分流；提取 sessionId/configOptions | 断言 protocolVersion、agentInfo、agentCapabilities、sessionId、options 形态；不依赖网络 |
| 权限请求路由 | `TestDshPermissionRequestAllow` / `Reject` 等（M2 先写） | 适配器识别服务端请求、选项映射、回复 JSON | 即使服务端 id 与客户端 id 数值相同也不混淆；只返回 DSH 提供的 optionId；允许/拒绝内容与 fixture 一致 |
| 取消/继续 | `TestDshCancelThenNextPromptSucceeds`（M2） | 轮次状态机、取消通知、stopReason 处理 | 取消得到 `cancelled`，后续 prompt 仍可进入；工具 failed 不改成完成 |
| Manager 集成（无真实 DSH） | 在 `dsh_test.go` 用新的 `fakeDshProc`/现有 `fixture` 注入 scripted Launch；断言 `Input` 的 initialize/new/set_config/prompt/cancel 形状与事件输出 | Manager 的 DSH 分支、agentCommand、启动参数/特性门 | 与 agy 现有 fake 模式相同；断言实际发出的 JSON，而不是只测私有 helper |
| Agent 注册/设置/裁剪 | Go：`agents_setup` 的 `validAgent`/home 等测试；前端：`lib/agents`、new session/settings 的 Vitest | `dsh` AgentId、DSH_HOME、实验开关、未支持入口的后端拒绝 | 默认关闭时不可见/不可调用；无 DSH 可执行文件时其他 Agent 不受影响 |
| 前端转写 | `web/src/transcript/dsh.test.ts`，直接读取 `testdata/dsh/acp/*.jsonl`（或转换后的 Go/TS 共用 fixture） | `applyDsh`、reducer 分支、block/tool 展示 | 同一 messageId chunk 合并；tool_call 后 update 更新同一工具而非新增；拒绝/失败/取消文本与 usage 正确；历史/实时同一显示逻辑 |
| 持久化/恢复（M3） | `TestDshManagedHistorySurvivesRestart`、去重/损坏/忙降级测试，使用 `t.TempDir()` 和 fake DSH | 自有存储、catalog dsh 分支、resume 链路 | 重启后历史完整、追加不重复、不落到 Claude 读取路径；损坏/busy 有明确错误 |

### 3.1 从 M0 已捕获的真实 fixture 出发

[`internal/workbench/testdata/dsh/acp`](../../internal/workbench/testdata/dsh/acp/README.md) 已有 7 份真实脱敏 NDJSON（59 条），覆盖初始化、文本/思考/usage、权限允许/拒绝、取消、恢复和占用错误。它们先成为 Go 解码/状态机的只读样本，再成为前端 `applyDsh` 的输入。**不要修改 fixture 去迎合实现；若字段改变，先新增/重录 fixture 和更新断言。**

真实 DSH 的模型输出/思考内容是随机的，因此默认单测应断言结构与控制流（stopReason、toolCallId 关联、status/optionId、块种类），不要逐字断言模型写的长文。M0 fixture 内的 PONG、DSH_ALLOW_OK、DENIED、ALIVE、RESUMED_OK 固定文本只用于该录制样本的解析测试。

### 3.2 测试替身边界

- 用 fake `Process` 包住“子进程 stdio”边界：测试从 `Manager.receive` 喂真实形状帧，检查 `Input` 收到的请求；不仿造 DSH 内部实现。
- 解码器/规范化器对新前端应是纯函数，输入 M0 JSON 帧得到稳定 block；捕获时间、随机 id 不进入确定性断言（fixture 已归一化）。
- 真实 DSH E2E 用于证明 M0 形状没有过时：M1 纯文本、M2 工具/权限/取消、M3 重启恢复各至少一条；失败先修契约或重录 fixture，再调整测试。

## 4. M1 的 TDD 启动顺序（首批切片）

1. **Red-0 纯协议基础**：写测试读取 `prompt-text.jsonl`，期望识别 initialize/new/set_config/update/stopReason；当前无实现，失败。先写最小解码器转绿。
2. **Red-1 启动命令**：写失败测试期望 `dsh` 的启动参数是 `--profile acp`，且设置/枚举包含 `dsh`；实现注册与命令分支，保持实验门默认关闭的测试先红后绿。
3. **Red-2 Manager 无模型贯通**：脚本化 DSH 对 initialize→new→prompt 返回 fixture 文本→end_turn；先红，再实现 Go 侧最小消息状态机，转绿后回归 agy 生命周期测试。
4. **Red-3 前端纯文本**：先写 `dsh.test.ts` 期望 assistant chunk 产生一个正文块、thought 不回退/不重复；再实现 `applyDsh`+reducer 分支，跑旧 `agy.test.ts`/`records.test.ts`。
5. **Red-4 配置与失败路径**：未安装 DSH、无模型凭据 error、未知更新不崩溃等先有失败测试，再补错误映射/裁剪。
6. 以上确定性测试全绿后，按计划跑真实 DSH M1 手工验收；真实验收结果记录后进入 M2（工具/权限）的新红测试循环。

## 5. Gate 与提交检查

- 每个 M1–M4 验收项必须至少对应一个确定性自动化测试（真实模型仅补充 E2E）。
- `red` 阶段保留执行记录/提交；最终交付说明列出每个测试的 Red→Green 证据与当前通过命令。
- 合并前要求：`go test ./...`、非 Windows `go test -race ./...`、`go vet ./...`、`cd web && npm test && npm run build` 通过；CI 平台不支持的项（如 Windows race）按仓库现策略记录。
- 任何已知未测场景必须显式写入剩余风险/未验证清单，不以“手工看过”代替回归测试。
