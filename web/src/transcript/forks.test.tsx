import { describe, expect, it } from "vitest";
import { forkPoints } from "./forks";
import type { Block } from "./model";
import { applyEvents, emptyState } from "./reducer";

const user = (key: string, more: Partial<Block> = {}): Block => ({
  key,
  kind: "user",
  text: "do it",
  ...more,
});
const reply = (key: string, more: Partial<Block> = {}): Block => ({
  key,
  kind: "assistant",
  text: "done",
  cut: "at-" + key,
  ...more,
});
const points = (blocks: Block[], running = false) => [
  ...forkPoints(blocks, running),
];

describe("where a session can be forked", () => {
  it("is the last reply of each turn that ended", () => {
    const blocks = [user("u1"), reply("a1"), reply("a2"), user("u2")];
    expect(points([...blocks, reply("a3")])).toEqual(["a3", "a2"]);
    expect(points([...blocks, reply("a3")], true)).toEqual(["a2"]);
    expect(points([...blocks], true)).toEqual(["a2"]);
  });

  it("leaves out what no fork can end with", () => {
    expect(points([user("u"), reply("a", { cut: undefined })])).toEqual([]);
    expect(
      points([user("u"), reply("a"), reply("b", { cut: undefined })]),
    ).toEqual([]);
    expect(points([reply("child", { parent: "t" })])).toEqual([]);
    expect(
      points([user("u"), reply("a"), user("s", { steered: true }), reply("b")]),
    ).toEqual(["b"]);
    // DSH's record does not mark a steer; both replies name turn 4.
    expect(
      points([
        user("u"),
        reply("a", { cut: "4" }),
        user("s"),
        reply("b", { cut: "4" }),
      ]),
    ).toEqual(["b"]);
    expect(
      points([
        user("u"),
        reply("a"),
        { key: "compact:x", kind: "notice" },
        user("v"),
        reply("b"),
      ]),
    ).toEqual(["b"]);
  });

  it("is named by each agent's records", () => {
    const at = (agent: "claude" | "codex" | "agy" | "dsh", data: object) =>
      [
        ...applyEvents(
          emptyState(),
          [
            {
              seq: 1,
              session: "s",
              kind: "native",
              data: data as Record<string, unknown>,
              time: "",
            },
          ],
          { agent, history: false },
        ).blocks.values(),
      ].map((b) => b.cut);
    expect(
      at("claude", {
        type: "assistant",
        uuid: "r1",
        message: { id: "m", content: [{ type: "text", text: "hi" }] },
      }),
    ).toEqual(["r1"]);
    expect(
      at("codex", {
        method: "item/completed",
        params: {
          turnId: "t1",
          item: { id: "i", type: "agentMessage", text: "hi" },
        },
      }),
    ).toEqual(["t1"]);
    const update = (u: object) => ({
      method: "session/update",
      params: {
        update: {
          sessionUpdate: "agent_message_chunk",
          content: { type: "text", text: "hi" },
          ...u,
        },
      },
    });
    expect(at("agy", update({ messageId: "step-3" }))).toEqual(["step-3"]);
    expect(at("dsh", update({ itemId: "delta:dsh:session-a1:4:2:0" }))).toEqual(
      ["4"],
    );
  });
});
