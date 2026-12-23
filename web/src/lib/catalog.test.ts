import { AGENT_IDS } from "./agents";
import { describe, expect, it } from "vitest";
import { agentsOf, catalogName } from "./assistants";

describe("catalogs", () => {
  it("names a catalog as people say it", () => {
    expect(
      catalogName("https://github.com/SlassGear/magi-dock-assistants.git"),
    ).toBe("SlassGear/magi-dock-assistants");
    expect(catalogName("file:///tmp/cat")).toBe("/tmp/cat");
  });
  it("offers the agents its author made it for, or all", () => {
    expect(agentsOf({})).toEqual(AGENT_IDS);
    expect(agentsOf({ agents: [] })).toEqual(AGENT_IDS);
    expect(agentsOf({ agents: ["codex"] })).toEqual(["codex"]);
  });
});
