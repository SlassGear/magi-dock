import { describe, expect, it } from "vitest";
import { renderToStaticMarkup } from "react-dom/server";
import {
  itemOf,
  marksOf,
  progress,
  withoutDetails,
  type Item,
} from "./details";
import { applyEvents, emptyState, reconcile } from "./reducer";
import { WorkRow } from "./Timeline";
import { toolTitle } from "./summarize";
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
    level: "replies",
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

describe("a conversation with all the agent says", () => {
  const messages = (rows: Block[], o: Parameters<typeof fold>[1] = {}) =>
    fold(rows, { level: "messages", ...o });
  const at = (s: number) => ({
    time: new Date(Date.UTC(2026, 0, 1) + s * 1000).toISOString(),
  });
  const works = (items: Item[]) => items.flatMap((i) => i.work ?? []);

  it("shows each text, and folds the work between them", () => {
    const rows = [user("q"), think(), say("on it"), tool(), tool(), say("a")];
    expect(shape(messages(rows))).toEqual(["q", "[0]", "on it", "[2]", "a"]);
    const open = messages(rows, { isOpen: () => true });
    expect(open.flatMap((i) => (i.block ? [i.block] : []))).toEqual(rows);
  });

  it("keeps what was written before each question", () => {
    const ask = () => b("tool", "ask");
    const [one, two] = [ask(), ask()];
    const rows = [
      user("q"),
      think(),
      tool(),
      say("long one"),
      one,
      think(),
      say("long two"),
      two,
    ];
    const asks = new Map([
      [one.key, { status: "answered" } as AskState],
      [two.key, { status: "answered" } as AskState],
    ]);
    expect(shape(messages(rows, { asks }))).toEqual([
      "q",
      "[1]",
      "long one",
      "ask",
      "[0]",
      "long two",
      "ask",
    ]);
    expect(shape(fold(rows, { asks }))).not.toContain("long one");
  });

  it("keeps Antigravity's questions, once answered", () => {
    const ask = (status: string) =>
      b("tool", "", {
        tool: {
          name: "ask_question",
          input: { questions: [{ question: "Which way?" }, { question: "x" }] },
          status,
        } as Block["tool"],
      });
    const rows = (status: string) => [user("q"), say("long"), ask(status)];
    const items = messages(rows("ok"));
    expect(shape(items)).toEqual(["q", "long", "tool"]);
    expect(toolTitle(items[2].block!.tool!)).toEqual({
      name: "Asked",
      arg: "Which way? (+1)",
    });
    expect(shape(messages(rows("running"), { running: true }))).toEqual([
      "q",
      "long",
      "[1]",
    ]);
  });

  it("is at work only in the last row, while nothing was said after", () => {
    const rows = [user("q"), tool(), say("on it"), tool("running")];
    expect(works(messages(rows, { running: true })).map((w) => w.live)).toEqual(
      [false, true],
    );
    const writing = [...rows, say("so", { streaming: true })];
    const items = messages(writing, { running: true });
    expect(shape(items).at(-1)).toBe("so");
    expect(works(items).some((w) => w.live)).toBe(false);
  });

  it("keeps half a reply and a decided plan", () => {
    const rows = [user("q"), tool(), b("plan", "the plan"), tool()];
    const half = say("half", { cutOff: true });
    expect(
      shape(messages([...rows, half, b("notice", "Interrupted by user")])),
    ).toEqual(["q", "[1]", "the plan", "[1]", "half", "Interrupted by user"]);
  });

  it("marks only the row the turn was interrupted in", () => {
    const stop = b("notice", "Interrupted by user");
    const rows = [user("q"), tool(), say("on it"), tool(), stop];
    expect(works(messages(rows)).map((w) => w.interrupted)).toEqual([
      false,
      true,
    ]);
  });

  it("marks an interrupted Codex turn, whose notice follows its end", () => {
    const rows = [
      user("q"),
      tool(),
      b("turn", "interrupted", { durationMs: 9000 }),
      b("notice", "Interrupted by user"),
    ];
    const items = messages(rows);
    expect(shape(items)).toEqual([
      "q",
      "[1]",
      "interrupted",
      "Interrupted by user",
    ]);
    expect(works(items)[0].interrupted).toBe(true);
    const changes = b("tool", "changes", {
      tool: { name: "Changes", nativeType: "turnDiff" } as Block["tool"],
    });
    const more = messages([...rows.slice(0, 2), changes, ...rows.slice(2)]);
    expect(works(more).map((w) => w.interrupted)).toEqual([true]);
  });

  it("folds an agent's list of steps", () => {
    const steps = b("plan", "why", { steps: [] });
    const items = messages([user("q"), tool(), steps], { running: true });
    expect(shape(items)).toEqual(["q", "[1]"]);
    expect(works(items)[0].live).toBe(true);
  });

  it("stays at work past notices", () => {
    const rows = [
      user("q"),
      tool("running"),
      b("notice", "reconnecting", { tone: "warn" }),
      b("notice", "compacted"),
    ];
    for (const level of ["messages", "replies"] as const)
      expect(works(fold(rows, { level, running: true }))[0].live).toBe(true);
  });

  it("knows opened work after its only block got another key", () => {
    const said = say("on it");
    const w = (key: string) =>
      works(
        messages([user("q"), said, { ...think(), key }], { running: true }),
      )[0];
    const kept = marksOf(w("s:1"));
    expect(marksOf(w("record")).some((k) => kept.includes(k))).toBe(true);
  });

  it("reads Antigravity's questions from its log too", () => {
    const title = (questions: string) =>
      toolTitle({
        name: "ask_question",
        input: { questions },
        status: "ok",
      } as NonNullable<Block["tool"]>);
    expect(title('[{"question":"Which way?"}]').arg).toBe("Which way?");
    expect(title("[{<truncated").name).toBe("ask_question");
  });

  it("keeps a decided Claude plan", () => {
    const plan = (status: string) =>
      b("tool", "", {
        tool: {
          name: "ExitPlanMode",
          input: { plan: "# Tidy up\n\n1. a" },
          status,
        } as Block["tool"],
      });
    const items = messages([user("q"), tool(), plan("ok"), tool(), say("a")]);
    expect(shape(items)).toEqual(["q", "[1]", "tool", "[1]", "a"]);
    expect(toolTitle(items[2].block!.tool!).arg).toBe("Tidy up");
    expect(
      shape(messages([user("q"), plan("running")], { running: true })),
    ).toEqual(["q", "[1]"]);
  });

  it("stays at work past an error, and a message not read yet", () => {
    const rows = [user("q"), tool("running")];
    const o = { running: true };
    expect(works(messages([...rows, b("error", "x")], o))[0].live).toBe(true);
    const sent = user("also", { steered: true });
    for (const level of ["messages", "replies"] as const) {
      const w = works(fold([...rows, sent], { level, ...o }));
      expect(w.map((x) => x.live)).toEqual([true]);
      const read = works(fold([...rows, sent, tool()], { level, ...o }));
      expect(read.map((x) => x.live)).toEqual([false, true]);
    }
  });

  it("ends a stretch where the next text began, if it still streams", () => {
    const text = say("so", { streaming: true, began: at(12).time });
    const rows = [user("q", at(0)), b("tool", "", at(5)), text];
    expect(works(messages(rows, { running: true }))[0].durationMs).toBe(12000);
    // Without times there is none to show.
    const none = messages([user("q", at(0)), tool(), say("a")]);
    expect(works(none)[0].durationMs).toBeUndefined();
  });

  it("does not give a stretch the time of a whole Codex turn", () => {
    const end = b("turn", "interrupted", { durationMs: 9000 });
    const cut = messages([user("q", at(0)), tool(), say("a", at(1)), end]);
    expect(works(cut)[0].durationMs).toBe(1000);
    const steered = messages([
      user("q", at(0)),
      tool(),
      user("also", { steered: true, ...at(60) }),
      tool(),
      say("a", at(70)),
      b("turn", "completed", { durationMs: 70000 }),
    ]);
    expect(works(steered).map((w) => w.durationMs)).toEqual([60000, 10000]);
  });

  it("does not count the user's time to decide on a plan", () => {
    const plan = b("tool", "", {
      ...at(10),
      tool: { name: "ExitPlanMode", input: {}, status: "ok" } as Block["tool"],
    });
    const rows = [
      user("q", at(0)),
      plan,
      b("tool", "", at(7200)),
      say("a", at(7230)),
    ];
    expect(works(messages(rows))[0].durationMs).toBe(30000);
  });

  it("shows notices after the reply, which are no work", () => {
    const rows = [
      user("q", at(0)),
      b("tool", "", at(1)),
      say("a", at(5)),
      b("notice", "one ended", at(1200)),
      b("notice", "two ended", at(2400)),
    ];
    const items = messages(rows);
    expect(shape(items)).toEqual(["q", "[1]", "a", "one ended", "two ended"]);
    expect(shape(fold(rows))).toEqual(["q", "[1]", "a", "[0]"]);
  });

  it("does not pass off the turn's time as a later stretch's", () => {
    const o = { running: true };
    const first = works(messages([user("q"), tool("running")], o))[0];
    expect([first.since, first.later]).toEqual([undefined, false]);
    const rows = [user("q"), tool(), say("a"), tool("running")];
    const later = works(messages(rows, o))[1];
    expect([later.since, later.later]).toEqual([undefined, true]);
  });

  it("gives a turn no time when only its tools have one", () => {
    const rows = [user("q"), b("tool", "", at(1)), b("tool", "", at(4))];
    expect(works(fold([...rows, say("a")]))[0].durationMs).toBeUndefined();
  });

  it("keeps when a text began once its record is read again", () => {
    const text = say("a", { ...at(42), began: at(12).time });
    const state = (x: Block) => ({
      keys: [x.key],
      blocks: new Map([[x.key, x]]),
      liveStart: 0,
    });
    const tail = { ...text, began: undefined };
    const got = reconcile(state(text), state(tail))!.blocks.get(text.key)!;
    expect(got).toMatchObject({ ...at(42), began: at(12).time });
  });

  it("ends a Codex turn with the files it changed", () => {
    const changes = b("tool", "changes", {
      tool: {
        name: "Changes",
        nativeType: "turnDiff",
        status: "ok",
      } as Block["tool"],
    });
    const end = b("turn", "completed", { durationMs: 9000 });
    const rows = [user("q"), tool(), say("a"), changes, end];
    expect(shape(messages(rows))).toEqual([
      "q",
      "[1]",
      "a",
      "changes",
      "completed",
    ]);
  });

  it("folds a subagent's report at once, not when the agent reads it", () => {
    const rows = [
      user("q", at(0)),
      say("started", at(5)),
      b("notice", "report", {
        from: "helper",
        label: "subagent",
        markdown: true,
        ...at(900),
      }),
    ];
    expect(shape(messages(rows))).toEqual(["q", "started", "[0]"]);
    const next = messages([...rows, think(), say("done", at(910))]);
    expect(shape(next)).toEqual(["q", "started", "[0]", "done"]);
    expect(works(next)[0].durationMs).toBe(10000);
  });

  it("does not open a row that a moved list of steps joins", () => {
    const steps = b("plan", "", { steps: [] });
    const w = works(messages([user("q"), tool(), steps, say("a")]))[0];
    expect(marksOf(w)).not.toContain(steps.key);
    // Unless there is nothing else to know the row by.
    const alone = works(messages([steps, say("a")]))[0];
    expect(marksOf(alone)).toEqual([steps.key]);
  });

  it("ends an interrupted turn there, whatever wakes the agent later", () => {
    const rows = [
      user("q", at(0)),
      b("tool", "", at(5)),
      b("notice", "Interrupted by user", at(10)),
      b("notice", "task done", { label: "task", ...at(2400) }),
      b("tool", "", at(2402)),
      say("a", at(2405)),
    ];
    const w = works(messages(rows));
    expect(w.map((x) => x.durationMs)).toEqual([10000, 5000]);
    expect(w.map((x) => x.interrupted)).toEqual([true, false]);
  });

  it("counts a turn to its interruption", () => {
    const rows = [
      user("q", at(0)),
      b("tool", "", at(5)),
      b("notice", "Interrupted by user", at(605)),
    ];
    for (const level of ["messages", "replies"] as const)
      expect(works(fold(rows, { level }))[0].durationMs).toBe(605000);
  });

  it("times each stretch, not the user's answers", () => {
    const ask = b("tool", "ask", at(30));
    const rows = [
      user("q", at(0)),
      b("tool", "", at(5)),
      say("one", at(20)),
      ask,
      b("thinking", "", at(100)),
      say("two", at(104)),
    ];
    const asks = new Map([[ask.key, { status: "answered" } as AskState]]);
    expect(works(messages(rows, { asks })).map((w) => w.durationMs)).toEqual([
      20000, 4000,
    ]);
    const live = messages([...rows, b("tool", "", at(110))], {
      asks,
      running: true,
    });
    const w = works(live).at(-1)!;
    expect(w.durationMs).toBeUndefined();
    expect(w.since).toBe(Date.parse(at(104).time));
  });

  it("leaves Codex's time for the turn on its own row", () => {
    const end = b("turn", "completed", { durationMs: 9000 });
    const rows = [user("q", at(0)), tool(), say("a", at(1)), end];
    const items = messages(rows);
    expect(shape(items)).toEqual(["q", "[1]", "a", "completed"]);
    expect(works(items)[0].durationMs).toBe(1000);
    expect(works(fold(rows))[0].durationMs).toBe(9000);
  });

  it("starts in the middle of a turn", () => {
    expect(shape(messages([tool(), say("a"), tool(), say("b")]))).toEqual([
      "[1]",
      "a",
      "[1]",
      "b",
    ]);
  });
});

it("a stretch of thinking alone says so", () => {
  const rows = [
    user("q", { time: "2026-01-01T00:00:00Z" }),
    think(),
    say("a", { time: "2026-01-01T00:00:06Z" }),
  ];
  const row = (level: "messages" | "replies") =>
    renderToStaticMarkup(
      <WorkRow
        work={fold(rows, { level })[1].work!}
        open={false}
        onToggle={() => {}}
      />,
    );
  expect(row("messages")).toContain("Thought for 6s");
  expect(row("replies")).toContain("Worked for 6s");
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
