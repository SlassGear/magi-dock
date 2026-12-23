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
});
