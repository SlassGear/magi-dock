import { describe, expect, it } from "vitest";
import { renderToStaticMarkup } from "react-dom/server";
import { AgentIcon, DSH_ICON } from "./AgentIcon";

describe("DSH agent mark", () => {
  it("is a complete 16 by 16 mark with its own identity", () => {
    expect(DSH_ICON).toHaveLength(16);
    expect(DSH_ICON.every((row) => row.length === 16)).toBe(true);
    const html = renderToStaticMarkup(<AgentIcon agent="dsh" />);
    expect(html).toContain("agent-icon dsh");
    expect(html).toContain('aria-label="DSH"');
  });

  it("draws the solid whale silhouette instead of the hollow D outline", () => {
    // Kept as a compact snapshot: pixel art changes must be deliberate.
    // The mark is a 16px reduction of DSH's own application icon.
    expect(DSH_ICON).toEqual([
      ".......D...D....",
      "...DDDDD...D....",
      ".DDDDDDDD..DDDDD",
      ".DDDDDDDD..DDDDD",
      "DDDDDDDDDD.DDDD.",
      "DDDDDDDDDDD.DD..",
      "D...DDDDDDDDDD..",
      "D....DDDD.DDDD..",
      "D.....DDD..DD...",
      "DD.....DDDDDD...",
      "DD.....DDDDDD...",
      ".DD.....DDDD....",
      ".DD..DD.DDDD....",
      "..DDDDDD.DDDD...",
      "...DDDDDDDDDD...",
      "....DDDDD.......",
    ]);
  });
});
