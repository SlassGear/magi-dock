import { describe, expect, it } from "vitest";
import { agentIds, agentLabel } from "./agents";

describe("experimental DSH agent", () => {
  it("is absent from the ordinary list and only listed when opted in", () => {
    expect(agentIds(false)).toEqual(["claude", "codex", "agy"]);
    expect(agentIds(true)).toEqual(["claude", "codex", "agy", "dsh"]);
  });

  it("has a display label without pretending to be another agent", () => {
    expect(agentLabel("dsh")).toBe("DSH");
    expect(agentLabel("claude")).toBe("Claude");
    expect(agentLabel("codex")).toBe("Codex");
    expect(agentLabel("agy")).toBe("Antigravity");
  });
});
