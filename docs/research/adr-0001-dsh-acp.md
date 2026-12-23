# ADR-0001：DSH 首个接入协议选用 ACP

- 状态：接受（M0 G0 通过后记录）
- 日期：2026-12-23
- 范围：M1–M4 实验性 DSH 支持
- 证据：本机 `0.3.0-rc.4` 的真实 ACP 会话，Windows amd64；详见 [M0 验证记录](m0-dsh-acp-validation.md) 与 [脱敏帧 fixture](../../internal/workbench/testdata/dsh/acp/README.md)

## 背景

Magi Dock 要把 DSH 作为第四个 Agent。可行性研究识别出两个公开的进程外控制入口：标准 ACP（`dsh --profile acp`）与预发布的 SDK JSON-RPC（`dsh --profile sdk`）。M0 的目标是用真实进程确认 ACP 是否足以承载“Magi Dock 管理的 DSH 新会话”这个首发范围，并冻结实现所需的真实字段，而不是继续根据文档猜字段。

## 决策

M1–M4 采用 **`dsh --profile acp` 作为唯一的 DSH 控制面**：

1. DSH 作为独立子进程启动；stdio 上每行一个 JSON-RPC 2.0 帧（与现有 `pump`/`Process.Input` 的换行 JSON 形态一致）。
2. Magi Dock 为 DSH 新增独立适配，不把 DSH 语义塞入 `agy.go`。先复用已存在的进程/管道代码；是否抽取通用 ACP 传输层由 M1 根据测试需要决定。
3. 一个 Magi Dock 引擎对应一个 DSH 进程；M1–M4 不尝试在同一进程里聚合多个 DSH 会话。
4. 首发不实现 SDK 路线、不读取 DSH 内部会话日志、不列出外部 DSH 会话、不宣称支持 ACP 未提供的能力。历史由 Magi Dock 为托管会话自存（M3）。
5. 把 DSH ACP 当作不稳定的外部输入：对字段做防御性解码，未知通知不崩溃，所有外部值（模型/推理强度）不透明透传。

如果后续产品必须首发提问卡片/权限预设/plan/goal，本 ADR 的 M1–M4 范围需要重新评审；那时先做 SDK 最小验证，不让两个协议同时写同一会话。

## 真实证据如何支持决策

完整帧和请求见 fixture 与验证记录；对实现有直接约束力的观察如下。

### 进程与能力协商

- `initialize` 成功返回 `protocolVersion:1`、`agentInfo:{name:"deepseek-harness-acp",version:"0.0.1"}`、`authMethods:[]`。**`agentInfo.version` 是协议适配器版本，不是 DSH CLI 版本**，M4 的版本门不能只看它，需另外运行 CLI 的版本命令。
- 公告的会话能力仅是 `close`、`list`、`resume`；没有 fork/load/modes 等能力。`promptCapabilities.image=false, audio=false, embeddedContext=false`（本机默认路由）。不能宣传图片输入。
- stdout 全程只收到可解析 JSON 行；stderr 有一行账号模型目录诊断，不能把 stderr 混进协议。无凭据时握手与 `session/new` 仍成功，缺模型凭据只在 `session/prompt` 以 JSON-RPC error 出现。因此“握手成功”不等于账号可用。

### 会话与配置

- `session/new {cwd,mcpServers:[]}` 返回 `sessionId` 与 `configOptions` 两项：`model`（`type:select`，支持分组 `options[].options[]`）和 `reasoning_effort`（`type:select`，**config id 是 `reasoning_effort`，category 才是 `thought_level`**）。响应没有 `modes`/`models` 顶层字段，也没有命令/技能列表。
- `model.currentValue/value` 是**不透明的 JSON 数组字符串**，例如 `["deepseek-account","deepseek-flash"]`；不是展示名，也不能仅按 `category` 猜其结构。必须保存并原样回传。分组名称、模型名和可用项由 DSH 配置/账号决定。
- `session/set_config_option {sessionId,configId:"model"|"reasoning_effort",value}` 成功，响应带更新后的完整 `configOptions`。本机观察到改 `model` 后只回该路由的分组项；没有观察到额外的 `config_option_update` 通知，所以第一版要以响应里的配置为准，同时仍容忍将来的通知。
- 新隔离 home 默认路由指向 API 提供商但没有可用 key，首次 `session/prompt` 报 `-32603` 并明确说缺 `DEEPSEEK_API_KEY`。选择已登录账号对应的不透明值后 prompt 成功。**不能假设默认模型开箱可用，也不能把本机的具体模型值写成产品常量。**

### 更新与结果

- 真实观察到的 `session/update.update.sessionUpdate`：`agent_thought_chunk`、`agent_message_chunk`（均含 `messageId` 和 `content:{type:"text",text}`）、`usage_update`（`used`,`size`）、`tool_call`、`tool_call_update`。没有观察到 plan、命令、模式、子代理等更新；未知类型需安全忽略/留诊断。
- `tool_call` 字段：`toolCallId,title,kind,status:"in_progress",rawInput`。`tool_call_update` 用同一个 `toolCallId`，实测状态有 `completed`、`failed`，内容为 `content:[{type:"content",content:{type:"text",text}}]`。输入摘要来自 `rawInput`，不要假定有统一的 input 字段。
- 助手/思考文本以已提交的 chunk 到达，不是逐 token delta；`messageId` 可用于合并同一消息的多个 chunk。`usage_update.used/size` 是本机路线的上下文数字，不能据此承诺账号配额。
- `session/prompt` 的最终响应只带 `stopReason`；实测 `end_turn` 与 `cancelled`。中途 `session/update` 不带 prompt 关联 id（只能靠会话、顺序与活动区间），后续 M1/M2 的轮次状态机必须自己维护。

### 权限、取消、关闭

- 当模型请求升级为 `danger-full-access` 时，DSH 先在 `session/update.tool_call` 发布工具调用，再发**服务端到客户端请求** `session/request_permission`：`params` 有 `sessionId`、`toolCall:{toolCallId}`（不含完整命令、参数或风险说明，UI 需要和之前缓存的 `tool_call` 关联）、`options:[{optionId:"allow-once",kind:"allow_once",name:"Allow once"},{optionId:"reject-once",kind:"reject_once",name:"Reject"}]`。
- 客户端应答为 `{"jsonrpc":"2.0","id":<服务端请求id>,"result":{"outcome":{"outcome":"selected","optionId":"allow-once"|"reject-once"}}}`。允许后工具完成并出现 `tool_call_update.status=completed`；拒绝后为 `failed`（含用户拒绝升级的文本），模型可看到拒绝并结束轮次。**只观察到一次性选项，没有 allow_always/always 选项**；不能把 Magi Dock 的“始终允许”假装成 DSH 原生选项。普通沙箱内被拒的工作区外写入不弹审批，直接以工具失败返回；不要把工具 failed 一律当作审批拒绝。
- **JSON-RPC id 有方向独立的命名空间**：服务端请求使用数字 id（本机从 `0` 开始，多个请求时到 `1`），与客户端请求 id 可能数值相同。适配器必须按帧是否带 `method`/`result`/`error` 区分请求与响应，不能只用 id 全局查表。
- `session/cancel` 作为**无 id 的 JSON-RPC notification** 发送 `{sessionId}`。允许一个 30 秒命令并开始执行后 1 秒取消：收到该 `toolCallId` 的 `tool_call_update.status=failed` 文本 `Error: tool call aborted`，原 `session/prompt` 以 `{"stopReason":"cancelled"}` 结束；随后同一会话发新 prompt 成功得到 `ALIVE` 并 `end_turn`。
- `session/close {sessionId}` 返回 `{}`。完成测试后关闭 stdin，DSH 退出码为 0；没有显式 close 的隔离新会话在 stdin 关闭后也以 0 退出。Windows 上 `proc.terminate()` 的优雅清理与非 Windows 信号路径尚未验证。

### 列表、恢复与占用

- 新进程中 `session/list {}` 返回 `{"sessions":[{"sessionId","cwd"},...]}`。实测**只有 `sessionId` 和 `cwd`**，没有标题、更新时间、状态、分页 cursor、模型等信息。不能据此构建完整侧栏；M3 的标题只能来自 Magi Dock 自存内容或 DSH 后续公开接口。`session/list` 包含已关闭的持久会话，也包括尚未成功完成 prompt 的会话。
- `session/resume {sessionId,cwd,mcpServers:[]}` 成功，返回该会话持久化的完整 `configOptions`（模型和推理强度保留）。恢复后静默等待 2 秒没有再收到旧 `session/update`；随后发新 prompt 成功 `RESUMED_OK`、`end_turn`。这与文档“不回放历史”一致；M3 必须另存并先展示历史。
- 第一个进程仍持有恢复后的会话时，第二个进程用同 home 再 resume：JSON-RPC error `-32603`、`message:"Internal error"`、`data.details:"session \"…\" is already owned by an active write handle"`。错误码/外层文案不专属，M3 应能识别 `data.details` 的占用语义并向用户显示“会话正被持有”。关闭/结束先前进程后新进程能恢复，说明持久化不依赖原进程活着。

## 后果

### 正面

- M1 只需实现已实测的少量方法和更新，不必先解决 DSH 内部事件/存储格式；标准 ACP 还提供长期兼容空间。
- 审批、取消、恢复都可映射到 Magi Dock 现有交互概念，M2/M3 风险从“未知”变为“有真实 fixture 的实现工作”。

### 代价与限制

- 首发没有权限预设切换、提问卡、plan/goal/compact、fork/侧聊、标题、外部会话列表。原因是 ACP 没暴露，不是 Magi Dock 偷懒；必须在 UI/文档中明确裁剪。
- 必须维护 Magi Dock 自有的 DSH 托管历史；`session/list` 信息不足，不能直接复用现有 Claude/Codex/agy catalog 读取方式。
- 依赖 DSH ACP 的已提交更新语义与运行时版本 `0.3.0-rc.4`。本 ADR 只证明该版本 Windows 实机路径；Linux/macOS 实机、SIGTERM、MCP、图片、多并发 prompt、安装分发均未在 M0 验证。

## 被否决或推迟的选项

- **SDK JSON-RPC 作为 M1–M4 底座：** 有提问/权限预设等更丰富能力，但本身预发布且无取消，M0 未做其帧验证。推迟到 M5 触发条件满足时验证，不作为当前实现依赖。
- **Headless `--json`：** 一次性执行、无实时审批通道，不满足交互式 dock，不选。
- **直接读 DSH v4 zstd 会话日志：** 格式版本化且是内部细节，M0 无必要；M3 只存 Magi Dock 自己的归一化副本，不读取 DSH 内部格式。

## 未决问题（不阻塞 M0 G0，进入 M1/M2/M3 前需处理）

1. M1 如何从真实安装获得可用 `dsh` CLI（本机无 PATH 命令，M0 用 Desktop 的 Electron-as-Node；这是测试办法，不是产品分发方案）。
2. M1 如何判断默认模型路由是否可用/是否需要 Magi Dock 指导用户在 DSH 中配置凭据；不读取/不记录凭据内容。
3. M2 对 `kind`/`status`/`content` 未知值、审批与取消竞态、同名工具并发、多 prompt 并发（ACP 文档称每会话一次一个）的行为。
4. M3 自存历史的数据位置、标题来源、清理策略与 DSH 原生日志丢失时的一致性。
5. 版本支持矩阵：仅在 `0.3.0-rc.4` Windows amd64 实测；需固定并在 M4 验证目标平台。
