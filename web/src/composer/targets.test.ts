import { describe, expect, it } from "vitest";
import {
  completeTarget,
  mentions,
  routeTargets,
  targetItems,
  targetTrigger,
  type Target,
} from "./targets";

const targets: Target[] = [
  {
    token: "main",
    kind: "assistant",
    name: "Moss",
    id: "main",
    aliases: ["moss"],
  },
  {
    token: "bilibili",
    kind: "assistant",
    name: "BILIBILI 运营助手",
    id: "bilibili",
  },
  {
    token: "a1b2c3d4",
    kind: "session",
    name: "修复登录 bug",
    detail: "agent-workbench",
    id: "a1b2c3d4e5f6",
  },
  {
    token: "ffee0011",
    kind: "session",
    name: "Moss notes",
    id: "ffee00112233",
  },
];

describe("% targets", () => {
  it("triggers at the start of a word only, half- or full-width", () => {
    expect(targetTrigger("%mo", 3)).toMatchObject({
      query: "mo",
      delegate: false,
      start: 0,
    });
    expect(targetTrigger("hi ％mo", 6)).toMatchObject({
      query: "mo",
      start: 3,
    });
    expect(targetTrigger("hi %%mo", 7)).toMatchObject({
      query: "mo",
      delegate: true,
      start: 3,
    });
    for (const t of ["60%", "a%b", "http://x/%20", "50% off"])
      expect(targetTrigger(t, t.length)).toBeNull();
  });

  it("lists matches best first, assistants before sessions", () => {
    expect(targetItems("moss", targets).map((t) => t.token)).toEqual([
      "main",
      "ffee0011",
    ]);
    expect(targetItems("", targets).map((t) => t.token)).toEqual([
      "main",
      "bilibili",
      "a1b2c3d4",
      "ffee0011",
    ]);
    expect(targetItems("登录", targets).map((t) => t.token)).toEqual([
      "a1b2c3d4",
    ]);
    expect(targetItems("a1b2c3", targets)[0].token).toBe("a1b2c3d4");
    expect(targetItems("zzz", targets)).toEqual([]);
  });

  it("puts the picked one in place", () => {
    const t = targetTrigger("ask %mo now", 7)!;
    expect(completeTarget("ask %mo now", t, "main")).toEqual({
      text: "ask %main now",
      caret: 10,
    });
    const d = targetTrigger("%%b", 3)!;
    expect(completeTarget("%%b", d, "bilibili").text).toBe("%%bilibili ");
  });

  it("finds the targets named, leaving other % words as text", () => {
    expect(
      mentions("%moss and %d of 60% %a1b2c3", targets).map((m) => m.target.id),
    ).toEqual(["main", "a1b2c3d4e5f6"]);
  });

  it("sends to the targets, or asks through this session", () => {
    expect(routeTargets("no names here 60%", targets, "T")).toEqual({
      kind: "none",
    });
    const direct = routeTargets(
      "%moss remember: report on Friday",
      targets,
      'Today "x"',
    );
    expect(direct).toEqual({
      kind: "direct",
      targets: [targets[0]],
      text: '[From the user, sent from "Today  x"]\n\nremember: report on Friday',
    });
    const two = routeTargets("%main %a1b2c3d4 hi", targets, "T");
    expect(two.kind === "direct" && two.targets.map((t) => t.id)).toEqual([
      "main",
      "a1b2c3d4e5f6",
    ]);
    const via = routeTargets("check with %%bilibili what's due", targets, "T");
    expect(via.kind).toBe("delegate");
    if (via.kind === "delegate") {
      expect(
        via.text.startsWith(
          "check with BILIBILI 运营助手 what's due\n\n(Workbench: ask BILIBILI 运营助手 with",
        ),
      ).toBe(true);
      expect(via.text).toContain('agent-workbench ask bilibili "…"');
    }
    expect(routeTargets("%moss %%main x", targets, "T").kind).toBe("error");
    expect(routeTargets("%moss", targets, "T").kind).toBe("error");
  });

  it("ends a name at punctuation or Chinese, and starts one after Chinese", () => {
    expect(mentions("%moss, hi", targets).map((m) => m.target.id)).toEqual([
      "main",
    ]);
    expect(
      mentions("问一下％moss看看", targets).map((m) => m.target.id),
    ).toEqual(["main"]);
    expect(mentions("ask %moss.", targets).map((m) => m.target.id)).toEqual([
      "main",
    ]);
    expect(targetTrigger("问一下％mo", 6)).toMatchObject({
      query: "mo",
      start: 3,
    });
    expect(targetTrigger("(%mo", 4)).toMatchObject({ query: "mo" });
  });

  it("leaves the rest of the text as it is", () => {
    const code = "%moss fix:\n```py\ndef f():\n    return 1\n```";
    const r = routeTargets(code, targets, "T");
    expect(
      r.kind === "direct" && r.text.split("\n\n").slice(1).join("\n\n"),
    ).toBe("fix:\n```py\ndef f():\n    return 1\n```");
    const mid = routeTargets("tell %moss  that", targets, "T");
    expect(mid.kind === "direct" && mid.text.endsWith("tell  that")).toBe(true);
  });
});
