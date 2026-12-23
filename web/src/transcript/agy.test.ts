import { describe, expect, it } from "vitest";
import {
  applyEvents,
  emptyState,
  fromHistory,
  reconcile,
  type State,
} from "./reducer";
import type { WorkbenchEvent } from "./model";
import { agyPendingPlan } from "./agy";

const ev = (
  seq: number,
  kind: string,
  data: Record<string, unknown>,
): WorkbenchEvent => ({
  seq,
  session: "agy:conv-1",
  kind,
  data,
  time: "2026-12-07T10:00:00Z",
});

const blocksOf = (s: State) => s.keys.map((k) => s.blocks.get(k)!);

describe("agy transcript adapter", () => {
  it("streams deltas, tool calls, diffs, plan, and reconciles cleanly with history", () => {
    let s = emptyState();
    s = applyEvents(
      s,
      [
        ev(1, "user", { text: "Check files" }),
        ev(2, "delta", { channel: "thinking", text: "Planning..." }),
        ev(3, "native", {
          jsonrpc: "2.0",
          method: "session/update",
          params: {
            sessionId: "conv-1",
            update: {
              sessionUpdate: "tool_call",
              toolCallId: "tc-1",
              name: "run_command",
              kind: "execute",
              status: "in_progress",
              args: { CommandLine: "git status" },
            },
          },
        }),
        ev(4, "native", {
          jsonrpc: "2.0",
          method: "session/update",
          params: {
            sessionId: "conv-1",
            update: {
              sessionUpdate: "tool_call_update",
              toolCallId: "tc-1",
              status: "completed",
              content: [
                {
                  type: "content",
                  content: { type: "text", text: "On branch main" },
                },
              ],
            },
          },
        }),
        ev(5, "native", {
          jsonrpc: "2.0",
          method: "session/update",
          params: {
            sessionId: "conv-1",
            update: {
              sessionUpdate: "plan",
              entries: [
                { content: "Inspect", status: "completed" },
                { content: "Patch", status: "in_progress" },
              ],
            },
          },
        }),
        ev(6, "delta", { channel: "text", text: "Done!" }),
        ev(7, "status", { status: "idle" }),
      ],
      { agent: "agy", history: false },
    );

    const blocks = blocksOf(s);
    expect(blocks.map((b) => b.kind)).toEqual([
      "user",
      "thinking",
      "tool",
      "plan",
      "assistant",
    ]);
    expect(blocks[2].tool?.name).toBe("Shell");
    expect(blocks[2].tool?.status).toBe("ok");
    expect(blocks[2].tool?.output).toBe("On branch main");
    expect(blocks[3].steps).toEqual([
      { text: "Inspect", status: "completed" },
      { text: "Patch", status: "in_progress" },
    ]);

    const hist = fromHistory(
      [
        ev(0, "native", {
          jsonrpc: "2.0",
          method: "session/update",
          params: {
            sessionId: "conv-1",
            update: {
              sessionUpdate: "user_message_chunk",
              historyIndex: 0,
              content: { type: "text", text: "Check files" },
            },
          },
        }),
        ev(0, "native", {
          jsonrpc: "2.0",
          method: "session/update",
          params: {
            sessionId: "conv-1",
            update: {
              sessionUpdate: "tool_call",
              toolCallId: "tc-1",
              name: "run_command",
              kind: "execute",
              status: "completed",
              args: { CommandLine: "git status" },
              content: [
                {
                  type: "content",
                  content: { type: "text", text: "On branch main" },
                },
              ],
            },
          },
        }),
        ev(0, "native", {
          jsonrpc: "2.0",
          method: "session/update",
          params: {
            sessionId: "conv-1",
            update: {
              sessionUpdate: "agent_message_chunk",
              historyIndex: 2,
              content: { type: "text", text: "Done!" },
            },
          },
        }),
      ],
      "agy",
      false,
    );

    // Ensure reconcile matches tool:tc-1, keeps live-only plan, and replaces provisional delta blocks cleanly.
    const merged = reconcile(s, hist);
    expect(merged).not.toBeNull();
    expect(blocksOf(merged!).map((b) => b.kind)).toEqual([
      "user",
      "tool",
      "plan",
      "assistant",
    ]);
  });

  it("preserves order across thinking -> reply -> thinking using segmented delta item ids", () => {
    const s = applyEvents(
      emptyState(),
      [
        ev(1, "user", { text: "Explain" }),
        ev(2, "delta", {
          item: "delta:agy:1",
          channel: "thinking",
          text: "First thought",
        }),
        ev(3, "delta", {
          item: "delta:agy:2",
          channel: "text",
          text: "Partial reply",
        }),
        ev(4, "delta", {
          item: "delta:agy:3",
          channel: "thinking",
          text: "Second thought",
        }),
        ev(5, "status", { status: "idle" }),
      ],
      { agent: "agy", history: false },
    );
    const blocks = blocksOf(s);
    expect(blocks.map((b) => [b.kind, b.text])).toEqual([
      ["user", "Explain"],
      ["thinking", "First thought"],
      ["assistant", "Partial reply"],
      ["thinking", "Second thought"],
    ]);

    const hist = fromHistory(
      [
        ev(0, "native", {
          jsonrpc: "2.0",
          method: "session/update",
          params: {
            sessionId: "conv-1",
            update: {
              sessionUpdate: "user_message_chunk",
              historyIndex: 0,
              content: { type: "text", text: "Explain" },
            },
          },
        }),
        ev(0, "native", {
          jsonrpc: "2.0",
          method: "session/update",
          params: {
            sessionId: "conv-1",
            update: {
              sessionUpdate: "agent_message_chunk",
              historyIndex: 1,
              content: { type: "text", text: "Partial reply" },
            },
          },
        }),
      ],
      "agy",
      false,
    );
    const merged = reconcile(s, hist);
    expect(merged).not.toBeNull();
    expect(blocksOf(merged!).map((b) => b.kind)).toEqual(["user", "assistant"]);
  });

  it("keeps the steered mark when agy echoes a steered message", () => {
    const s = applyEvents(
      emptyState(),
      [
        ev(1, "user", { text: "Change course", steered: true }),
        ev(2, "native", {
          jsonrpc: "2.0",
          method: "session/update",
          params: {
            sessionId: "conv-1",
            update: {
              sessionUpdate: "user_message_chunk",
              content: { type: "text", text: "Change course" },
            },
          },
        }),
      ],
      { agent: "agy", history: false },
    );
    const users = blocksOf(s).filter((b) => b.kind === "user");
    expect(users.map((b) => [b.text, b.steered])).toEqual([
      ["Change course", true],
    ]);
  });

  it("shows a handed-back plan, pending only while the server waits on it", () => {
    const handback = (seq: number, id: string) =>
      ev(seq, "native", {
        jsonrpc: "2.0",
        method: "session/update",
        params: {
          sessionId: "conv-1",
          update: {
            sessionUpdate: "tool_call",
            toolCallId: id,
            name: "write_file",
            kind: "edit",
            status: "in_progress",
            args: {
              ArtifactMetadata: { RequestFeedback: true, UserFacing: true },
              Content: "# Plan\n\n1. Build it",
            },
          },
        },
      });
    let s = applyEvents(
      emptyState(),
      [ev(1, "user", { text: "Plan it" }), handback(2, "c1")],
      { agent: "agy", history: false },
    );
    const plan = blocksOf(s).find((b) => b.kind === "plan")!;
    expect(plan.text).toBe("# Plan\n\n1. Build it");
    expect(blocksOf(s).some((b) => b.kind === "tool")).toBe(false);
    expect(agyPendingPlan(blocksOf(s), true)).toBe(plan.key);
    expect(agyPendingPlan(blocksOf(s), false)).toBeUndefined();
    // Read back from agy's log during the turn, it is the same plan.
    const read = applyEvents(emptyState(), [handback(1, "step_1_call_0")], {
      agent: "agy",
      history: true,
    });
    expect(blocksOf(read).map((b) => [b.kind, b.text])).toEqual([
      ["plan", "# Plan\n\n1. Build it"],
    ]);
    s = applyEvents(s, [ev(3, "user", { text: "Go" })], {
      agent: "agy",
      history: false,
    });
    expect(agyPendingPlan(blocksOf(s), true)).toBeUndefined();
  });
});
