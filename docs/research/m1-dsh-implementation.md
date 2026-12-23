# M1 实现与验收记录：实验性 DSH ACP 文本回合

- 日期：2026-12-23
- 分支：`feat/dsh-agent`
- 状态：M1 实验性核心路径已实现并做真实 DSH / 浏览器验收；默认运行不显示 DSH，M2 工具与审批尚未实现。
- 背景与证据：[M0 验证记录](m0-dsh-acp-validation.md)、[ADR-0001](adr-0001-dsh-acp.md)、[TDD 策略](dsh-tdd-strategy.md)、[M1 review 跟进与问题归档](dsh-m1-review-followup.md)

## 1. 已交付范围

- 新 Agent id：`dsh`。只有后端环境变量 `MAGI_DOCK_EXPERIMENTAL_DSH=1`（或 true/yes/on）是开关；页面启动时读 `/api/auth/status` 的 `experimentalDsh` 决定是否显示。同一份普通前端构建不会出现前后端开关不一致；关闭时保持原三 Agent 页面和接口行为。
- DSH ACP 子进程启动：`<configured dsh> --profile acp`，发送 JSON-RPC initialize、session/new（已有 native id 时 session/resume）、session/set_config_option、session/prompt、session/cancel；处理响应、文本/思考已提交增量、usage 和 stopReason。
- DSH 配置：`AgentsSetup`/`AgentsView` 在启用时包含 DSH；`DSH_HOME` 可作为 home 设置；`versionLooksRight` 仅接受 M0 实测的 `0.3.0-rc.4`；`defaultHome("dsh")` 为 `~/.dsh`；DSH 不继承 Claude/Codex/agy 的默认权限，也不显示他们的登录入口。
- 模型/推理强度：从 ACP `session/new`/`set_config_option` 的公开 `configOptions` 读模型（含分组选项）与 `reasoning_effort`，映射到现有 `Meta.models`/`Options`。`model` 的值原样保存在 Options，不解析其 JSON 数组内容；workbench 活着的引擎可 PATCH options 并通过 `session/set_config_option` 应用。
- 前端：新会话页有独立 DSH 鲸鱼标识和 DSH radio（由运行时门控显示）；模型/effort 选择器可显示真实 DSH 选项；不显示不支持的 Mode/Permissions（以及 Speed）。发送后实时显示用户消息和助手文本，轮次结束保持两者；页面在**同一 Magi Dock 进程仍运行时**重新打开，会用工作台事件缓存重建该轮状态/用户/回复。
- DSH 能力元数据：`GET /api/agents/dsh/capabilities` 用短命 ACP 子进程做 initialize + session/new 并映射 configOptions；没有 quota/mode/permission/command 探测，`usageOnly` 返回空结果。probe 的 session/storage 持久化根由临时 `--patch` 重定向并在结束后删除，不再向真实 DSH home 写入探测会话。

## 2. 改动地图

| 文件 | 作用 |
|---|---|
| [`internal/workbench/dsh.go`](../../internal/workbench/dsh.go) | DSH 启用门、ACP 请求构造、configOptions 映射、dshReceive 文本状态机、选项应用、短命隔离元数据探测、工作台事件历史分页 |
| [`internal/workbench/dsh_test.go`](../../internal/workbench/dsh_test.go) | DSH 门控/注册、命令与版本、fixture config、配置+文本假进程回合、自有事件历史、选项校验、foreign sessionId、probe patch 与权限协议边界 |
| [`internal/workbench/manager.go`](../../internal/workbench/manager.go) | dsh 启动参数/初始化；send 的 DSH prompt；按 sessionId 过滤 DSH 更新并分发；Interrupt 的 `session/cancel`；图片在前端限制前被后端拒绝 |
| [`internal/workbench/agents_setup.go`](../../internal/workbench/agents_setup.go) | Dsh AgentSetup、DSH_HOME、默认 home、activeAgents 动态列表 |
| [`internal/workbench/agents_api.go`](../../internal/workbench/agents_api.go) / [`about.go`](../../internal/workbench/about.go) | 仅启用时列 DSH；名称、版本门、无登录命令/状态；Settings agents/about 列表 |
| [`internal/workbench/telemetry.go`](../../internal/workbench/telemetry.go) | DSH capability 映射、rpc 的 JSON-RPC 信封、live options 应用、SetOptions 的 DSH 字段校验、默认 Options |
| [`internal/workbench/options.go`](../../internal/workbench/options.go) | DSH builtin defaults 为空；拒绝不支持的字段并清洗旧 defaults |
| [`internal/workbench/native.go`](../../internal/workbench/native.go) | DSH 不误走 Claude Busy/历史读取；原生历史 M1 为空 |
| [`internal/workbench/server.go`](../../internal/workbench/server.go) | `/api/history` 对 DSH 分支使用工作台事件缓存；`/api/auth/status` 暴露唯一实验门；defaults PUT 校验 DSH 字段 |
| [`web/src/lib/agents.ts`](../../web/src/lib/agents.ts) | AgentId 加 dsh；`agentIds(experimental)`；AGENT_IDS 仍三 Agent 供助手/额度等使用，ENABLED_AGENT_IDS 供聊天和 Agents 设置；DSH label |
| [`web/src/components/settings/AgentsTab.tsx`](../../web/src/components/settings/AgentsTab.tsx) | 实验启用时显示 DSH 程序与 home；DSH 不显示 Sign in |
| [`web/src/newsession/NewSession.tsx`](../../web/src/newsession/NewSession.tsx) | DSH 新会话按钮、项目/输入框/标题用 DSH 标签；DSH 不加入辅助助手选项 |
| [`web/src/AgentControls.tsx`](../../web/src/AgentControls.tsx) | 新会话/已有会话对 DSH 隐藏不支持的 Mode/Permissions 选择器，保留真实 Model/Effort |
| [`web/src/components/AgentIcon.tsx`](../../web/src/components/AgentIcon.tsx) / [`style.css`](../../web/src/style.css) | 16×16 DSH 像素标与 `--agent-dsh` 颜色 |
| [`web/src/transcript/reducer.ts`](../../web/src/transcript/reducer.ts) | 空原生历史时不清空 DSH 的实时 transcript |
| [`web/src/transcript/dsh.test.ts`](../../web/src/transcript/dsh.test.ts) | 无原生回放时保留用户/助手实时块的红→绿 reducer 测试 |

具体未支持项的裁切：助手设置/Assistant agents 仍只允许三 Agent；额度/Usage、Routines 等 `AGENT_IDS` 列表不含 dsh。DSH 会话不提供 fork/侧聊/目标卡/计划审批/提问卡/终端等，ACL 等行为仍由 DSH 自己负责；M1 不应被宣传为完整功能。

## 3. TDD 记录

实际提交顺序（`git log main..HEAD` 的相关项）：

| 阶段 | 提交 | 证据 |
|---|---|---|
| 研究基础 | `e5fad85` | TDD 策略/现有测试盘点 |
| Red 后端 | `cc6641e` | 新增 `dsh_test.go`；因 `activeAgents`/`dshConfigOptions`/`dshModelsFromConfig` 未定义而失败 |
| Green 后端 | `46bae42` | 4 个 DSH 后端测试通过；随后全 workbench 回归暴露的既有环境失败见 §5 |
| Red 前端 | `eaa30d7` | 2 个新测试文件 3 个断言失败：agentIds/agentLabel 不存在、DSH_ICON 不存在 |
| Green 前端 | `78e0744` | 前端新测试通过；全部前端测试最初 93 文件/649 测试通过 |
| Red 文案 | `fd1d7bc` | `startingVerb("dsh")` 实际回退 "Starting Claude"，新增期望 "Starting DSH" 失败 |
| Green 文案 | `439ceff`、`e220d39` | 用共享 DSH 标签替换 Antigravity 回退；隐藏 Mode/Permissions |
| Red 清空 | `137bd02` | `dsh.test.ts` 证明无原生历史时 `reconcile(live, empty)` 丢掉用户与回复 |
| Green 清空 | `4f912ef` | 空 tail 返回原 live 状态，新测试及现有 transcript 回归通过 |
| Red 历史 | `5d80d10` | `TestDshHistoryComesFromOwnEventCache` 因 `dshHistory` 未定义失败 |
| Green 历史 | `5eac03b` | 工作台事件缓存分页通过；真实浏览器新建 DSH 会话显示 user+assistant 两行 |

核心原则落实：先跑 red 并留存失败输出；实现后用相同的确定性测试转绿；真实模型只在最终验收使用，未进入默认单测。

## 4. 真实运行验收（2026-12-23，Windows amd64）

环境：M0 的一次性隔离 DSH home + 当时临时复制的已有 DSH 登录凭据（验收后已删除，不在仓库/文档中）；`dsh` 启动由工作区临时 `dsh.exe` 包装器转发给已安装 Desktop 的 `ELECTRON_RUN_AS_NODE` 运行时。**该包装器是本地验收夹具，不是产品分发方案。**

用真实 `internal/workbench`：

1. `GET /api/agents/setup` 返回四个 Agent（claude/codex/agy/dsh）；`dsh.program` 对 `dsh.exe --version` 得到 `0.3.0-rc.4` 并通过版本检查；`dsh.home` 指向隔离 `DSH_HOME`。
2. `GET /api/agents/dsh/capabilities?cwd=...&refresh=1` 从真实 ACP 得到 3 个模型选项：`deepseek-v4-flash`（DeepSeek API，默认但本机未配置 API key）、`DeepSeek-V4.1-Flash`、`DeepSeek-V4-Pro`（DeepSeek Account），每个 `supportedEffortLevels: off,low,high,max`；defaults `model` 为 ACP 返回的不透明默认值、effort `high`；permissions/modes 为空。
3. 通过 `PUT /api/agents/dsh/defaults` 只对测试实例保存 `model: ["deepseek-account","deepseek-flash"]`（实际 JSON 字符串）与 `effort:"low"`。
4. API 新建 `dsh` 会话（真实 HTTP `POST /api/sessions`）：返回 `id:dsh:<uuid>`, status `running`, nativeId `<uuid>`；4 秒后列表 status `idle`；telemetry `effective=options={model:["deepseek-account","deepseek-flash"],effort:"low"}`, `context={used:6870,window:1048576,estimated:false}`, `pending:false`。只读事件库为 `status idle → status running → user → delta(text="M1_OK") → status idle`。
5. **浏览器 UI 真实验收**（Chrome headless/Puppeteer，实验构建的 `magi-dock-m1.exe`）：新会话页出现 DSH radio 且选中状态；subtitle `... · DSH`、placeholder `Describe a task for DSH...`；只显示 DeepSeek 模型和 effort 选择器，不出现 Mode/Permissions 或 Antigravity 回退文案。填入并提交英文提示词，真实 `deepseek-account/deepseek-flash` 回复 `MAGENTA7`。时间线 DOM 同时包含 `row user`（用户文本）与 `row assistant`（`MAGENTA7`），截图见下。随后新开浏览器上下文重新打开 `/`，`/api/history?session=...` 返回 5 个事件，页面仍呈现两行。

本地验收截图：

- 新会话页：`F:\WorkSpace\dsh-research\magi-dock\.tools\m1\artifacts\m1-new-session-dsh.png`
- 真实回合完成后：`F:\WorkSpace\dsh-research\magi-dock\.tools\m1\artifacts\m1-ui-real-session.png`
- 重开页面后：`F:\WorkSpace\dsh-research\magi-dock\.tools\m1\artifacts\m1-refresh.png`

验收后已停止带凭据的 17980 测试实例并删除隔离 home 中的临时 `.credentials.yaml`；原始用户凭据库时间戳未变。

## 5. 自动化测试结果

- DSH 后端：`go test ./internal/workbench -run '^TestDsh' -count=1 -v` → 9 tests PASS（门控/注册、命令/版本、真实 fixture config、配置+文本假进程回合、事件缓存历史分页、Options 校验、probe patch、权限协议边界、部分刷新模型目录保留）。
- Go 回归：`go test ./internal/workbench -skip '^TestGlobalRulesAreCopiedOnlyWhereAsked$' -count=1` → `ok` 128.827s；`go vet ./...` 通过；`go test ./cmd/magi-dock -count=1` → `ok` 5.582s。
- 一个未跳过时失败的是 `TestGlobalRulesAreCopiedOnlyWhereAsked`：在本机 Windows 的 `os.Symlink` 后通过链接读取未看到复制结果（`private_test.go:92`）。本任务未修改该测试/全局规则代码，也没有自动修复权限/符号链接环境；该失败仍为未解决的环境/基线限制，不应被本文隐去。
- 前端：`tsc -b --pretty false` 通过；`vitest run` → **94 文件、653 测试全部通过**（含新增 DSH 注册/图标/启动文案/空历史 reconcile/运行时实验门/不透明模型 id 可读回退测试）。
- 真实 DSH 验收非默认 CI 测试，需要安装的 DSH、可用凭据；不把真实模型输出断言写进普通单测。

## 6. M1 明确未做 / 进入 M2 前应知道

1. **工具、权限、提问、plan/goal、子代理、后台任务等未实现。** DSH 若发出 `session/request_permission` 等 server-to-client 请求，M1 适配器返回 JSON-RPC -32601，不会挂起，但该操作不会成功。工具 `session/update` 的专用展示/状态机留 M2；M1 验收只用纯文本无工具。
2. **没有 DSH 原生历史。** `/api/history` 对 DSH 只读工作台自己的事件缓存（existing retention: 7 天 / 每会话 2000 条，见 `store.go`）；它不是 DSH 原生日志，也不是 M3 的持久契约。Magi Dock 进程完全重启后，目前 DSH 会话不会通过 native catalog 重新列出/恢复；只保证进程存活期间的页面刷新/实时。
3. **没有外部 DSH 会话发现、busy 持有者检查、标题同步、归档/删除、fork/侧聊。** M1 只管 Magi Dock 自己新建的 DSH 会话；`native.go` 对 dsh 的 Busy 返回 false 是临时保守实现，不是完整占用检测。已知缺口：侧聊按钮在 M1 仍可见且会落入 Codex `thread/fork` 分支，复制恢复命令也会显示 Claude 命令；统一 capability 表与裁剪归 M2.4，见 [review 跟进](dsh-m1-review-followup.md)。
4. **版本门仅 `0.3.0-rc.4`。** 升级前要重录/调整 fixtures 并评审。ACP `agentInfo.version` 是 `0.0.1`，不是运行时版本。
5. **分发仍是缺口。** 本机没有 PATH 的 `dsh`；验收包装器固定了本机 Desktop 路径，不提交、不适合用户。M4 前必须确定独立 CLI 的安装与版本检测，不在 M1 里把 asar 内文件当公开支持路径。
6. DSH 默认 `deepseek-official` 路由在本机缺 API key。Magi Dock 现在能列出该选项与账号选项，但不会替用户存储/复制 DSH 凭据；测试用默认值仅写入一次性隔离 Magi 数据库。正式 UX 仍需决定如何引导用户选择可用 DSH 路由。
7. 元数据探测仍调用一次 `session/new`（ACP 没有更便宜的只读元数据接口），但已通过临时 `--patch` 将 session/storage 持久化重定向到临时目录并清理，不再污染真实 DSH home。M1 未实现配额、登录状态或外部 provider 账户管理。

## 7. 复现命令（开发环境）

```powershell
# 在仓库根：普通前端构建（由后端运行时开关决定是否显示 DSH）
npm --prefix web run build
go build -buildvcs=false -trimpath -ldflags "-X main.version=m1-dsh-local" -o ..\.tools\bin\magi-dock-m1.exe ./cmd/magi-dock

# 运行（使用一个隔离的 DSH_HOME；设置 -> Agents 或 PUT /api/agents/setup 指向可执行的 dsh）
$env:MAGI_DOCK_EXPERIMENTAL_DSH = "1"
$env:DSH_HOME = "<disposable-dsh-home>"
..\.tools\bin\magi-dock-m1.exe serve --data-dir "<disposable-magi-data>" --listen 127.0.0.1:17980

# 测试
go test ./internal/workbench -run '^TestDsh' -count=1 -v
go test ./internal/workbench -skip '^TestGlobalRulesAreCopiedOnlyWhereAsked$' -count=1
cd web; npx tsc -b --pretty false; npx vitest run
```

模型由 DSH 自身配置决定；不要把任何凭据写入仓库或日志。M1 完成后再按下一条里程碑处理权限/工具/真实审批流（M2）。
