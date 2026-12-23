# M0 验证记录：DSH ACP 真实进程

- 日期：2026-12-23
- 代码基线：Magi Dock `main` `34dd0f0`，开发分支 `feat/dsh-agent`
- 被验证程序：已安装的 DSH `0.3.0-rc.4`，CLI `--version` 输出 `0.3.0-rc.4`
- 平台：Windows amd64，PowerShell / 本地 ACP 子进程
- 结论：**G0 通过。** 按 [ADR-0001](adr-0001-dsh-acp.md) 选 ACP 进入 M1；M0 未改产品代码。

## 1. 环境与安全边界

- 用一次性目录 `F:\WorkSpace\dsh-research\magi-dock\.tools\m0\dsh-home` 作 `DSH_HOME`，独立空目录 `.tools\m0\workspace` 作会话 cwd；不读取/不写入用户的真实会话历史。
- 本机 PATH 没有 `dsh`。M0 用已安装 Desktop 包里的运行时启动：设置 `ELECTRON_RUN_AS_NODE=1`，执行 `DSH_NODE_EXECUTABLE "@deepseek-ai/dsh/lib/bin.js" --profile acp`，移除 `DSH_PROFILE`/`DSH_PROFILE_DIR`，设置隔离的 `DSH_HOME`。**这只是 M0 启动手段，不是 M1 的产品分发方案。**
- 独立 `DSH_HOME` 首次 `--profile acp --help` 自动生成了 `profiles/acp`；之后可直接启动 ACP。profile 的 `package.json` 显示 bundles 为 `@deepseek-ai/dsh-base`、`@deepseek-ai/dsh-acp-app`。
- 第一次无凭据 `session/prompt` 得到 JSON-RPC `-32603`：默认 `deepseek-official` 路由无 API key。为取得真实回复，**临时**把本机已登录 DSH 的 `.credentials.yaml` 复制到一次性隔离 home，使 `session/new` 的 `model.options` 出现已登录的 `deepseek-account` 分组；通过公开 `session/set_config_option` 选择 `deepseek-account`/`deepseek-flash` 后才发起需要模型/工具的测试。凭据值从未打印、未进入 fixture/文档，临时的隔离副本在采样后删除，原件时间戳未变。本文正文提到的 `DEEPSEEK_API_KEY` 只是 DSH 错误文本中的名字，不是任何密钥值。
- 真实模型有随机性；命令内容/结果字符串仅为 M0 采样，不是将来测试的固定预期。

## 2. 执行过的场景

夹具位于 [internal/workbench/testdata/dsh/acp](../../internal/workbench/testdata/dsh/acp/README.md)，均为 DSH **stdout 入站帧**，已统一替换 UUID、toolCallId 和隔离工作区路径。客户端发出的请求和决定不在 NDJSON 文件中，记录如下。客户端请求 id 从 1 递增；通用参数：initialize `protocolVersion:1`、`clientCapabilities.fs/terminal=false`、`clientInfo:{name:"magi-dock-m0-probe",version:"0.0.0"}`；new/resume 的 cwd 为隔离 workspace、`mcpServers:[]`。

| 场景 | 客户端动作（除 initialize 外） | 实测结果 | fixture |
|---|---|---|---|
| 启动、握手、新建 | `session/new`；结束时关闭 stdin；此场景未调用 session/close | `initialize` 返回协议 1 与 capabilities；`session/new` 返回 UUID `sessionId` 与 configOptions；stdin 关闭后退出码 0，总计约 2.2s（含启动） | `initialize-new.jsonl` |
| 纯文本回复 | `session/set_config_option(model → 不透明字符串 ["deepseek-account","deepseek-flash"])`；同法把 `reasoning_effort` 设 `low`；`session/prompt` 文本："Reply with exactly the single word PONG..."；最后 `session/close` | `agent_thought_chunk`、`agent_message_chunk`(“PONG”)、`usage_update`；prompt 结果 `{"stopReason":"end_turn"}`；close `{}`；退出 0 | `prompt-text.jsonl` |
| 工具 + 权限允许 | 选择账号模型/low 后，prompt 要求以 `pwsh` 工具、`sandbox_permissions:"danger-full-access"` 执行无副作用 `Write-Output 'DSH_ALLOW_OK'`；收到服务端 request id `0` 后回 `selected` + `optionId:"allow-once"`；`session/close` | 先见 `tool_call`(title pwsh, kind other, status in_progress, rawInput 含 command/sandbox/justification)；`session/request_permission` options 为 allow-once/kind allow_once、reject-once/kind reject_once；允许后 `tool_call_update.status=completed` 文本 `DSH_ALLOW_OK`；最终回复 `DSH_ALLOW_OK`，stopReason `end_turn`；退出 0 | `permission-allow.jsonl` |
| 工具 + 权限拒绝 | 同上，但服务端 request id `0` 回 `selected` + `optionId:"reject-once"` | `tool_call_update.status=failed`，文本说明用户拒绝升级且不得绕过；模型回复 `DENIED`；prompt 仍 `end_turn`；未执行 `Write-Output` 的命令结果；close `{}`；退出 0 | `permission-reject.jsonl` |
| 运行中取消 + 继续 | prompt 要求以 `danger-full-access` 执行 `Start-Sleep -Seconds 30; Write-Output 'DSH_CANCEL_DONE'`；先允许 `allow-once`；**在允许应答后 1 秒**发送无 id 的 `session/cancel {sessionId}`；随后发一个普通 prompt "Reply with exactly ALIVE..." | 取消后同一 toolCallId 的 `tool_call_update.status=failed` 文本 `Error: tool call aborted`；原 prompt 结果 `{"stopReason":"cancelled"}`；随后新 prompt 返回 `ALIVE`+usage+`end_turn`；close `{}`；退出 0 | `cancel-and-follow-up.jsonl` |
| 重启后列出/恢复/继续 | 新进程 A：init → `session/list {}` → `session/resume {sessionId,cwd,mcpServers:[]}` → 静默等 2s → prompt "Reply with exactly RESUMED_OK..." → close。进程 B 在 A 持有期间仅 init → 尝试 resume 同一 id | A：list 返回 8 个 `{sessionId,cwd}`；resume 成功返回持久化 configOptions（当前 model 仍 `deepseek-account`/`deepseek-flash`，effort `low`）；2s 内 0 条 `session/update`（无回放）；恢复后 prompt 返回 `RESUMED_OK`/`end_turn`；close `{}`；A 退出 0。B：error `-32603` `Internal error`，`data.details` 为 `session "…" is already owned by an active write handle`；B 退出 0 | `session-resume.jsonl`、`session-resume-busy.jsonl` |

补充观察：

- 普通沙箱内尝试写 workspace 之外的文件时，DSH 没有发 `request_permission`，而是直接把沙箱拒绝作为 `tool_call_update.status=failed` 返回。只有模型显式请求升级到 `danger-full-access` 才触发本版本的 `session/request_permission`。因此 UI 不能把所有 failed 的工具行都解释成“用户拒绝”。
- 一次早期工具探针因为该 workspace 的 Windows ACL 授权问题，模型自行加载诊断技能并经用户允许执行修复；该次是探索过程，含与本协议无关的大量噪声，**未**作为 fixture 提交。修复仅涉及 `.tools` 临时工作区，与产品代码无关。
- 没有显式 `session/close` 时关闭 stdin，DSH 也以 0 退出（`initialize-new.jsonl` 的场景）；已显式 close 后的退出均为 0。各次 stderr 仅有 `[llm-deepseek-account] model listing ... loaded 2 model(s)...` 一类诊断；没有非 JSON 内容进入 stdout 被误当协议。

## 3. 对外发出的关键 JSON 形态

以下为实际使用且成功的形状（id/值取自场景，不包含凭据）：

```json
{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":1,"clientCapabilities":{"fs":{"readTextFile":false,"writeTextFile":false},"terminal":false},"clientInfo":{"name":"magi-dock-m0-probe","version":"0.0.0"}}}
{"jsonrpc":"2.0","id":2,"method":"session/new","params":{"cwd":"<isolated-workspace>","mcpServers":[]}}
{"jsonrpc":"2.0","id":3,"method":"session/set_config_option","params":{"sessionId":"<id>","configId":"model","value":"[\"deepseek-account\",\"deepseek-flash\"]"}}
{"jsonrpc":"2.0","id":4,"method":"session/set_config_option","params":{"sessionId":"<id>","configId":"reasoning_effort","value":"low"}}
{"jsonrpc":"2.0","id":5,"method":"session/prompt","params":{"sessionId":"<id>","prompt":[{"type":"text","text":"..."}]}}
{"jsonrpc":"2.0","id":0,"result":{"outcome":{"outcome":"selected","optionId":"allow-once"}}}
{"jsonrpc":"2.0","method":"session/cancel","params":{"sessionId":"<id>"}}
{"jsonrpc":"2.0","id":2,"method":"session/list","params":{}}
{"jsonrpc":"2.0","id":3,"method":"session/resume","params":{"sessionId":"<id>","cwd":"<isolated-workspace>","mcpServers":[]}}
{"jsonrpc":"2.0","id":6,"method":"session/close","params":{"sessionId":"<id>"}}
```

重要：服务端请求的 `id:0` 与客户端 id 可处于同一数值范围，响应必须按方向和是否带 `method` 区分；`outcome.outcome` 只能是 `selected` 或文档/库支持的其它标准形状（本探测只验证了 selected）。没有尝试任何 allow_always；选项里也没有。

## 4. M0 任务对照

| 计划项 | 状态 | 说明 |
|---|---|---|
| M0.1 隔离环境与探针 | 完成 | 隔离 home/workspace；临时探针为 Python 标准库子进程 + 行读取；不作为产品依赖。临时凭据副本已删 |
| M0.2 启动与 stdio 契约 | 部分完成 | 验证了 `--help`、`--version`、完整 JSON 行、stderr 分离、stdin EOF 后 exit 0；未测 POSIX 信号与所有异常退出路径 |
| M0.3 最小对话 | 完成 | 真实模型：文本、思考、usage、stopReason、配置设置、close；见 `prompt-text.jsonl` |
| M0.4 权限与取消 | 完成（核心路径） | 允许、拒绝、取消后继续均真实通过；未测一直允许/取消应答竞态/多请求并发 |
| M0.5 恢复、列表与占用 | 完成 | 新进程 list/resume 无历史回放；继续 prompt；双进程 busy 错误；见 fixture |
| M0.6 决策输入 | 完成（决定不扩展） | 观察 model/reasoning 配置可用；本次首发范围不需要问答/权限预设/plan/goal，因此未做 SDK 探针，保留为 M5 触发项。不能用本记录声称 SDK 已验证 |
| M0.7 ADR + 脱敏 fixture | 完成 | [ADR-0001](adr-0001-dsh-acp.md) + 7 个 NDJSON fixture + README |

## 5. G0 结论

| G0 条件 | 结果 |
|---|---|
| initialize/session/new/session/prompt/cancel/close 在至少一个目标平台真实跑通，stdout 无协议外噪声 | **PASS**：Windows amd64、DSH 0.3.0-rc.4；实际用 `session/cancel` 通知取消并拿到 cancelled；stdout 行全部可解析为 JSON |
| 权限请求能人工允许和拒绝 | **PASS**：真实 request_permission，allow-once→工具 completed；reject-once→工具 failed、模型 DENIED、轮次结束。仅一次性选项 |
| 杀/停进程后能用原 id 恢复（或明确可接受替代） | **PASS（恢复路径）**：先关闭/退出旧进程，新进程 list/resume 同一 id 成功并继续 prompt；未验证 POSIX 信号，但产品可用 `session/close`+stdin EOF 正常释放写句柄 |
| 真实帧说明基础回复/工具事件可映射到 Magi Dock | **PASS**：文本/思考 chunk、usage、tool_call/update、permission 请求都有实际样本；UI 映射工作量在 M2，基本模型足够 |

**G0 通过，进入 M1。** 本结论仅针对 ACP 在 Windows 的 MVP 路径。以下内容明确未验证，保留为后续风险：

- Linux/macOS 实机、Windows ARM64、Intel macOS；单/双进程在真实用户环境安装的 DSH CLI 分发；账号凭据在隔离 home 的正式登录流程（M0 只是复用已有登录做模型采样）。
- ACP 的其他更新类型（plan/command/title 等，本版本默认没有）、图片/音频 prompt、MCP 服务器、多 prompt 并发、权限允许后立即取消或进程在审批中退出。
- 原生日志读取、历史回放、外部已存在会话列表（M0 已再次确认 ACP 不提供回放/列表只有 id+cwd；按计划推迟 M3/M6）。
- SDK JSON-RPC 的任何行为（未发请求）；M5 若触发，需另做探针。
