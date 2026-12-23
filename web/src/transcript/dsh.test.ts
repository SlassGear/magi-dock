import { describe, expect, it } from "vitest";
import { applyEvents, emptyState, fromHistory, type State } from "./reducer";
import type { WorkbenchEvent } from "./model";

const ev = (
  seq: number,
  kind: string,
  data: Record<string, unknown>,
): WorkbenchEvent => ({
  seq,
  session: "dsh:s1",
  kind,
  data,
  time: "2026-12-07T10:00:00Z",
});
const update = (seq: number, u: Record<string, unknown>) =>
  ev(seq, "native", {
    jsonrpc: "2.0",
    method: "session/update",
    params: { sessionId: "s1", update: u },
  });
const blocks = (s: State) => s.keys.map((k) => s.blocks.get(k)!);
const live = (events: WorkbenchEvent[]) =>
  blocks(applyEvents(emptyState(), events, { agent: "dsh", history: false }));

describe("dsh transcript", () => {
  it("takes back a reply dsh gave up", () => {
    const shown = live([
      ev(1, "user", { text: "Hi" }),
      ev(2, "delta", { channel: "thinking", item: "delta:a:0", text: "Hm" }),
      ev(3, "delta", { channel: "text", item: "delta:a:1", text: "First" }),
      update(4, {
        sessionUpdate: "reply_dropped",
        itemIds: ["delta:a:0", "delta:a:1"],
      }),
      ev(5, "delta", { channel: "text", item: "delta:a:1", text: "Second" }),
    ]);
    expect(shown.map((b) => [b.kind, b.text])).toEqual([
      ["user", "Hi"],
      ["assistant", "Second"],
    ]);
  });

  it("shows the plan, and ends the text before it", () => {
    const shown = live([
      ev(1, "delta", { channel: "text", item: "delta:a:0", text: "Here:" }),
      update(2, {
        sessionUpdate: "plan_proposal",
        itemId: "dsh:plan:c1",
        text: "# Plan",
      }),
    ]);
    expect(shown[0].streaming).toBe(false);
    expect(shown[1]).toMatchObject({ kind: "plan", text: "# Plan" });
  });

  it("puts a subagent's steps under its call, without ending the reply", () => {
    const shown = live([
      update(1, {
        sessionUpdate: "tool_call",
        toolCallId: "c1",
        name: "Task",
        title: "subagent",
        args: { description: "Look" },
        status: "in_progress",
      }),
      update(2, {
        sessionUpdate: "tool_call_update",
        toolCallId: "c1",
        status: "completed",
        childSession: "kid",
      }),
      ev(3, "delta", { channel: "text", item: "delta:a:0", text: "Mean" }),
      update(4, {
        sessionUpdate: "tool_call",
        toolCallId: "c2",
        name: "Shell",
        args: { command: "ls" },
        parentToolCallId: "c1",
        status: "in_progress",
      }),
    ]);
    const by = (key: string) => shown.find((b) => b.key === key);
    expect(by("tool:c1")?.tool).toMatchObject({
      status: "ok",
      threadId: "kid",
    });
    expect(by("tool:c2")?.parent).toBe("tool:c1");
    expect(by("delta:a:0")?.streaming).toBe(true);
  });

  it("keeps a message's images and a command's exit code from history", () => {
    const shown = blocks(
      fromHistory(
        [
          update(0, {
            sessionUpdate: "user_message_chunk",
            itemId: "dsh:s1:1",
            content: { type: "text", text: "See this" },
            images: [{ type: "image", mimeType: "image/png", data: "AAAA" }],
          }),
          update(0, {
            sessionUpdate: "tool_call_update",
            toolCallId: "c1",
            name: "Shell",
            status: "failed",
            exitCode: 3,
          }),
        ],
        "dsh",
        false,
      ),
    );
    expect(shown[0]).toMatchObject({ kind: "user", text: "See this" });
    expect(shown[0].media).toHaveLength(1);
    expect(shown[1].tool).toMatchObject({ status: "failed", exitCode: 3 });
  });
});
