// ACP adapter, for Antigravity CLI (agy) and DeepSeek Harness (dsh). Maps
// `session/update` notifications (both live and replayed from `session/load` /
// `transcript.jsonl`) to protocol-neutral transcript blocks. dsh's are made by
// the server (internal/workbench/dsh_events.go) and name each block (itemId),
// so a block has the same key live and in history.
import { imageMedia } from "./claude";
import { lineDiff, withContext } from "./diff";
import {
  list,
  record,
  text,
  type Block,
  type Media,
  type Step,
  type StepStatus,
  type Tool,
  type ToolStatus,
} from "./model";
import type { Context, Draft } from "./reducer";

// A plan agy hands back for approval in plan mode: an artifact
// (implementation_plan.md) written with a request for feedback. agy asks
// for the decision only in words, so the plan shows as a plan block and the
// workbench offers the choices (see agyPendingPlan).
const AGY_PLAN = "agy:plan-handback:";

function planHandback(u: Record<string, unknown>): string {
  const args = record(u.args);
  if (record(args.ArtifactMetadata).RequestFeedback !== true) return "";
  return text(args.Content).trim();
}

// The plan agy handed back that waits for the user's decision: the latest
// one, when the server marks the session as waiting on a plan (it does so
// only when a plan-mode turn that handed one back ended) and no message was
// sent after it.
export function agyPendingPlan(
  blocks: Pick<Block, "key" | "kind">[],
  waiting: boolean,
): string | undefined {
  if (!waiting) return undefined;
  for (let i = blocks.length - 1; i >= 0; i--) {
    const b = blocks[i];
    if (b.kind === "user") return undefined;
    if (b.kind === "plan" && b.key.startsWith(AGY_PLAN)) return b.key;
  }
  return undefined;
}

function agyStatus(v: unknown, isUpdate: boolean): ToolStatus {
  switch (text(v)) {
    case "pending":
    case "in_progress":
    case "inProgress":
      return "running";
    case "completed":
      return "ok";
    case "failed":
    case "error":
      return "failed";
    case "declined":
    case "rejected":
      return "declined";
    case "cancelled":
    case "interrupted":
      return "interrupted";
  }
  return isUpdate ? "ok" : "running";
}

function agyToolName(u: Record<string, unknown>): string {
  const raw = text(u.name);
  switch (raw) {
    case "run_command":
      return "Shell";
    case "read_file":
      return "Read";
    case "write_file":
      return "Write";
    case "edit_file":
      return "Edit";
    case "search_web":
      return "WebSearch";
  }
  if (raw) return raw;
  const kind = text(u.kind);
  switch (kind) {
    case "execute":
      return "Shell";
    case "edit":
      return "Edit";
    case "read":
      return "Read";
    case "search":
      return "Search";
    case "fetch":
      return "WebFetch";
  }
  return text(u.title) || "Tool";
}

function agyToolInput(u: Record<string, unknown>): unknown {
  const raw = u.args ?? u.rawInput;
  const r = record(raw);
  if (Object.keys(r).length > 0) {
    // Normalize common agy tool keys so toolTitle / ToolPreview show shell
    // commands and file paths nicely.
    const out: Record<string, unknown> = { ...r };
    if (typeof r.CommandLine === "string" && out.command === undefined) {
      out.command = r.CommandLine;
    }
    if (typeof r.Path === "string" && out.file_path === undefined) {
      out.file_path = r.Path;
    }
    return out;
  }
  const title = text(u.title);
  if (title && text(u.kind) === "execute") return { command: title };
  return raw;
}

function simpleUnifiedDiff(
  path: string,
  oldText: string,
  newText: string,
): string {
  const lines: string[] = [];
  if (path) {
    lines.push(`--- a/${path}`, `+++ b/${path}`);
  }
  for (const l of oldText ? oldText.split("\n") : []) lines.push("-" + l);
  for (const l of newText ? newText.split("\n") : []) lines.push("+" + l);
  return lines.join("\n");
}

// The same with the unchanged lines around, which dsh sends too.
function diffInContext(path: string, oldText: string, newText: string): string {
  return [
    ...(path ? [`--- a/${path}`, `+++ b/${path}`] : []),
    ...withContext(lineDiff(oldText, newText)).map((l) =>
      l.op === "@" ? `@@ ${l.text}` : l.op + l.text,
    ),
  ].join("\n");
}

function extractToolContent(
  u: Record<string, unknown>,
  toDiff = simpleUnifiedDiff,
): {
  output?: string;
  diff?: string;
  media?: Media[];
} {
  const parts: string[] = [];
  const diffs: string[] = [];
  const media: Media[] = [];
  for (const item of list(u.content)) {
    const c = record(item);
    switch (text(c.type)) {
      case "diff": {
        const d = toDiff(text(c.path), text(c.oldText), text(c.newText));
        if (d) diffs.push(d);
        break;
      }
      case "content": {
        const inner = record(c.content);
        if (text(inner.type) === "image") {
          media.push(agyImage(inner));
        } else if (typeof inner.text === "string" && inner.text) {
          parts.push(inner.text);
        }
        break;
      }
      case "text":
        if (typeof c.text === "string" && c.text) parts.push(c.text);
        break;
      case "image":
        media.push(agyImage(c));
        break;
    }
  }
  if (!parts.length && u.rawOutput !== undefined) {
    const out =
      typeof u.rawOutput === "string"
        ? u.rawOutput
        : JSON.stringify(u.rawOutput, null, 2);
    if (out) parts.push(out);
  }
  return {
    output: parts.length ? parts.join("\n") : undefined,
    diff: diffs.length ? diffs.join("\n") : undefined,
    media: media.length ? media : undefined,
  };
}

function agyImage(c: Record<string, unknown>): Media {
  if (c.omitted === true) return imageMedia(c);
  const data = text(c.data);
  if (data) {
    const mime = text(c.mimeType) || "image/png";
    return { kind: "data", src: `data:${mime};base64,${data}`, mime };
  }
  const uri = text(c.uri || c.url);
  return uri ? { kind: "url", url: uri } : { kind: "omitted" };
}

function settleStreaming(d: Draft) {
  for (const k of d.keys) {
    const b = d.blocks.get(k);
    if (b?.streaming && !b.parent) {
      d.blocks.set(k, { ...b, streaming: false });
    }
  }
}

export function applyAgy(
  d: Draft,
  data: Record<string, unknown>,
  ctx: Context,
) {
  if (text(data.method) !== "session/update") return;
  const u = record(record(data.params).update);
  const kind = text(u.sessionUpdate);
  const histIdx =
    typeof u.historyIndex === "number" ? String(u.historyIndex) : "";
  const seqKey = histIdx || String(ctx.seq);
  const itemId = text(u.itemId);

  switch (kind) {
    case "user_message_chunk": {
      const c = record(u.content);
      const isImage = text(c.type) === "image";
      const body = isImage ? "" : text(c.text);
      const media = isImage
        ? [agyImage(c)]
        : u.images
          ? list(u.images).map((i) => agyImage(record(i)))
          : undefined;
      if (!body && !media?.length) return;
      const key = itemId || "agy:u:" + seqKey;
      const block = {
        key,
        kind: "user" as const,
        text: body || undefined,
        media,
      };
      if (!ctx.history) {
        const local = d.find((b) => b.local === true && b.kind === "user");
        if (local) {
          d.replace(local.key, block);
          return;
        }
      }
      d.upsert(block);
      return;
    }
    // dsh says a block it streamed once more, whole.
    case "agent_thought":
    case "agent_thought_chunk": {
      const body = text(record(u.content).text);
      if (!body) return;
      d.upsert({
        key: itemId || "agy:th:" + seqKey,
        kind: "thinking",
        text: body,
      });
      return;
    }
    case "agent_message":
    case "agent_message_chunk": {
      const body = text(record(u.content).text);
      if (!body) return;
      d.upsert({
        key: itemId || "agy:a:" + seqKey,
        kind: "assistant",
        text: body,
        // DSH's rows are named after their turn: delta:<session>:<turn>:….
        cut:
          text(u.messageId) ||
          /^delta:.*:(\d+):\d+:\d+$/.exec(itemId)?.[1] ||
          undefined,
      });
      return;
    }
    case "reply_dropped":
      // dsh gave up this attempt at a reply and tries again.
      for (const key of list(u.itemIds)) d.remove(text(key));
      return;
    case "tool_call":
    case "tool_call_update": {
      // A subagent's step says nothing of the reply being written.
      if (!u.parentToolCallId) settleStreaming(d);
      const callId = text(u.toolCallId);
      const plan = planHandback(u);
      if (plan) {
        d.upsert({
          key: AGY_PLAN + (callId || seqKey),
          kind: "plan",
          text: plan,
        });
        return;
      }
      // Later updates of a handed-back plan (status only) change nothing.
      if (callId && d.get(AGY_PLAN + callId)) return;
      const key = callId ? "tool:" + callId : "agy:t:" + seqKey;
      const isUpdate = kind === "tool_call_update";
      const existing = d.get(key)?.tool;
      const extracted = extractToolContent(
        u,
        ctx.agent === "dsh" ? diffInContext : undefined,
      );
      const name =
        isUpdate && existing && !u.name && !u.title
          ? existing.name
          : agyToolName(u);
      const input = agyToolInput(u);
      const tool: Tool = {
        name,
        status: agyStatus(u.status, isUpdate),
        ...(input !== undefined ? { input } : {}),
        ...(extracted.output !== undefined ? { output: extracted.output } : {}),
        ...(extracted.diff !== undefined ? { diff: extracted.diff } : {}),
        ...(extracted.media !== undefined ? { media: extracted.media } : {}),
        ...(typeof u.exitCode === "number" ? { exitCode: u.exitCode } : {}),
        // The subagent the call started.
        ...(u.childSession ? { threadId: text(u.childSession) } : {}),
        nativeType: text(u.kind) || text(u.name) || undefined,
        raw: u,
      };
      const parent = text(u.parentToolCallId);
      d.upsert({
        key,
        kind: "tool",
        tool,
        ...(parent ? { parent: "tool:" + parent } : {}),
      });
      return;
    }
    // dsh's plan, which its request to approve it shows again.
    case "plan_proposal": {
      settleStreaming(d);
      d.upsert({ key: itemId, kind: "plan", text: text(u.text).trim() });
      return;
    }
    case "plan": {
      const steps: Step[] = list(u.entries)
        .map(record)
        .map((e) => {
          const s = text(e.status);
          const status: StepStatus =
            s === "completed"
              ? "completed"
              : s === "in_progress"
                ? "in_progress"
                : "pending";
          return { text: text(e.content || e.text), status };
        })
        .filter((s) => s.text);
      if (!steps.length) return;
      d.upsert({
        key: itemId || "agy:plan:" + (histIdx || "live"),
        kind: "plan",
        steps,
        local: (!itemId && !ctx.history) || undefined,
      });
      return;
    }
  }
}
