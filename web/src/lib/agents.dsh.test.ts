import { afterEach, describe, expect, it } from "vitest";
import {
  agentIds,
  agentLabel,
  enabledAgentIds,
  setExperimentalDsh,
} from "./agents";

describe("experimental DSH agent", () => {
  afterEach(() => setExperimentalDsh(false));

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

  it("takes the experimental gate from the running backend, not the bundle", () => {
    expect(enabledAgentIds()).toEqual(["claude", "codex", "agy"]);
    setExperimentalDsh(true);
    expect(enabledAgentIds()).toEqual(["claude", "codex", "agy", "dsh"]);
    setExperimentalDsh(false);
    expect(enabledAgentIds()).toEqual(["claude", "codex", "agy"]);
  });
});
