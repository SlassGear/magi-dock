// Codex app-server adapter. Works on ThreadItem.type + id; unknown item
// types become generic tool rows, so new Codex tools render without changes.
import { changesBlock } from "./changes";
import { imageMedia } from "./claude";
import {
  list,
  record,
  text,
  type Media,
  type StepStatus,
  type Tool,
  type ToolStatus,
} from "./model";
import type { Context, Draft } from "./reducer";
import { asyncQuestions } from "./questions";
import { unwrapShell } from "./summarize";

// The files a unified diff touches, in order.
export function changedFiles(diff: string): string[] {
  const out: string[] = [];
  for (const line of diff.split("\n")) {
    const m =
      /^\+\+\+ (?:b\/)?(.+)$/.exec(line) ??
      /^diff --git a\/.+ b\/(.+)$/.exec(line);
    if (m && m[1] !== "/dev/null" && !out.includes(m[1])) out.push(m[1]);
  }
  return out;
}

// What an auto-review looked at, in a few words.
export function reviewTarget(action: Record<string, unknown>): string {
  switch (action.type) {
    case "command":
      return unwrapShell(text(action.command));
    case "execve":
      return [text(action.program), ...list(action.argv).map(text).slice(1)]
        .join(" ")
        .trim();
    case "applyPatch": {
      const files = list(action.files).length;
      return files === 1 ? "a file change" : `changes to ${files} files`;
    }
    case "networkAccess":
      return "network access to " + (text(action.host) || text(action.target));
    case "mcpToolCall":
      return `${text(action.server)} · ${text(action.toolTitle) || text(action.toolName)}`;
    case "requestPermissions":
      return text(action.reason) || "more permissions";
    case "writeStdin":
      return "input to a running command";
  }
  return text(action.type);
}

// All of a denied action: what the user would allow.
function deniedAction(action: Record<string, unknown>): string[] {
  const lines = [reviewTarget(action)];
  switch (action.type) {
    case "applyPatch":
      lines.push(...list(action.files).map(text));
      break;
    case "networkAccess":
      if (action.target)
        lines.push(`${text(action.target)} · ${text(action.protocol)}`);
      break;
    case "mcpToolCall":
      lines[0] = [action.server, action.connectorName, action.toolName]
        .map(text)
        .filter(Boolean)
        .join(" · ");
      break;
    case "requestPermissions":
      lines.push(JSON.stringify(action.permissions));
      break;
    case "writeStdin":
      lines.push(text(action.stdin));
      break;
    case "execve":
      lines[0] = [text(action.program), JSON.stringify(action.argv)].join(" ");
      break;
    case "command":
      break;
    default:
      // A kind this page does not know: as Codex sent it.
      return [JSON.stringify(action)];
  }
  if (action.cwd) lines.push("in " + text(action.cwd));
  return lines;
}

// Longer than this cannot be allowed from here (codex_denials.go).
const DENIED_MAX = 16 * 1024;

const REVIEW_WORDS: Record<string, string> = {
  approved: "approved",
  denied: "denied",
  timedOut: "timed out on",
  aborted: "stopped reviewing",
};

const num = (v: unknown) => (typeof v === "number" ? v : undefined);

function status(v: unknown, completed: boolean): ToolStatus {
  switch (text(v)) {
    case "inProgress":
    case "in_progress":
      return completed ? "ok" : "running";
    case "completed":
      return "ok";
    case "failed":
    case "error":
      return "failed";
    case "declined":
    case "rejected":
      return "declined";
    case "interrupted":
    case "cancelled":
      return "interrupted";
  }
  return completed ? "ok" : "running";
}

// Text from Codex / MCP content arrays without depending on each item schema.
export function outputText(v: unknown): string {
  if (typeof v === "string") return v;
  if (Array.isArray(v))
    return v
      .map((x) => {
        const c = record(x);
        return typeof x === "string" ? x : text(c.text ?? c.content ?? "");
      })
      .filter(Boolean)
      .join("\n");
  const r = record(v);
  if (r.content !== undefined) return outputText(r.content);
  if (typeof r.text === "string") return r.text;
  return v == null ? "" : JSON.stringify(v, null, 2);
}

function outputMedia(v: unknown): Media[] {
  const items = Array.isArray(v) ? v : list(record(v).content);
  return items
    .map(record)
    .filter((c) => c.type === "image" || c.type === "inputImage")
    .map((c): Media =>
      c.omitted === true
        ? imageMedia(c)
        : c.data
          ? {
              kind: "data",
              src: `data:${text(c.mimeType) || "image/png"};base64,${text(c.data)}`,
            }
          : { kind: "url", url: text(c.url ?? c.imageUrl) },
    );
}

export function codexTool(
  it: Record<string, unknown>,
  completed: boolean,
): Tool {
  const type = text(it.type);
  const base = { nativeType: type, raw: it, durationMs: num(it.durationMs) };
  const s = status(it.status, completed);
  switch (type) {
    case "commandExecution": {
      const exitCode = num(it.exitCode);
      return {
        ...base,
        name: "Shell",
        input: { command: it.command, cwd: it.cwd, actions: it.commandActions },
        status:
          s === "ok" && exitCode !== undefined && exitCode !== 0 ? "failed" : s,
        output: text(it.aggregatedOutput) || undefined,
        exitCode,
      };
    }
    case "fileChange": {
      const changes = list(it.changes).map(record);
      const added = changes.every((c) => record(c.kind).type === "add");
      return {
        ...base,
        name: added ? "Write" : "Edit",
        input: { paths: changes.map((c) => text(c.path)) },
        status: s,
        diff: changes
          .map(
            (c) =>
              `--- a/${text(c.path)}\n+++ b/${text(c.path)}\n${text(c.diff)}`,
          )
          .join("\n"),
      };
    }
    case "mcpToolCall": {
      const error = record(it.error);
      return {
        ...base,
        name: `${text(it.server)} · ${text(it.tool)}`,
        input: it.arguments,
        status: error.message ? "failed" : s,
        output: text(error.message) || outputText(it.result) || undefined,
        media: outputMedia(it.result),
      };
    }
    case "dynamicToolCall":
      return {
        ...base,
        name: text(it.tool) || type,
        input: it.arguments,
        status: it.success === false ? "failed" : s,
        output: outputText(it.contentItems) || undefined,
        media: outputMedia(it.contentItems),
      };
    case "collabAgentToolCall": {
      // Waiting on, messaging or closing subagents.
      const threads = list(it.receiverThreadIds).map(text).filter(Boolean);
      return {
        ...base,
        name: "Subagents",
        input: { description: it.tool, prompt: it.prompt, model: it.model },
        status: s,
        threadId: threads.length === 1 ? threads[0] : undefined,
      };
    }
    case "webSearch": {
      const action = record(it.action);
      return {
        ...base,
        name: "WebSearch",
        input: { query: it.query || action.query, url: action.url },
        status: s,
        output:
          list(it.results)
            .map(record)
            .map((r) =>
              [text(r.title), text(r.url)].filter(Boolean).join(" — "),
            )
            .join("\n") || undefined,
      };
    }
    case "imageView":
      return {
        ...base,
        name: "ViewImage",
        input: { path: it.path },
        status: s,
        media: it.path ? [{ kind: "path", path: text(it.path) }] : undefined,
      };
    case "imageGeneration":
      return {
        ...base,
        name: "GenerateImage",
        input: { prompt: it.revisedPrompt },
        status: it.failure ? "failed" : s,
        output: it.failure ? outputText(it.failure) : undefined,
        media: it.savedPath
          ? [{ kind: "path", path: text(it.savedPath) }]
          : undefined,
      };
    case "functionCallOutput":
      return {
        ...base,
        name: text(it.name) || type,
        status: s,
        output: outputText(it.output) || undefined,
      };
  }
  // Generic: any future tool-like item.
  const { id: _id, type: _type, status: st, ...input } = it;
  return {
    ...base,
    name: type || "item",
    input,
    status: status(st, completed),
    output: outputText(it.output ?? it.result) || undefined,
  };
}

const stepStatus = (v: unknown): StepStatus =>
  v === "completed"
    ? "completed"
    : v === "inProgress" || v === "in_progress"
      ? "in_progress"
      : "pending";

function item(
  d: Draft,
  it: Record<string, unknown>,
  completed: boolean,
  ctx: Context,
) {
  const id = text(it.id);
  if (!id) return;
  const type = text(it.type);
  if (
    !completed &&
    !ctx.history &&
    (type === "userMessage" || type === "agentMessage" || type === "reasoning")
  )
    d.cutOff(id);
  switch (type) {
    case "userMessage": {
      const parts = list(it.content).map(record);
      const body = parts
        .filter((c) => c.type === "text")
        .map((c) => text(c.text))
        .join("\n");
      const media = parts.flatMap((c): Media[] =>
        c.type === "image"
          ? [
              c.omitted === true
                ? imageMedia(c)
                : { kind: "url", url: text(c.url) },
            ]
          : c.type === "localImage"
            ? [{ kind: "path", path: text(c.path) }]
            : [],
      );
      const block = {
        key: id,
        kind: "user" as const,
        text: body,
        media: media.length ? media : undefined,
        local: false,
        // History marks a later user message in a turn as steered into it.
        steered: it.workbenchSteered === true || undefined,
      };
      const echo = ctx.history
        ? undefined
        : d.find((b) => b.local === true && b.kind === "user");
      if (echo)
        d.replace(echo.key, {
          ...block,
          steered: block.steered ?? echo.steered,
        });
      else d.upsert(block);
      return;
    }
    case "agentMessage": {
      const body = text(it.text);
      const questions = asyncQuestions(it);
      if (body || questions || d.get(id))
        d.upsert({
          key: id,
          kind: "assistant",
          text: body || undefined,
          streaming: !completed,
          cutOff: completed && d.get(id)?.cutOff ? false : undefined,
          questions,
        });
      return;
    }
    case "reasoning": {
      const summary = list(it.summary).map(text).filter(Boolean);
      const body = (summary.length ? summary : list(it.content).map(text)).join(
        "\n\n",
      );
      if (completed && !body && !d.get(id)?.text) return d.remove(id);
      if (body || d.get(id))
        d.upsert({
          key: id,
          kind: "thinking",
          text: body || undefined,
          streaming: !completed,
        });
      return;
    }
    case "plan":
      d.upsert({
        key: id,
        kind: "plan",
        text: text(it.text),
        streaming: !completed,
      });
      return;
    case "contextCompaction":
      d.upsert({ key: id, kind: "notice", text: "Context compacted" });
      return;
    case "enteredReviewMode":
    case "exitedReviewMode":
      d.upsert({
        key: id,
        kind: "notice",
        text:
          (type === "enteredReviewMode"
            ? "Entered review mode"
            : "Exited review mode") +
          (it.review ? ` · ${text(it.review)}` : ""),
      });
      return;
    case "subAgentActivity": {
      // A subagent's row, one per thread: its tool calls show under it.
      const thread = text(it.agentThreadId);
      const path = text(it.agentPath);
      if (!thread) {
        d.upsert({
          key: id,
          kind: "notice",
          text: [path, text(it.kind)].filter(Boolean).join(" · "),
        });
        return;
      }
      const kind = text(it.kind);
      d.upsert({
        key: subagentKey(thread),
        kind: "tool",
        tool: {
          name: "Agent",
          input: { description: path.split("/").pop() || path || "subagent" },
          status:
            kind === "completed"
              ? "ok"
              : kind === "interrupted"
                ? "interrupted"
                : "running",
          threadId: thread,
          nativeType: type,
        },
      });
      return;
    }
    case "hookPrompt":
      d.upsert({ key: id, kind: "notice", text: "Hook prompt" });
      return;
  }
  d.upsert({ key: id, kind: "tool", tool: codexTool(it, completed) });
}

// The row of a Codex subagent, by its thread.
export const subagentKey = (thread: string) => "agent:" + thread;

// A Codex subagent's tool item (the server tags its thread's records): a
// line under the subagent's row.
function childItem(
  d: Draft,
  thread: string,
  method: string,
  it: Record<string, unknown>,
) {
  const id = text(it.id);
  if (!id || (method !== "item/started" && method !== "item/completed")) return;
  const parent = subagentKey(thread);
  if (!d.get(parent))
    d.upsert({
      key: parent,
      kind: "tool",
      tool: { name: "Agent", status: "running", threadId: thread, input: {} },
    });
  d.upsert({
    key: id,
    kind: "tool",
    parent,
    tool: codexTool(it, method === "item/completed"),
  });
}

export function applyCodex(
  d: Draft,
  data: Record<string, unknown>,
  ctx: Context,
) {
  const p = record(data.params);
  const method = text(data.method);
  const child = text(data.workbenchChild);
  if (child) return childItem(d, child, method, record(p.item));
  // History: how many of a subagent's tool items were left out.
  if (method === "workbench/subagent") {
    d.patch(subagentKey(text(p.threadId)), {
      earlier: Number(p.earlier) || undefined,
      earlierMore: p.more === true || undefined,
    });
    return;
  }
  switch (method) {
    case "item/started":
    case "item/completed":
      item(d, record(p.item), method === "item/completed", ctx);
      if (record(p.item).type === "agentMessage" && p.turnId)
        d.patch(text(record(p.item).id), { cut: text(p.turnId) });
      return;
    case "turn/plan/updated": {
      const key = "plan:" + text(p.turnId);
      d.remove(key);
      d.upsert({
        key,
        kind: "plan",
        local: true,
        text: text(p.explanation) || undefined,
        steps: list(p.plan)
          .map(record)
          .map((s) => ({ text: text(s.step), status: stepStatus(s.status) })),
      });
      return;
    }
    case "turn/completed": {
      const turn = record(p.turn);
      const id = text(turn.id);
      if (!id || turn.status === "inProgress") return;
      if (!ctx.history)
        d.settle(turn.status === "completed" ? "ok" : "interrupted");
      d.upsert({
        key: "turn:" + id,
        kind: "turn",
        durationMs: num(turn.durationMs),
        text: text(turn.status),
      });
      const error = record(turn.error);
      if (turn.status === "failed" && error.message)
        d.upsert({
          key: "turn-error:" + id,
          kind: "error",
          text: text(error.message),
        });
      if (turn.status === "interrupted")
        d.upsert({
          key: "turn-interrupted:" + id,
          kind: "notice",
          text: "Interrupted by user",
        });
      // A turn another client was still running can read back as
      // interrupted; its real end replaces that.
      else d.remove("turn-interrupted:" + id);
      return;
    }
    case "error": {
      const message = text(record(p.error).message) || text(p.message);
      if (!message) return;
      // A lost stream Codex will try again: a passing state, not a failure.
      if (p.willRetry === true) {
        d.upsert({
          key: "error:" + ctx.seq,
          kind: "notice",
          tone: "warn",
          text: reconnecting(record(p.error), message),
          local: true,
        });
        return;
      }
      d.upsert({
        key: "error:" + ctx.seq,
        kind: "error",
        text: message,
        local: true,
      });
      return;
    }
    // A running MCP tool's progress message.
    case "item/mcpToolCall/progress":
      d.patchTool(text(p.itemId), { progress: text(p.message) || undefined });
      return;
    // What the turn changed so far, as one diff: shown after the latest
    // change, so it ends up just before the turn's end.
    case "turn/diff/updated": {
      const diff = text(p.diff);
      const key = "changes:" + text(p.turnId);
      d.remove(key);
      if (!diff.trim()) return;
      d.upsert(changesBlock(key, diff, changedFiles(diff)));
      return;
    }
    // A hook that failed, blocked a step or stopped the turn says so.
    case "hook/completed": {
      const run = record(p.run);
      const status = text(run.status);
      const said = list(run.entries)
        .map(record)
        .filter((e) => ["warning", "error", "stop"].includes(text(e.kind)))
        .map((e) => text(e.text))
        .filter(Boolean);
      if (status === "completed" && !said.length) return;
      const what =
        status === "blocked"
          ? "blocked this step"
          : status === "stopped"
            ? "stopped the turn"
            : status === "failed"
              ? "failed"
              : "said";
      // What the hook said explains it; its status message ("Loading …")
      // only names what it was doing.
      const message = [...said, text(run.statusMessage)].filter(Boolean)[0];
      d.upsert({
        key: "hook:" + (text(run.id) || ctx.seq),
        kind: "notice",
        tone: status === "completed" ? undefined : "warn",
        text: `The ${text(run.eventName)} hook ${what}${message ? `: ${message}` : ""}`,
        local: true,
      });
      return;
    }
    // Codex's auto-review deciding an approval request in the user's place.
    case "item/autoApprovalReview/completed": {
      const review = record(p.review);
      const status = text(review.status);
      const risk = text(review.riskLevel);
      const action = record(p.action);
      const denied =
        status === "denied" &&
        !!p.reviewId &&
        !!action.type &&
        new TextEncoder().encode(JSON.stringify(action)).length <= DENIED_MAX;
      const [target, ...rest] = denied
        ? deniedAction(action)
        : [reviewTarget(action)];
      const head = `Auto-review ${REVIEW_WORDS[status] ?? status}${target ? ": " + (!denied && target.length > 160 ? target.slice(0, 159) + "…" : target) : ""}${risk ? ` (${risk} risk)` : ""}`;
      d.upsert({
        key: "review:" + (text(p.reviewId) || ctx.seq),
        kind: "notice",
        tone: status === "approved" ? undefined : "warn",
        text: [head, ...rest, text(review.rationale)]
          .filter(Boolean)
          .join("\n"),
        denied: denied && !ctx.history ? text(p.reviewId) : undefined,
        local: true,
      });
      return;
    }
    case "warning":
    case "configWarning":
    case "deprecationNotice":
    case "guardianWarning": {
      const message = text(p.message) || text(p.summary);
      // Auto-review decisions are shown from their own records.
      if (
        method === "guardianWarning" &&
        /^Automatic approval review /.test(message)
      )
        return;
      // Startup warnings repeat on every resume; keep one per text.
      if (message)
        d.upsert({
          key: "warn:" + message.slice(0, 200),
          kind: "notice",
          tone: "warn",
          text: message,
          local: true,
        });
      return;
    }
    case "thread/compacted":
      d.upsert({
        key: "compacted:" + ctx.seq,
        kind: "notice",
        text: "Context compacted",
        local: true,
      });
      return;
    case "model/rerouted":
      d.upsert({
        key: "rerouted:" + ctx.seq,
        kind: "notice",
        tone: "warn",
        text: `Model rerouted to ${text(p.toModel)}`,
        local: true,
      });
      return;
  }
}

// A Codex retry in words, as the status line says it (progress.go):
// "Reconnecting to the model (1/5) · Selected model is at capacity".
export function reconnecting(
  error: Record<string, unknown>,
  message: string,
): string {
  let out = "Reconnecting to the model";
  const attempt = /(\d+)\s*\/\s*(\d+)/.exec(message);
  if (attempt) out += ` (${attempt[1]}/${attempt[2]})`;
  let why = text(error.additionalDetails).trim();
  const end = why.indexOf(". ");
  if (end > 0) why = why.slice(0, end);
  why = why.replace(/\.$/, "");
  return why ? `${out} · ${why}` : out;
}
