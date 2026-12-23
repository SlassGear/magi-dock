# M1 Code Review 跟进记录

- 评审范围：`main..feat/dsh-agent` 中 M1 新增/修改的代码行；未修改的基线实现只作为调用链证据。
- 跟进日期：2026-12-23
- 原则：已确认且适合 M1 修的问题在 M1 修复；工具/权限完整闭环归 M2；持久历史归 M3；暂不改的登记归档，避免遗忘。

## 1. DSH capability 示例表

> 状态：这是建议在 M2.4 落地的 **单一 capability manifest 示例**，不是声称当前代码已有此表。表里的 id 可作为后端 helper 和前端入口查询的同一个键；未知 capability 默认拒绝，不再由各入口自行判断 `agent === "dsh"`。

| capability id | 中文功能说明 | M1 决策 | 后端应如何判定 | 前端入口 | 目标 / 归档 |
|---|---|---|---|---|---|
| `session.new` | 新建一个由 Magi Dock 托管的 DSH 对话 | 允许（仅实验开关开启） | `validAgent("dsh")` | New session 的 DSH radio | 已实现（M1） |
| `prompt.text` | 向当前会话发送纯文本用户消息并完成一个回合 | 允许 | `send` 的 DSH 分支只编码 text block | 输入框发送 | 已实现（M1） |
| `turn.cancel` | 取消正在运行的 DSH 回合 | 允许（M1 实现，M2 加强竞态测试） | `Interrupt` 发 `session/cancel` | Stop 按钮 | M1 已实现；M2.5 补强 |
| `config.model_effort` | 选择或切换模型与推理强度并应用到 DSH 会话 | 允许 | `dshApplyOptions` 只接受 Model/Effort | Model / Effort 下拉 | M1 已实现；竞态见 M2.7 / M1-REV-05 |
| `stream.text_thought_usage` | 实时展示助手文本、思考摘要并更新上下文用量 | 允许 | `session/update` 且 sessionId 属于当前会话 | transcript / context 用量 | 已实现（M1） |
| `history.live_cache` | 当前 Magi Dock 进程存活期间，刷新或重开页面还原本会话事件 | 仅当前进程的事件缓存 | `dshHistory` 读 `store.Events` | 刷新/重开当前进程页面 | M1 临时能力；M3.1 替换为自有持久历史 |
| `history.after_restart` | Magi Dock 重启后重新发现托管 DSH 会话并恢复历史 | 拒绝 | `Attach` 不从事件缓存伪造 native 会话 | 重启后不显示 DSH 行 | M3.2/M3.3 |
| `tool.updates` | 展示 DSH 工具调用的名称、状态、输入与输出 | 拒绝 | DSH 专属处理：丢弃或明确 unsupported；**不得** emit 给 agy adapter | 不显示 Antigravity 工具行；M2 改为专用展示 | M2.1/M2.2 |
| `permission.request` | DSH 请求工具审批时向用户展示并回传允许或拒绝结果 | 拒绝（M1 协议错误防挂起） | `-32601`；请求归属、取消进 M2 测试 | 不出审批卡 | M2.3 |
| `attachment.image` | 把图片附件随用户消息发送给 DSH | 拒绝 | `send` 返回可读错误 | 隐藏图片附件入口 | M2.4 |
| `attachment.files` | 把文件引用或上传的文件作为消息上下文交给 DSH | 不在 M1 范围 | 完成能力评审前拒绝 | 隐藏附件入口 | M2.4 评估 |
| `side_chat` | 从 DSH 主会话派生侧聊提问而不打断主回合 | 拒绝 | 后端明确拒绝，不能落入 Codex `thread/fork` | 隐藏 New side chat | M2.4 |
| `fork` / `plan` / `goal` / `commands` / `warm_start` | 会话分叉、计划/目标模式、DSH 命令菜单与预热启动等扩展交互 | 拒绝 | 统一 capability 检查，不能只靠 UI | 隐藏或禁用按钮 | M2.4 |
| `assistants` / `routines` / `quotas` | 将 DSH 用作助手、定时任务执行者或额度统计对象 | 拒绝 | 继续只使用 `AGENT_IDS` 三 Agent 列表 | 不出现 DSH | 已裁剪；M4.2 审计 |

示例用法（目标设计）：

```text
if !dshCapability(agent, CapSideChat) { return errUnsupportedCapability }
```

前端的 `dshAllowed(id)` 查询同一份由后端能力接口返回的 manifest，避免出现“按钮能点、后端才报错”。实际函数签名可在 M2.4 按现有代码结构调整，但表应是唯一事实来源。

**归档**：按最后一列拆分归档到研究分支 `research/dsh-integration-feasibility` 的 `docs/research/dsh-integration-development-plan.md`：M1 已实现项放入 M1 capability archive，M2 交互闭环项放入 M2 capability archive，历史项放入 M3，助手/定时任务/额度审计放入 M4。开发分支另见 [M2 启动交接](m2-start-handoff.md)。

## 2. 逐条处置

| Review # | 结论 | 本分支动作 | 归属/理由 |
|---:|---|---|---|
| 1 | 提供示例表；完整裁剪留 M2 | 本文 §1；`sessionId` 等 M1 修复不改变全局 capability 设计 | M2.4 统一 capability manifest + 前后端裁切 |
| 2 | 留到 M2 | 更新 M2.1/M2.3/M2.4；新增协议边界测试固定 M1 的 `-32601` 行为 | M2 完整更新解码、工具行、审批卡；M1 不假装支持工具 |
| 3 | 已修改 | 前端移除 `VITE_...` 编译门；`/api/auth/status` 返回 `experimentalDsh`；页面 bootstrap 以服务端标志为准 | M1：双开关不一致可能在 Settings 抛错；已验证默认构建 + 后端开关可用 |
| 4 | 已修改 | metadata probe 使用临时 `--patch`，只把 DSH session/storage 写入根重定向到临时目录，结束后删除；不修改用户 DSH home 的会话/存储 | M1：真实探测验证前后隔离 home 的文件数为 46→46，临时目录无残留 |
| 5 | 归档，不在 M1 顺手改 | 登记为 **M1-REV-05**，见 §3 | 适合 **M2.7**（配置项完整状态机）；不是历史问题 |
| 6 | 已修改 | `validateAgentOptions` 拒绝 DSH 的 Speed/Mode/Permissions；`SetOptions`、new session、PUT defaults 都校验；旧 defaults 读取时清洗 | M1：避免静默忽略与 Pending 永真 |
| 7 | 已修改 | 在通用 DSH 入站分派前按 `params.sessionId == r.session.NativeID` 过滤 update；不属于本会话的文本/usage 不进入 transcript | M1：防止同连接其他会话事件串入；已补单测 |
| 8 | 可搁置 | 不改；等 DSH 模型元数据真正出现不同 effort 集合时再评估 | M2.7 复查即可；当前实测三模型共享同一组，无现网影响 |
| 9 | 可搁置 | 不改；分析见 §4 | **M3.1–M3.5 完整解决**；M1 明确是事件缓存视图 |
| 10 | 已新增测试 | 见 §5；覆盖 accepted fixes + permission 协议边界 | 余下大型场景（工具、真实取消等）按 M2 验收补齐 |

## 3. 归档问题：M1-REV-05 选项应用竞态

**位置**：`internal/workbench/dsh.go` 的 `dshApplyOptions`、`internal/workbench/telemetry.go` 的 `dshSyncOptions`、`internal/workbench/manager.go` 的 send/applyOptions 路径。

**问题**：live session 的 PATCH 走 `dshSyncOptions` 并持有 `r.syncMu`；发送消息时的 `m.applyOptions` 直接调用 `dshApplyOptions`，没有获取这把锁。用户在 wake/send 期间切换 model/effort 时，可能同时发出多个 `session/set_config_option`，后到的旧响应覆盖较新的 `effective/applied`。另外 model 成功、effort 失败会留下部分生效状态，错误恢复不完整。

**为何不在 M1 修**：M1 只要求新建会话、默认选项、纯文本；这属于并发配置状态机完整性，修复需要统一所有 `dshApplyOptions` 入口的串行化/队列语义，并测多响应乱序，不适合夹在已冻结 UI 的 M1 收尾里临时加锁。

**建议归属：M2.7**。M2 本来就负责 model/reasoning 配置完整状态机，且 M2.5 已要处理取消/竞态与幂等。建议 M2.7 改成单一 per-session option actor（或所有入口共用 `syncMu` + 明确 latest-wins generation），每个请求返回的 `configOptions` 原子替换 effective，失败回滚/重读；同时补并发、部分失败、乱序测试。无需留到 M3（与持久历史无关），也不宜拖到 M4（日常使用可触发）。

**临时规避（M1）**：用户不要在 DSH 回合启动/发送的同一时刻切换 Model/Effort；等 Idle 后再切换。

## 4. 搁置问题 9：历史事件缓存与后续 milestone

M1 的 `/api/history` 对 DSH 使用 `dshHistory` 读工作台事件缓存（现有 7 天 / 每会话 2000 条保留策略），不是 DSH 原生回放；Magi Dock 重启后没有 native catalog 行，DSH 会话不会自动出现。它每次读取最多 2000 条再内存切片，非法 `before` 游标会退化成最新页——这些都是临时方案的边界。

**可在后续解决，归 M3**：

- M3.1 设计 Magi Dock 自有持久化（SQLite 新表或自有归一化日志），不再依赖 7 天/2000 条的投递缓冲；
- M3.2 把托管 DSH 会话接入 catalog，重启后能列出并识别自己的会话；新的存储查询可按索引分页并校验游标，替换当前 `dshHistory`；
- M3.3 `session/resume` + 先展示自有历史再接实时事件，覆盖 Magi Dock 重启、引擎休眠、DSH busy/不存在、版本不兼容与重复事件去重；
- M3.5 的两轮→停止→同进程恢复→重启 Magi Dock→追加第三轮 → 再次重启无重复，是关闭本问题的验收场景。

因此 M1 不需要为该临时缓存再扩展新的数据结构；把“刷新可恢复当前进程历史”保留为实验特性即可。M3 完成后，M1 的 `history.live_cache` 行应由 M3 catalog/索引实现替换并在文档删除旧限制。

## 5. 新增测试与验证

本轮新增/加强：

- Go `TestDshM1ConfiguredTextTurn`：加入 foreign sessionId 的 message/usage 注入，断言不进入回复、事件与 context。
- Go `TestDshRejectsUnsupportedOptionsAndCleansOldDefaults`：拒绝 Mode/Permissions/Speed；合法 Model/Effort 仍可用；旧 defaults 读取被清洗。
- Go `TestDshProbePatchRedirectsPersistentState`：固定临时 patch 包含 session-persistence-jsonl/storage-json 的临时根。
- Go `TestDshPermissionRequestDoesNotHangM1`：权限 server request 返回一条 `-32601` JSON-RPC error 且不结束当前 turn（M1 边界；M2 将替换为审批卡）。
- Web `agents.dsh.test.ts`：`enabledAgentIds` 由运行时 `setExperimentalDsh` 驱动，默认不含 DSH。

真实运行验证（隔离 home + 临时测试凭据，验后清理）：

- 默认构建（不带任何 `VITE_MAGI_DOCK_EXPERIMENTAL_DSH`）：后端 `MAGI_DOCK_EXPERIMENTAL_DSH=1` 时 `/api/auth/status` 返回 `experimentalDsh:true`，同一构建的前端出现 DSH 新会话与真实回合；后端未开时同一构建 `/api/auth/status` 返回 `experimentalDsh:false`，浏览器 radio 仅 Claude/Codex/Antigravity，无 pageerror，DSH capabilities 为 404。
- 真实 `/api/agents/dsh/capabilities` 仍返回 3 个模型（含 DeepSeek-V4.1-Flash / V4-Pro 账号路由）；probe 前后隔离 `DSH_HOME` 的 `sessions|storages` 文件数均为 46，未新增；系统临时目录无 `magi-dock-dsh-probe-*` 残留。
- `go test ./internal/workbench -run '^TestDsh' -count=1`：8 个 DSH 测试通过；`go test ./internal/workbench -skip '^TestGlobalRulesAreCopiedOnlyWhereAsked$' -count=1` → ok 128.827s；`go vet ./...` 与 `go test ./cmd/magi-dock -count=1` 通过；`tsc -b --pretty false` 通过；`vitest run` → 94 文件、652 测试全部通过。

## 6. 追加修复：DSH 模型选择框显示原始不透明值（2026-12-23）

**现象**：DSH 新会话的 Model 下拉显示 `["deepseek-account","deepseek-flash"]` 作为按钮文字与 Default 选项，且已保存的模型不在候选中，只残留一个 official 模型。

**根因**：DSH 的 `session/new` 在某些时刻只返回部分 provider（临时凭据/账号路由不可用时只返回 official）。已有能力刷新逻辑用这次部分结果整体替换内存/SQLite 中的模型目录，之前学到的 DeepSeek-V4.1-Flash 等名称与条目被抹掉。前端对“已保存但不在当前 metadata”的模型直接回退到原始不透明 id，并且 `<select>` 的 value 不在 option 中，出现错位显示。

**修复（只针对该问题）**：

- 后端 `refreshCapabilities` 对 DSH 用 `dshMergeModels` 合并新旧 catalog：新的条目优先，旧的缺失条目只补没有的 id，并重新标记默认项。这样一次部分刷新不会丢掉已知显示名和 effort 能力；合并结果仍写入 store，重启后保留。
- 前端 `modelName` 对未列出的 DSH 不透明 JSON 字符串只做**显示用**缩写：取数组最后一段（例如 `deepseek-flash`），绝不改写或回传原值；其他 Agent 的未知 id 行为不变。
- `OptionPill` 在当前保存值不在候选中时把它加入自己的下拉选项，使用同样的可读 label，避免 value/option 不匹配导致显示空白或错误 Default。

**TDD/验证**：

- Red `b54e03c`：`TestDshModelCatalogSurvivesIncompleteRefresh` 在部分刷新后模型从 2 变 1，测试失败；Green 后通过且跨 Manager 重启保留。
- Red `3c2d60a`：`agentOptions.test.ts` 断言 opaque id 不应原样成为 label；Green 后通过。
- 真实浏览器复现条件（当前账号路由元数据只剩 official）：Model 按钮显示 `deepseek-flash`（不再是 JSON），下拉中已保存的模型作为选中项存在，Default 为 `Default (deepseek-v4-flash)`，Effort 仍为 low；页面无 console/pageerror。截图：`F:\WorkSpace\dsh-research\magi-dock\.tools\m1\artifacts\m1-model-selector-fixed-zoom.png`。
