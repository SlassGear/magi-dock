import { describe, expect, it } from "vitest";
import { renderToStaticMarkup } from "react-dom/server";
import { attentionSource, rowOf } from "./locate";
import { askStates } from "./questions";
import { applyEvents, emptyState, type State } from "./reducer";
import { Timeline } from "./Timeline";

const q = [{ title: "Which day?", options: ["Today", "Tomorrow"] }];
const ask = (key: string) => ({ key, kind: "assistant", questions: q });
const turn = (key: string) => ({ key, kind: "turn" });
const user = (key: string) => ({ key, kind: "user", text: "hi" });

const source = (
  blocks: { key: string; kind: string }[],
  attention?: string,
  planKey?: string,
) => attentionSource(blocks, askStates(blocks), planKey, attention);

describe("attentionSource", () => {
  it("finds the open question first", () => {
    const blocks = [ask("a"), turn("t1"), ask("b")];
    expect(source(blocks, "question")).toBe("b");
  });

  it("falls back to a question left by a turn that ended", () => {
    expect(source([ask("a"), turn("t1")], "question")).toBe("a");
  });

  it("skips a question the user wrote after", () => {
    expect(source([ask("a"), user("u"), turn("t1")], "question")).toBe(
      undefined,
    );
  });

  it("gives the plan for a plan, nothing for an approval", () => {
    expect(source([ask("a")], "plan", "p")).toBe("p");
    expect(source([ask("a")], "approval")).toBe(undefined);
    expect(source([ask("a")], undefined)).toBe(undefined);
  });
});

describe("rowOf", () => {
  it("finds the row a nested block shows in", () => {
    const blocks = new Map([
      ["top", { key: "top", kind: "tool" }],
      ["kid", { key: "kid", kind: "assistant", parent: "top" }],
    ]);
    const rows = [{ key: "x" }, { key: "top" }];
    expect(rowOf("kid", blocks, rows)).toBe(1);
    expect(rowOf("top", blocks, rows)).toBe(1);
    expect(rowOf("gone", blocks, rows)).toBe(-1);
  });
});

describe("the locate button", () => {
  const state = (): State =>
    applyEvents(
      emptyState(),
      [
        {
          seq: 1,
          session: "s",
          kind: "native",
          time: "",
          data: {
            method: "item/completed",
            params: {
              item: { type: "agentMessage", id: "m1", text: "Working." },
            },
          },
        },
      ],
      { agent: "codex", history: true },
    );
  const render = (attention?: string, hasMore = true) =>
    renderToStaticMarkup(
      <Timeline
        state={state()}
        agent="codex"
        attention={attention}
        verbose={false}
        hasMore={hasMore}
        loadingEarlier={false}
        onLoadEarlier={() => {}}
      />,
    );

  it("offers to look for a question asked in an earlier page", () => {
    const html = render("question");
    expect(html).toContain("locate-attention");
    expect(html).toContain("Question waiting");
  });

  it("is absent when nothing waits, or nothing more can be loaded", () => {
    expect(render(undefined)).not.toContain("locate-attention");
    expect(render("question", false)).not.toContain("locate-attention");
  });
});
