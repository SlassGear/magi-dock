# DSH ACP M0 fixtures

These are **inbound stdout frames captured from a real DSH ACP process**, not hand-written examples.

- Captured: 2026-12-23, Windows amd64.
- DSH runtime: `0.3.0-rc.4` (Desktop package); profile `acp`; agent info reports `deepseek-harness-acp` `0.0.1`.
- Launch: packaged Electron executable with `ELECTRON_RUN_AS_NODE=1`, `@deepseek-ai/dsh/lib/bin.js --profile acp`, a disposable `DSH_HOME`, and a dedicated workspace.
- Model route used for prompts: the logged-in `deepseek-account` route, `deepseek-flash`, reasoning effort `low`. The default route in a fresh profile is different and failed with a missing API key until switched through `session/set_config_option`.
- These files contain only frames received from DSH. Client requests and server-request responses are described in the M0 validation record under the workspace-external `.tools/docs/research/`.

## Sanitization

Every file was normalized independently:

- UUIDs (session, message and other ids) become `00000000-0000-4000-8000-00000000000N`, preserving consistency within the file.
- `toolCallId` values become `call_probe_N`.
- The isolated Windows workspace path becomes `C:\work\dsh-m0\workspace`.

Protocol names, statuses, option ids, model/effort values, content text and numeric usage are unchanged. No credentials or real user session data are included.

## Files

| File | Scenario | Frames worth checking |
|---|---|---|
| `initialize-new.jsonl` | initialize, session/new | `protocolVersion:1`, capabilities, no auth methods; new returns only `sessionId` and `configOptions` |
| `prompt-text.jsonl` | new, set model + effort, simple prompt | `agent_thought_chunk`, `agent_message_chunk`, `usage_update`, `stopReason:end_turn` |
| `permission-allow.jsonl` | harmless elevated command, user selects `allow-once` | `tool_call`, server `session/request_permission`, `tool_call_update` completed, final reply |
| `permission-reject.jsonl` | same request, user selects `reject-once` | failed tool update with rejection text; model replies `DENIED`; prompt still ends with `end_turn` |
| `cancel-and-follow-up.jsonl` | allow a 30-second sleep, send `session/cancel` after one second, then prompt again | failed tool update `Error: tool call aborted`; prompt result `stopReason:cancelled`; a later prompt returns `ALIVE` and `end_turn` |
| `session-resume.jsonl` | fresh process: initialize, session/list, session/resume, prompt, close | list entries contain only `sessionId` and `cwd`; resume returns persisted `configOptions`; new prompt after resume works |
| `session-resume-busy.jsonl` | second process initializes, then resumes a session held by the first process | JSON-RPC error `-32603`, `data.details` says the session is already owned by an active write handle |

The corresponding outgoing requests and the pass/fail observations are recorded in [M0 DSH ACP validation](../../../../../../.tools/docs/research/m0-dsh-acp-validation.md) and [ADR-0001](../../../../../../.tools/docs/research/adr-0001-dsh-acp.md).
