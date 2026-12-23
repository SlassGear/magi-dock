# M2 启动交接：DSH 核心交互闭环

- 交接日期：2026-12-23
- 仓库：`F:\WorkSpace\dsh-research\magi-dock\magi-dock`
- M1 代码基线：`feat/dsh-agent`，最后代码提交 `e74b7db`（其后仅有本交接和能力表文档提交）
- 基线 `main`：`34dd0f0`
- 里程碑计划：研究分支 `research/dsh-integration-feasibility` 的 `docs/research/dsh-integration-development-plan.md`，归档提交 `0e6b735`（已含 M1 review 调整与各 milestone capability archive）

## 1. 新 session 如何继承上下文

新 session 不会自动记住旧对话。可继承的是仓库里的分支、提交、文档和可重复测试；因此用“交接文档 + 明确基线 + 开场提示词”启动，而不是依赖模型记忆。

建议在仓库根重新开 session，并使用新的开发分支（若 M1 已合入 main，可从 main 开；当前尚未合并，应从 M1 分支开）：

```powershell
git switch feat/dsh-agent
git status --short          # 应为空
git log -1 --oneline        # M1 基线；文档提交可在其后
git switch -c feat/dsh-m2
```

新 session 的第一条消息不要只说“继续 M2”，至少给出：

1. 仓库路径、当前分支 `feat/dsh-m2` 和 M1 基线 `e74b7db`；
2. 必读文档（见 §2）；
3. TDD 约束（先提交 red，后 green，不把真实模型调用写进普通单测）；
4. 初始边界（先做 M2.1/M2.2/M2.3，或由人指定第一项；不得顺手做 M3）。

## 2. 新 session 必读顺序

1. `docs/research/m2-start-handoff.md`（本文）
2. `docs/research/dsh-tdd-strategy.md`
3. `docs/research/adr-0001-dsh-acp.md`、`docs/research/m0-dsh-acp-validation.md`
4. `docs/research/m1-dsh-implementation.md`、`docs/research/dsh-m1-review-followup.md`
5. 研究分支的 `docs/research/dsh-integration-development-plan.md`，重点 M2.1–M2.8、G2 与 capability archive

研究分支文档在当前 feat 分支没有工作树文件时，可直接读：

```powershell
git show research/dsh-integration-feasibility:docs/research/dsh-integration-development-plan.md
```

## 3. M2 起点与不可遗忘的 carry-over

- M1 已交付实验性 ACP 纯文本回合：session.new、文本发送、思考/文本增量、usage、model/effort、cancel 基础发送、当前 Magi Dock 进程内事件缓存历史。
- M1 最后验证：`TestDsh*` 9 项通过；`internal/workbench -skip TestGlobalRulesAreCopiedOnlyWhereAsked` 通过；`go vet ./...`、`cmd/magi-dock`、`tsc -b`、Vitest 94 文件 653 测试通过。既有 Windows symlink 环境失败不要误算成 DSH 回归。
- **M2.1/M2.2**：移除 DSH `native` tool 事件落到 `applyAgy` 的错误回落；新增 DSH 专属 adapter，按真实 fixture 映射 tool_call/tool_call_update、文本、思考、usage。
- **M2.3**：用审批卡替换 M1 对 `session/request_permission` 的 `-32601` 兜底；必须验证允许/拒绝/取消、会话归属、并发和幂等。
- **M2.4**：按 capability manifest 统一裁剪；侧聊不得落入 Codex `thread/fork`；图片附件、fork/plan/goal/commands/warm start 等不能留可点失败入口；后端也要拒绝。
- **M2.5/M2.6**：取消/停止竞态、重复中断、请求期间进程退出、超时与永久 running 防护。
- **M2.7 包含 M1-REV-05**：统一串行化 `dshApplyOptions`（PATCH live 与 send/applyOptions 不能并行互相覆盖），响应原子更新 `effective/applied`，处理部分失败并补乱序测试。Review #8 的 per-model effort 差异也在 M2.7 随真实元数据复查。
- **不要顺手做 M3**：M1 `dshHistory` 的事件缓存仍是临时视图；持久历史、重启恢复、索引分页/游标校验属于 M3。M2 只需避免把临时缓存伪装成持久存储。

## 4. 建议的第一步（可在新 session 原样使用）

1. 新建 `feat/dsh-m2` 分支并确认工作树干净。
2. 读 §2 文档，输出当前 HEAD、M1 能力/已知问题，以及首轮要做的 M2.1/M2.2/M2.3 的验收清单；先不改代码。
3. 为第一个小切片先写会失败的 Go/前端测试并单独提交 `red(...)`，再写最小实现提交 `green(...)`/`fix(...)`；不要将真实 DSH 凭据或真实模型采样作为默认 CI 测试。
4. 每一小切片运行相关单测；在阶段完成时再跑全量 Go/Web 回归和 gated real-DSH 手工验收。

## 5. 可直接粘贴到新 session 的开场提示词

```text
这是一个新的开发 session，继续 Magi Dock 接入 DSH（DeepSeek Harness）的 M2。

仓库：F:\WorkSpace\dsh-research\magi-dock\magi-dock
当前分支：feat/dsh-m2（从 feat/dsh-agent / M1 最后代码提交 e74b7db 开出）
基线 main：34dd0f0

请先按顺序阅读：
- docs/research/m2-start-handoff.md
- docs/research/dsh-tdd-strategy.md
- docs/research/dsh-m1-implementation.md
- docs/research/dsh-m1-review-followup.md
- 用 `git show research/dsh-integration-feasibility:docs/research/dsh-integration-development-plan.md` 阅读里程碑计划，重点 M2.1–M2.8、G2 和 capability archive。

约束：
- 所有新 DSH 代码沿用 TDD：先写会失败的测试并提交 red，提交最小 green 实现，再做重构；不要跳过 red。
- 不修改用户原始 DSH home/凭据；真实 DSH 验收只用一次性隔离 home 和临时凭据副本，绝不提交凭据、日志或真实采样。
- M2 范围是工具/思考/usage 的 DSH 专属 adapter、权限审批、取消/错误处理、capability 裁剪与配置竞态修复；不要顺手做 M3 的持久历史，也不要修改 M1 已冻结的无关模块。
- 保留现有三 Agent 的回归行为；一个既有 Windows symlink 环境失败 TestGlobalRulesAreCopiedOnlyWhereAsked 需要如实注明，不冒充 DSH 回归。

现在先做 M2.1/M2.2 的第一切片：检查工作树与基线测试，列出验收点。然后先写并提交一个 red 测试，证明 DSH tool 事件不得被 Antigravity adapter 处理，再开始实现。
```

## 6. 本次交接不包含

- 没有在此 session 里实现 M2 的任何生产代码或开始 M2 分支开发。
- 不承诺 DSH 未来版本兼容；当前仍以 `0.3.0-rc.4` 与 M0 fixtures 为契约。
