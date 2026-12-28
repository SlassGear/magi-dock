import { describe, expect, it } from "vitest";
import { Following } from "./following";

const at = (scrollTop: number, scrollHeight: number, clientHeight = 600) => ({
  scrollTop,
  scrollHeight,
  clientHeight,
});

describe("Following", () => {
  it("goes on when rows grew before the page's own scroll was heard of", () => {
    const f = new Following();
    f.placed(6629);
    f.scrolled(at(6629, 7440));
    expect(f.on).toBe(true);
  });

  it("stops when the reader scrolls up, and stays so as rows come", () => {
    const f = new Following();
    f.placed(6000);
    f.scrolled(at(5800, 6600));
    expect(f.on).toBe(false);
    f.scrolled(at(5800, 9000));
    expect(f.on).toBe(false);
  });

  it("notices a slow scroll up, a pixel at a time", () => {
    const f = new Following();
    f.placed(6000);
    for (let top = 5999; top >= 5930; top--) f.scrolled(at(top, 6600));
    expect(f.on).toBe(false);
  });

  it("is not stopped by scrolling down after output that runs ahead", () => {
    const f = new Following();
    f.placed(6000);
    f.scrolled(at(6050, 7000));
    expect(f.on).toBe(true);
  });

  it("starts again at the end, not where a row was kept in place", () => {
    const f = new Following();
    f.placed(6000);
    f.scrolled(at(3000, 6600));
    f.placed(4000);
    f.scrolled(at(4000, 7600));
    expect(f.on).toBe(false);
    f.scrolled(at(6960, 7600));
    expect(f.on).toBe(true);
  });

  it("stops when the reader who went to the end leaves it again", () => {
    const f = new Following();
    f.placed(1000);
    f.scrolled(at(500, 7600));
    f.scrolled(at(7000, 7600));
    expect(f.on).toBe(true);
    f.scrolled(at(5000, 7600));
    expect(f.on).toBe(false);
  });
});
