import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { renderToStaticMarkup } from "react-dom/server";
import { STORED_MAX, readKept, writeKept } from "../lib/stored";
import {
  keepLimit,
  keepOpen,
  keptLimit,
  keptOpen,
  keptUnder,
  useKeptLimit,
  useKeptOpen,
} from "./folding";
import { LIST_SHOWN } from "./limit";

describe("what the user unfolded in the sidebar", () => {
  let kept: Map<string, string>;
  beforeEach(() => {
    kept = new Map();
    vi.stubGlobal("localStorage", {
      getItem: (k: string) => kept.get(k) ?? null,
      setItem: (k: string, v: string) => void kept.set(k, v),
    });
  });
  afterEach(() => vi.unstubAllGlobals());

  it("is kept for each list on its own, and dropped at its default", () => {
    keepOpen("pinned:codex:a", true);
    keepLimit("folder:/w", 20);
    expect(keptOpen("pinned:codex:a")).toBe(true);
    expect(keptOpen("tree:codex:a")).toBe(false);
    expect([keptLimit("folder:/w"), keptLimit("related:/w")]).toEqual([
      20,
      LIST_SHOWN,
    ]);
    keepOpen("pinned:codex:a", false);
    keepLimit("folder:/w", LIST_SHOWN);
    expect([...kept.values()]).toEqual(["{}", "{}"]);
  });

  it("is there when a list is drawn again", () => {
    keepOpen("related:/w", true);
    keepLimit("related:/w", 35);
    function Shown({ id, initial }: { id: string; initial?: boolean }) {
      const [open] = useKeptOpen(id, initial);
      const [limit] = useKeptLimit(id);
      return `${open} ${limit}`;
    }
    const shown = (id: string, initial?: boolean) =>
      renderToStaticMarkup(<Shown id={id} initial={initial} />);
    expect(shown("related:/w")).toBe("true 35");
    expect(shown("related:/x")).toBe("false 5");
    // It holds the open session: opened, and nothing kept of that.
    expect(shown("tree:codex:a", true)).toBe("true 5");
    expect(keptOpen("tree:codex:a")).toBe(false);
  });

  it("names the assistants unfolded", () => {
    keepOpen("assistant:mail", true);
    keepOpen("assistant:news", true);
    keepOpen("assistants:codex:a", true);
    keepOpen("assistant:news", false);
    expect(keptUnder("assistant:")).toEqual(["mail"]);
  });

  it("does not grow forever: those written longest ago go", () => {
    for (let i = 0; i < STORED_MAX; i++) keepOpen("tree:" + i, true);
    keepOpen("tree:0", true);
    keepOpen("tree:new", true);
    expect(Object.keys(readKept("workbench-rows"))).toHaveLength(STORED_MAX);
    expect(["0", "1", "2", "new"].map((i) => keptOpen("tree:" + i))).toEqual([
      true,
      false,
      true,
      true,
    ]);
  });

  it("takes only what it could have written", () => {
    for (const bad of ["{", "null", "[1]", '"x"', "7"]) {
      kept.set("workbench-limits", bad);
      expect(keptLimit("pinned")).toBe(LIST_SHOWN);
    }
    for (const n of ["20", 7.5, -3, 0, null, true]) {
      kept.set("workbench-limits", JSON.stringify({ pinned: n }));
      expect(keptLimit("pinned")).toBe(LIST_SHOWN);
    }
    kept.set("workbench-limits", "null");
    keepLimit("pinned", 20);
    expect(keptLimit("pinned")).toBe(20);
  });

  it("sees what another tab wrote, and does without storage", () => {
    keepLimit("pinned", 20);
    kept.set("workbench-limits", '{"pinned":35}');
    expect(keptLimit("pinned")).toBe(35);
    vi.stubGlobal("localStorage", undefined);
    expect(() => writeKept("workbench-limits", "pinned", 50)).not.toThrow();
    expect(keptLimit("pinned")).toBe(LIST_SHOWN);
  });
});
