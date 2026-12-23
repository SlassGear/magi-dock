import { describe, expect, it } from "vitest";
import { renderToStaticMarkup } from "react-dom/server";
import { AGENT_IDS, agentLabel } from "../lib/agents";
import {
  AGY_ICON,
  AgentIcon,
  CLAUDE_ICON,
  CODEX_ICON,
  DSH_ICON,
} from "./AgentIcon";

describe("agent marks", () => {
  it("are 16 by 16, with their ink 14 wide in the middle 14 by 14", () => {
    for (const grid of [CLAUDE_ICON, CODEX_ICON, AGY_ICON, DSH_ICON]) {
      expect(grid).toHaveLength(16);
      const ink = grid.flatMap((row, y) =>
        [...row].flatMap((c, x) => (c === "." ? [] : [{ x, y }])),
      );
      expect(grid.every((row) => row.length === 16)).toBe(true);
      expect(Math.min(...ink.map((p) => p.x))).toBe(1);
      expect(Math.max(...ink.map((p) => p.x))).toBe(14);
      expect(Math.min(...ink.map((p) => p.y))).toBeGreaterThanOrEqual(1);
      expect(Math.max(...ink.map((p) => p.y))).toBeLessThanOrEqual(14);
    }
  });

  it("name every agent", () => {
    for (const agent of AGENT_IDS) {
      const html = renderToStaticMarkup(<AgentIcon agent={agent} />);
      expect(html).toContain(`agent-icon ${agent}`);
      expect(html).toContain(`aria-label="${agentLabel(agent)}"`);
    }
  });
});
