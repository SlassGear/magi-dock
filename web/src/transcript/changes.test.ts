import { describe, expect, it } from "vitest";
import { parseUnified } from "./diff";
import { withoutDetails } from "./details";
import { applyEvents, emptyState } from "./reducer";
import { toolDiff, toolSummary } from "./summarize";
import type { WorkbenchEvent } from "./model";

const event = (data: Record<string, unknown>, seq = 1): WorkbenchEvent => ({
  seq,
  session: "s",
  kind: "changes",
  data,
  time: "2026-01-02T03:04:05Z",
});
const show = (...events: WorkbenchEvent[]) =>
  applyEvents(emptyState(), events, { agent: "codex", history: false });

const diff =
  "diff --git a/a.sql b/a.sql\nindex 1..2 100644\n--- a/a.sql\n+++ b/a.sql\n@@ -1,2 +1,1 @@\n--- a comment\n select 1;\n" +
  "diff --git a/logo.png b/logo.png\nnew file mode 100644\nBinary files /dev/null and b/logo.png differ\n";

describe("changes", () => {
  it("shows a git diff as one card", () => {
    const s = show(event({ diff, files: ["a.sql", "logo.png"], asked: true }));
    const tool = s.blocks.get("changes:1")!.tool!;
    expect(tool).toMatchObject({
      name: "Changes",
      input: { files: "a.sql, logo.png" },
    });
    expect(toolSummary(tool, toolDiff(tool)).lines).toEqual(["+0 −1"]);
  });

  it("says what is too large to show", () => {
    const s = show(
      event({ diff: "", files: ["big.txt"], omitted: ["big.txt"], more: 2 }),
    );
    const tool = s.blocks.get("changes:1")!.tool!;
    expect(tool.input).toEqual({ files: "big.txt and 2 more" });
    expect(toolSummary(tool, toolDiff(tool)).lines).toEqual([
      "Not shown here: big.txt and 2 more",
    ]);
  });

  it("replaces the card of the same turn", () => {
    const s = show(
      event({ id: "t1", diff, files: ["a.sql"] }, 1),
      event({ id: "t1", diff, files: ["a.sql", "b"] }, 2),
    );
    expect(s.keys).toEqual(["changes:t1"]);
  });

  it("stays in sight when it was asked for", () => {
    const rows = (asked: boolean) => {
      const s = show(event({ diff, files: ["a.sql"], asked }));
      const think = { key: "t", kind: "thinking" as const, text: "hm" };
      return withoutDetails([think, ...s.keys.map((k) => s.blocks.get(k)!)], {
        level: "replies",
        running: false,
        asks: new Map(),
        isOpen: () => false,
      }).map((i) => i.kind);
    };
    expect(rows(true)).toEqual(["work", "tool"]);
    expect(rows(false)).toEqual(["work"]);
  });
});

describe("parseUnified", () => {
  it("reads content that looks like a file head as content", () => {
    expect(parseUnified(diff).map((l) => l.op + l.text)).toEqual([
      "@a/a.sql",
      "@b/a.sql",
      "@@@ -1,2 +1,1 @@",
      "--- a comment",
      " select 1;",
      "@new file mode 100644",
      "@Binary files /dev/null and b/logo.png differ",
    ]);
  });
});
