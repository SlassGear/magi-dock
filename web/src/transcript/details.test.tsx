import { describe, expect, it } from "vitest";
import { renderToStaticMarkup } from "react-dom/server";
import { itemOf, progress, withoutDetails, type Item } from "./details";
import { applyEvents, emptyState } from "./reducer";
import { WorkRow } from "./Timeline";
import type { Block } from "./model";
import type { AskState } from "./questions";

let n = 0;
const b = (kind: Block["kind"], text = "", more: Partial<Block> = {}) =>
  ({ key: `${kind}${++n}`, kind, text, ...more }) as Block;
const user = (t = "hi", more = {}) => b("user", t, more);
const say = (t: string, more = {}) => b("assistant", t, more);
const think = () => b("thinking", "hmm");
const tool = (status = "ok") =>
  b("tool", "", {
    tool: { name: "Bash", input: { command: "ls" }, status } as Block["tool"],
  });

const fold = (
  rows: Block[],
  o: Partial<Parameters<typeof withoutDetails>[1]> = {},
) =>
  withoutDetails(rows, {
    running: false,
    asks: new Map(),
    isOpen: () => false,
    ...o,
  });
// "[2]" is folded work with two steps.
const shape = (items: Item[]) =>
  items.map((i) =>
    i.work ? `[${i.work.steps}]` : i.block!.text || i.block!.kind,
  );

describe("a conversation without its details", () => {
  it("keeps what was asked and the last reply", () => {
    const rows = [user("q"), think(), say("on it"), tool(), tool(), say("a")];
    expect(shape(fold(rows))).toEqual(["q", "[2]", "a"]);
  });

  it("shows the same blocks, in order, when opened", () => {
    const rows = [user("q"), think(), say("on it"), tool(), say("a")];
    const items = fold(rows, { isOpen: () => true });
    expect(items.flatMap((i) => (i.block ? [i.block] : []))).toEqual(rows);
  });

  it("shows a reply being written, and folds it once a step follows", () => {
    const rows = [user("q"), tool(), say("let me", { streaming: true })];
    expect(shape(fold(rows, { running: true }))).toEqual([
      "q",
      "[1]",
      "let me",
    ]);
    const next = fold([...rows, tool("running")], { running: true });
    expect(shape(next)).toEqual(["q", "[2]"]);
    expect(next[1].work!.live).toBe(true);
    expect(progress(next[1].work!)).toEqual({
      said: "let me",
      step: "Bash(ls)",
    });
  });

  it("keeps a reply the turn did more after", () => {
    expect(shape(fold([user("q"), tool(), say("a"), tool()]))).toEqual([
      "q",
      "[1]",
      "a",
      "[1]",
    ]);
  });

  it("keeps the reply given before a background task woke the agent", () => {
    const rows = [
      user("q"),
      tool(),
      say("started"),
      b("notice", "task done", { label: "task", detail: "x" }),
      tool(),
      say("finished"),
    ];
    expect(shape(fold(rows))).toEqual([
      "q",
      "[1]",
      "started",
      "[1]",
      "finished",
    ]);
  });

  it("folds a task that ends while the turn is at work", () => {
    const rows = [
      user("q"),
      say("on it"),
      tool(),
      b("notice", "task done", { label: "task", detail: "x" }),
      tool(),
      say("a"),
    ];
    expect(shape(fold(rows))).toEqual(["q", "[2]", "a"]);
  });

  it("keeps a message sent into the turn", () => {
    const rows = [
      user("q"),
      tool(),
      user("also", { steered: true }),
      tool(),
      say("a"),
    ];
    expect(shape(fold(rows))).toEqual(["q", "[1]", "also", "[1]", "a"]);
  });

  it("says a turn was interrupted, and how long one took", () => {
    const stop = fold([user("q"), tool(), b("notice", "Interrupted by user")]);
    expect(stop[1].work!.interrupted).toBe(true);
    const codex = fold([
      user("q"),
      tool(),
      say("a"),
      b("turn", "completed", { durationMs: 5000 }),
      user("q2"),
    ]);
    expect(shape(codex)).toEqual(["q", "[1]", "a", "q2"]);
    expect(codex[1].work!.durationMs).toBe(5000);
    const claude = fold([
      user("q", { time: "2026-01-01T00:00:00Z" }),
      tool(),
      say("a", { time: "2026-01-01T00:00:18Z" }),
    ]);
    expect(claude[1].work!.durationMs).toBe(18000);
  });

  it("never folds what needs the user, errors and warnings", () => {
    const asked = say("which?", {
      questions: [{ question: "which?" }] as unknown as Block["questions"],
    });
    const plan = b("plan", "the plan");
    const asks = new Map([[asked.key, { status: "open" } as AskState]]);
    const rows = [
      user("q"),
      tool(),
      asked,
      tool(),
      plan,
      b("error", "boom"),
      b("notice", "careful", { tone: "warn" }),
      b("notice", "from B", { from: "B", label: "session", markdown: true }),
      think(),
    ];
    expect(
      shape(fold(rows, { running: true, asks, planKey: plan.key })),
    ).toEqual([
      "q",
      "[1]",
      "which?",
      "[1]",
      "the plan",
      "boom",
      "careful",
      "from B",
      "[0]",
    ]);
    // Decided, a plan is part of the work.
    expect(shape(fold([user("q"), tool(), plan, say("a")]))).toEqual([
      "q",
      "[1]",
      "a",
    ]);
  });

  it("keeps what a command printed", () => {
    expect(
      shape(fold([user("/cost"), b("notice", "Total: 1"), user("! ls")])),
    ).toEqual(["/cost", "Total: 1", "! ls"]);
  });

  it("starts in the middle of a turn, and finds a folded block", () => {
    const rows = [tool(), tool(), say("a"), user("q")];
    const items = fold(rows);
    expect(shape(items)).toEqual(["[2]", "a", "q"]);
    expect(itemOf(items, rows[1].key)).toBe(0);
    expect(itemOf(items, rows[2].key)).toBe(1);
    expect(itemOf(items, "gone")).toBe(-1);
  });
});

describe("the row of folded work", () => {
  const row = (rows: Block[], running = false, waiting = false) =>
    renderToStaticMarkup(
      <WorkRow
        work={fold(rows, { running }).find((i) => i.work)!.work!}
        open={false}
        waiting={waiting}
        onToggle={() => {}}
      />,
    );
  it("says how far it is, then what it took", () => {
    const rows = [user(), say("looking"), tool("running")];
    expect(row(rows, true)).toContain("Working · 1 step<");
    expect(row(rows, true)).toContain("looking");
    expect(row(rows, true)).toContain("Bash(ls)");
    expect(row(rows, true, true)).toContain("Waiting for you");
    const done = [
      user(),
      tool(),
      tool(),
      say("a"),
      b("turn", "", { durationMs: 18000 }),
    ];
    expect(row(done)).toContain("Worked for 18s · 2 steps");
    expect(row([user(), think(), say("a")])).toContain("Thought");
  });
});

it("a streamed reply gets the time its record was written", () => {
  const event = (seq: number, kind: string, time: string, data: object) => ({
    seq,
    session: "s",
    kind,
    time,
    data: data as Record<string, unknown>,
  });
  const s = applyEvents(
    emptyState(),
    [
      event(1, "delta", "2026-01-01T00:00:07Z", {
        channel: "text",
        item: "m1:0",
        text: "Do",
      }),
      event(2, "native", "2026-01-01T00:00:11Z", {
        type: "assistant",
        uuid: "a1",
        message: {
          id: "m1",
          role: "assistant",
          content: [{ type: "text", text: "Done" }],
        },
      }),
    ],
    { agent: "claude", history: false },
  );
  expect(s.keys).toHaveLength(1);
  expect(s.blocks.get(s.keys[0])).toMatchObject({
    text: "Done",
    time: "2026-01-01T00:00:11Z",
  });
});

it("a block keeps the time of its first record", () => {
  const event = (seq: number, time: string, text: string) => ({
    seq,
    session: "s",
    kind: "native",
    time,
    data: {
      type: "user",
      uuid: "u1",
      message: { role: "user", content: text },
    },
  });
  const s = applyEvents(
    emptyState(),
    [
      event(1, "2026-01-01T00:00:00Z", "a"),
      event(2, "2026-01-01T00:00:09Z", "b"),
    ],
    { agent: "claude", history: true },
  );
  expect(s.blocks.get("u1")).toMatchObject({
    text: "b",
    time: "2026-01-01T00:00:00Z",
  });
});
