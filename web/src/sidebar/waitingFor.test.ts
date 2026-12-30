import { describe, expect, it } from "vitest";
import { assistantRows, waitingFor } from "./waitingFor";
import type { RunningRun } from "../routines/waiting";
import type { Node } from "./tree";

const node = (id: string, attention?: string, children: Node[] = []) =>
  ({ session: { id, title: id, attention }, children }) as unknown as Node;

describe("what waits for the user at an assistant", () => {
  it("counts its sessions that need the user and its runs waiting", () => {
    const w = waitingFor(
      [
        node("a", "question"),
        node("b"),
        node("c", undefined, [node("c1", "approval")]),
      ],
      2,
    );
    expect(w.count).toBe(4);
    expect(w.title).toBe(
      "Waiting for you: 1 question, 1 approval, 2 routine runs",
    );
  });
  it("is nothing when nothing waits", () => {
    expect(waitingFor([node("a"), node("b")], 0)).toEqual({
      count: 0,
      title: "",
    });
  });
  it("counts the reports not yet seen in the same bell", () => {
    expect(waitingFor([node("a", "question")], 0, 1)).toEqual({
      count: 2,
      title: "Waiting for you: 1 question, 1 report",
    });
    expect(waitingFor([], 1, 2).title).toBe(
      "Waiting for you: 1 routine run, 2 reports",
    );
  });
  it("names one run and a plan", () => {
    expect(waitingFor([node("p", "plan")], 1).title).toBe(
      "Waiting for you: 1 plan, 1 routine run",
    );
  });
});

describe("the Assistants heading and its rows", () => {
  const at = (cwd: string, id: string, attention?: string) =>
    ({ session: { id, cwd, attention }, children: [] }) as unknown as Node;
  const assistants = [
    { dir: "mail", path: "/a/mail" },
    { dir: "old", path: "/a/old", enabled: false },
    { dir: "idle", path: "/a/idle", enabled: false },
  ];
  const nodes = [
    at("/a/mail", "m1", "question"),
    at("/a/old", "o1", "approval"),
    // In the assistants folder but no assistant's own: no row, not counted.
    at("/a", "root", "question"),
  ];
  it("counts what the listed rows' bells add up to", () => {
    const v = assistantRows(assistants, nodes, { mail: { count: 1 } });
    expect(v.listed.map((r) => [r.assistant.dir, r.wait.count])).toEqual([
      ["mail", 2],
      ["old", 1],
    ]);
    expect(v.waiting).toBe(3);
    // The third is turned off: behind Show more.
    expect([v.rows.length, v.first]).toEqual([3, 2]);
  });
  it("hands each row its runs under way, which wait for no one", () => {
    const run = { routine: "r", name: "Check mail", run: {} } as RunningRun;
    const v = assistantRows(assistants, nodes, {
      idle: { count: 0, running: [run] },
    });
    const idle = v.listed.find((r) => r.assistant.dir === "idle");
    // Turned off and nothing waits: folded away, running or not.
    expect(idle).toBeUndefined();
    const on = assistantRows([{ dir: "news", path: "/a/news" }], [], {
      news: { count: 0, running: [run] },
    });
    expect(on.listed[0].running).toEqual([run]);
    expect(on.listed[0].wait.count).toBe(0);
    expect(on.waiting).toBe(0);
  });
  it("lists every assistant once shown, those turned off last", () => {
    const v = assistantRows(assistants, [], {}, { limit: 20 });
    expect(v.listed.map((r) => r.assistant.dir)).toEqual([
      "mail",
      "old",
      "idle",
    ]);
  });

  const many = ["main", "a", "b", "c", "d", "e", "f"].map((dir) => ({
    dir,
    path: "/a/" + dir,
  }));
  const used = (dir: string, updated: string, over = {}) =>
    ({
      session: { id: dir + updated, cwd: "/a/" + dir, updated, ...over },
      children: [],
    }) as unknown as Node;
  const dirs = (v: { listed: { assistant: { dir: string } }[] }) =>
    v.listed.map((r) => r.assistant.dir).join("");
  const history = [
    used("a", "2026-01-01"),
    used("b", "2026-01-02"),
    // The newest of its sessions counts, wherever it stands.
    used("c", "2026-01-01", { status: "error" }),
    // So does a subsession's.
    {
      ...used("d", "2026-01-01"),
      children: [used("d", "2026-01-05")],
    } as unknown as Node,
    used("f", "2026-01-04"),
  ];

  it("puts Moss first, then pins, then activity, five at first", () => {
    const v = assistantRows(many, history, {});
    expect(dirs(v)).toBe("maincdfb");
    expect([v.rows.length, v.first]).toEqual([7, 5]);
    expect(dirs(assistantRows(many, history, {}, { limit: 20 }))).toBe(
      "maincdfbae",
    );
    // Pins keep their order; one never used comes too.
    const pinned = ["e", "a"];
    expect(dirs(assistantRows(many, history, {}, { pinned }))).toBe("maineacd");
    // Those that need the user, then those at work, lead among the pins and
    // among the rest.
    const runs = {
      a: { count: 1 },
      f: { count: 0, running: [{} as RunningRun] },
      b: { count: 1 },
    };
    expect(
      dirs(assistantRows(many, history, runs, { pinned, limit: 20 })),
    ).toBe("mainaebfcd");
  });

  it("keeps the open one and those that need the user past the limit", () => {
    expect(
      dirs(assistantRows(many, history, {}, { keep: (d) => d === "e" })),
    ).toBe("maincdfbe");
    const pinned = ["b", "c", "d", "e", "f"];
    const v = assistantRows(many, [], { a: { count: 1 } }, { pinned });
    expect(dirs(v)).toBe("mainbcdea");
    expect(v.waiting).toBe(1);
  });

  it("folds none away while searching, but those off without a match", () => {
    const all = [
      ...many,
      { dir: "x", path: "/a/x", name: "Weekly report", enabled: false },
    ];
    const at = (query: string, nodes: Node[] = [], keep?: () => boolean) =>
      dirs(assistantRows(all, nodes, {}, { query, keep }));
    expect(at("lyon")).toBe("mainabcdef");
    expect(at("lyon", [used("x", "")])).toMatch(/x$/);
    // Found by its name, to turn it on; or open now.
    expect(at("week rep")).toMatch(/x$/);
    expect(at("lyon", [], () => true)).toMatch(/x$/);
  });

  it("keeps an assistant at work in sight below the pinned ones", () => {
    const pinned = ["a", "b", "c", "d"];
    const run = { f: { count: 0, running: [{} as RunningRun] } };
    expect(dirs(assistantRows(many, [], run, { pinned }))).toBe("mainabcdf");
    const busy = [used("e", "2026-01-01", { status: "running" })];
    expect(dirs(assistantRows(many, busy, {}, { pinned }))).toBe("mainabcde");
  });

  it("keeps an assistant whose file has an error in sight", () => {
    const broken = many.map((a) =>
      a.dir === "a" ? { ...a, ready: false, error: "unknown key" } : a,
    );
    expect(dirs(assistantRows(broken, history, {}))).toBe("maincdfba");
  });

  it("keeps a new assistant in sight until it is used", () => {
    const fresh = { dir: "x", path: "/a/x", ready: false };
    const all = [...many, fresh];
    expect(dirs(assistantRows(all, history, {}))).toBe("maincdfbx");
    const once = [...history, used("x", "2025-01-01")];
    expect(dirs(assistantRows(all, once, {}))).toBe("maincdfb");
    const off = [...many, { ...fresh, enabled: false }];
    expect(dirs(assistantRows(off, history, {}))).toBe("maincdfb");
  });
});
