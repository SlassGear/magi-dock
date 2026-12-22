import { afterEach, describe, expect, it, vi } from "vitest";
import {
  chooseColumn,
  DEFAULTS,
  fitColumns,
  loadColumns,
  MIN_GRAPH,
  MIN_PAGE,
  saveColumns,
} from "./columns";

describe("fitColumns", () => {
  it("gives the chosen widths where there is room", () => {
    expect(fitColumns(DEFAULTS, 1200)).toEqual({
      ...DEFAULTS,
      over: false,
      stacked: false,
    });
  });
  it("takes from what is about the page first, then from the list", () => {
    expect(fitColumns(DEFAULTS, 920)).toMatchObject({ tree: 240, rail: 260 });
    expect(fitColumns(DEFAULTS, 860)).toMatchObject({ tree: 200, rail: 240 });
  });
  it("keeps the page readable at any width with room for it", () => {
    const wide = { tree: 480, rail: 640, graph: 800 };
    for (let room = 600; room < 2000; room++) {
      const f = fitColumns(wide, room);
      expect(room - f.tree - (f.over ? 0 : f.rail)).toBeGreaterThanOrEqual(
        MIN_PAGE,
      );
      if (!f.stacked) expect(room - f.graph).toBeGreaterThanOrEqual(MIN_GRAPH);
    }
  });
  it("shows what is about the page over it when there is no room", () => {
    expect(fitColumns(DEFAULTS, 839).over).toBe(true);
    expect(fitColumns(DEFAULTS, 840).over).toBe(false);
    expect(fitColumns(DEFAULTS, 330)).toMatchObject({
      tree: 180,
      over: true,
      stacked: true,
    });
  });
});

describe("chooseColumn", () => {
  const wide = { tree: 240, rail: 600, graph: 340 };
  it("keeps what a drag came to", () => {
    expect(chooseColumn(DEFAULTS, "rail", 380, 1200).rail).toBe(380);
    expect(chooseColumn(DEFAULTS, "rail", 900, 1200).rail).toBe(540);
  });
  it("keeps the choice when there is no room to change it", () => {
    expect(chooseColumn(wide, "rail", 276, 920)).toEqual(wide);
    // Nor when what was asked for happens to be the default.
    expect(chooseColumn(wide, "rail", 300, 944)).toEqual(wide);
  });
});

describe("loadColumns", () => {
  afterEach(() => vi.unstubAllGlobals());
  const store = (text?: string) => {
    const m = new Map<string, string>();
    vi.stubGlobal("localStorage", {
      getItem: (k: string) => text ?? m.get(k) ?? null,
      setItem: (k: string, v: string) => void m.set(k, v),
    });
  };
  it("gives back what was saved", () => {
    store();
    expect(loadColumns()).toEqual(DEFAULTS);
    saveColumns({ tree: 300, rail: 400, graph: 500 });
    expect(loadColumns()).toEqual({ tree: 300, rail: 400, graph: 500 });
  });
  it("survives anything else", () => {
    for (const bad of ["{", "null", "[]", '{"tree":"x"}']) {
      store(bad);
      expect(loadColumns()).toEqual(DEFAULTS);
    }
    store('{"tree":9999,"rail":1}');
    expect(loadColumns()).toEqual({ tree: 480, rail: 240, graph: 340 });
  });
});
