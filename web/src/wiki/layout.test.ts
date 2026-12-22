import { describe, expect, it } from "vitest";
import {
  drawnRadius,
  fit,
  nearest,
  placeTitles,
  zoomAt,
  type Node,
  type View,
} from "./layout";

const node = (id: string, x: number, y: number, degree = 0): Node => ({
  id,
  x,
  y,
  degree,
});

describe("zoomAt", () => {
  it("keeps the point it zooms around in place", () => {
    const v: View = { x: 30, y: -20, k: 0.5 };
    const z = zoomAt(v, 1.7, 200, 120);
    expect(z.k).toBeCloseTo(0.85);
    expect((200 - z.x) / z.k).toBeCloseTo((200 - v.x) / v.k);
    expect((120 - z.y) / z.k).toBeCloseTo((120 - v.y) / v.k);
  });
  it("stops at its limits without moving", () => {
    expect(zoomAt({ x: 5, y: 6, k: 4 }, 3, 50, 50)).toEqual({
      x: 5,
      y: 6,
      k: 4,
    });
    expect(zoomAt({ x: 0, y: 0, k: 0.3 }, 0.01, 0, 0).k).toBe(0.2);
  });
});

describe("fit", () => {
  it("leaves room for the titles at the edges, in screen pixels", () => {
    const nodes = [node("a", -400, 0), node("b", 400, 50), node("c", 0, 300)];
    const v = fit(nodes, 390, 480, () => 70);
    for (const n of nodes) {
      expect(v.x + n.x! * v.k - 70).toBeGreaterThanOrEqual(0);
      expect(v.x + n.x! * v.k + 70).toBeLessThanOrEqual(390);
    }
    // As large as fits: the outer titles reach the margins.
    expect(v.k * 800 + 140).toBeCloseTo(390 - 24, 1);
  });
  it("does not let one long title take the room", () => {
    const nodes = [node("a", -400, 0), node("b", 400, 0)];
    expect(fit(nodes, 390, 480, () => 5000).k).toBeGreaterThan(0.2);
  });
});

describe("nearest", () => {
  const nodes = [node("a", 0, 0), node("b", 100, 0)];
  const v: View = { x: 10, y: 10, k: 0.3 };
  it("takes the closest within reach, in screen pixels", () => {
    // a is drawn at 10,10 and b at 40,10.
    expect(nearest(nodes, v, 24, 10, 22)?.id).toBe("a");
    expect(nearest(nodes, v, 28, 10, 22)?.id).toBe("b");
    expect(nearest(nodes, v, 10, 35, 22)).toBeUndefined();
  });
  it("takes the dot under the press before a closer centre", () => {
    const hub = node("hub", 0, 0, 30);
    const small = node("small", 33, 0);
    const at = { x: 0, y: 0, k: 0.4 };
    for (const list of [
      [hub, small],
      [small, hub],
    ])
      expect(nearest(list, at, 8, 0, 8)?.id).toBe("hub");
  });
  it("takes a press on a dot larger than the reach", () => {
    const big = node("big", 0, 0, 16);
    const near = { x: 0, y: 0, k: 4 };
    const edge = drawnRadius(big, 4) * 4 - 1;
    expect(edge).toBeGreaterThan(8);
    expect(nearest([big], near, edge, 0, 8)?.id).toBe("big");
  });
});

it("dots stop shrinking when zoomed out, and keep their order", () => {
  const small = node("s", 0, 0);
  const hub = node("h", 0, 0, 9);
  expect(drawnRadius(small, 0.35) * 0.35).toBeCloseTo(4.5 * 0.7);
  expect(drawnRadius(small, 1)).toBe(4.5);
  expect(drawnRadius(hub, 0.35)).toBeGreaterThan(drawnRadius(small, 0.35));
});

describe("placeTitles", () => {
  const titles = [
    { node: node("first", 0, 0), text: "First page" },
    { node: node("second", 30, 2), text: "Second page" },
    { node: node("far", 0, 300), text: "Far page" },
  ];
  it("leaves out a title that would cover one before it", () => {
    expect([...placeTitles(titles, 1, 11)]).toEqual(["first", "far"]);
  });
  it("shows it once zoomed in", () => {
    expect(placeTitles(titles, 4, 11).size).toBe(3);
  });
  it("gives Chinese titles their width", () => {
    const at = (text: string) => [
      { node: node("a", 0, 0), text },
      { node: node("b", 50, 0), text },
    ];
    expect(placeTitles(at("abcdef"), 1, 11).size).toBe(2);
    expect(placeTitles(at("家庭实验室"), 1, 11).size).toBe(1);
  });
});
