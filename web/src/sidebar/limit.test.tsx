import { describe, expect, it } from "vitest";
import { renderToStaticMarkup } from "react-dom/server";
import type { ComponentProps } from "react";
import {
  LIST_SHOWN,
  LIST_STEP,
  ShowMoreLess,
  limited,
  moreLimit,
} from "./limit";
import { AssistantRow, holdsNode, inHand, keepsNode } from "./Sidebar";
import { emptyPrefs, type Node } from "./tree";

const node = (id: string, children: string[] = []) =>
  ({
    session: { id },
    children: children.map((c) => ({ session: { id: c }, children: [] })),
  }) as unknown as Node;

describe("a folded session list in the sidebar", () => {
  const nodes = Array.from({ length: 12 }, (_, i) =>
    node(`s${i}`, i === 9 ? ["child"] : []),
  );
  const ids = (list: Node[]) => list.map((n) => n.session.id);
  const holding = (id: string) => (n: Node) => holdsNode(n, id);

  it("shows the newest five, then fifteen more at a time", () => {
    expect([LIST_SHOWN, LIST_STEP]).toEqual([5, 15]);
    expect(ids(limited(nodes, LIST_SHOWN))).toEqual([
      "s0",
      "s1",
      "s2",
      "s3",
      "s4",
    ]);
    expect(limited(nodes.slice(0, 3), LIST_SHOWN)).toHaveLength(3);
    expect(limited(nodes, LIST_SHOWN + LIST_STEP)).toHaveLength(12);
  });

  it("keeps the open session listed past the limit", () => {
    expect(ids(limited(nodes, 5, holding("s7")))).toEqual([
      "s0",
      "s1",
      "s2",
      "s3",
      "s4",
      "s7",
    ]);
    // A subsession's parent stands for it.
    expect(ids(limited(nodes, 5, holding("child"))).at(-1)).toBe("s9");
    expect(limited(nodes, 5, holding("s2"))).toHaveLength(5);
    // At any depth: a subagent can start its own.
    const deep = { ...node("p"), children: [node("c", ["grandchild"])] };
    expect(holdsNode(deep, "grandchild")).toBe(true);
  });

  it("keeps every session that needs the user listed past the limit", () => {
    const waiting = nodes.map((n, i) =>
      i === 8 || i === 11
        ? { ...n, session: { ...n.session, attention: "question" } }
        : n,
    ) as Node[];
    expect(ids(limited(waiting, 5, (n) => keepsNode(n, "s7")))).toEqual([
      "s0",
      "s1",
      "s2",
      "s3",
      "s4",
      "s7",
      "s8",
      "s11",
    ]);
    // A subsession waiting keeps its parent listed.
    const child = nodes.map((n, i) =>
      i === 9
        ? {
            ...n,
            children: [
              { session: { id: "child", attention: "approval" }, children: [] },
            ],
          }
        : n,
    ) as unknown as Node[];
    expect(ids(limited(child, 5, (n) => keepsNode(n, null)))).toEqual([
      "s0",
      "s1",
      "s2",
      "s3",
      "s4",
      "s9",
    ]);
  });

  it("keeps a row being renamed or with an open menu, in its list only", () => {
    const at = (over = {}) => ({ menu: null, editing: null, ...over });
    const kept = (scope: string, a: ReturnType<typeof at>) =>
      ids(limited(nodes, 5, (n) => inHand(n, scope, a))).slice(5);
    expect(kept("pinned", at({ editing: "pinned:s7" }))).toEqual(["s7"]);
    expect(kept("pinned", at({ menu: "pinned:child" }))).toEqual(["s9"]);
    expect(kept("tree", at({ menu: "pinned:s7" }))).toEqual([]);
  });

  it("keeps an assistant's sessions at work listed: Active has none", () => {
    const states: Record<number, object> = {
      6: { status: "running" },
      7: { background: 1 },
      8: { status: "error" },
      9: { attention: "question" },
    };
    const own = Array.from({ length: 11 }, (_, i) => ({
      title: `Task ${i}`,
      session: {
        id: `s${i}`,
        agent: "claude",
        status: "idle",
        updated: "2026-12-30T08:00:00Z",
        cwd: "/a/mail",
        ...states[i],
      },
      // A subsession at work keeps its parent listed.
      children:
        i === 10
          ? [{ session: { id: "c", status: "running" }, children: [] }]
          : [],
    })) as unknown as Node[];
    const props = {
      assistant: { dir: "mail", name: "Mail", path: "/a/mail", ready: true },
      nodes: own,
      actions: {
        activeId: "",
        prefs: emptyPrefs(),
        now: Date.parse("2026-12-30T09:00:00Z"),
        menu: null,
        editing: null,
        query: "",
      },
      onOpen: () => {},
      open: false,
      unfolded: true,
      onUnfold: () => {},
    } as unknown as ComponentProps<typeof AssistantRow>;
    const html = renderToStaticMarkup(<AssistantRow {...props} />);
    const listed = [...html.matchAll(/session-name">Task (\d+)</g)].map(
      (m) => +m[1],
    );
    expect(listed).toEqual([0, 1, 2, 3, 4, 6, 7, 8, 9, 10]);
    expect(html).toContain("Show 1 more");
  });

  it("shows as many more as the button says, whatever it keeps", () => {
    const long = Array.from({ length: 60 }, (_, i) => node(`s${i}`));
    const pressed = (keeps: (i: number) => boolean, start = LIST_SHOWN) => {
      const shown = (limit: number) =>
        limited(long, limit, (n) => keeps(+n.session.id.slice(1)));
      const counts = [shown(start).length];
      for (let limit = start, i = 0; i < 4; i++) {
        limit = moreLimit(long, shown(limit), limit);
        counts.push(shown(limit).length);
      }
      return counts;
    };
    // Those at work lead the list; the open one may be anywhere.
    expect(pressed((i) => i < 20)).toEqual([20, 35, 50, 60, 60]);
    expect(pressed((i) => i === 12 || i === 50)).toEqual([7, 22, 37, 52, 60]);
    expect(pressed(() => false)).toEqual([5, 20, 35, 50, 60]);
    // Two at first: the other assistants are turned off.
    expect(pressed(() => false, 2).slice(0, 2)).toEqual([2, 17]);
    // Past the first five however short the list, or Show more would do
    // nothing where fewer are shown first.
    expect(moreLimit(long.slice(0, 4), long.slice(0, 2), 5)).toBe(20);
  });

  it("does not change its length when a row shown is opened", () => {
    expect(limited(nodes, 10, holding("s7"))).toHaveLength(10);
  });

  it("shows every item while searching", () => {
    expect(limited(nodes, 5, undefined, true)).toHaveLength(12);
  });

  const some = (n: number) => Array.from({ length: n }, (_, i) => i);
  const buttons = (total: number, limit: number, all = false) =>
    renderToStaticMarkup(
      <ShowMoreLess
        items={some(total)}
        shown={some(Math.min(total, limit))}
        limit={limit}
        setLimit={() => {}}
        all={all}
      />,
    );

  it("counts only the rows not shown yet: kept rows are already there", () => {
    const more = (total: number, shown: number) =>
      renderToStaticMarkup(
        <ShowMoreLess
          items={some(total)}
          shown={some(shown)}
          limit={5}
          setLimit={() => {}}
        />,
      );
    // Five newest plus two kept past the limit, of nine.
    expect(more(9, 7)).toContain("Show 2 more");
    // Every row already shown: nothing more to offer.
    expect(more(7, 7)).not.toContain("more");
  });

  it("offers Show more and Show less as the list needs", () => {
    expect(buttons(12, 5)).toContain("Show 7 more");
    expect(buttons(12, 5)).not.toContain("Show less");
    expect(buttons(40, 5)).toContain("Show 15 more");
    expect(buttons(40, 20)).toContain("Show 15 more");
    expect(buttons(40, 20)).toContain("Show less");
    expect(buttons(12, 20)).not.toContain(" more<");
    expect(buttons(12, 20)).toContain("Show less");
    expect(buttons(5, 5)).toBe("");
    // Two at first, of four: the others are turned off.
    const few = (limit: number, shown: number) =>
      renderToStaticMarkup(
        <ShowMoreLess
          items={some(4)}
          first={2}
          limit={limit}
          shown={some(shown)}
          setLimit={() => {}}
        />,
      );
    expect(few(5, 2)).toContain("Show 2 more");
    expect(few(20, 4)).toContain("Show less");
    expect(buttons(40, 5, true)).toBe("");
  });

  it("lines its buttons up with the rows they follow", () => {
    expect(buttons(12, 5)).toContain("padding-left:36px");
    expect(
      renderToStaticMarkup(
        <ShowMoreLess
          items={some(12)}
          shown={some(5)}
          limit={5}
          setLimit={() => {}}
          depth={3}
        />,
      ),
    ).toContain("padding-left:60px");
  });
});
