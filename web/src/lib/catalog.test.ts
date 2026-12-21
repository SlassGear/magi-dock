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
    expect(agentsOf({})).toEqual(["claude", "codex", "agy"]);
    expect(agentsOf({ agents: [] })).toEqual(["claude", "codex", "agy"]);
    expect(agentsOf({ agents: ["codex"] })).toEqual(["codex"]);
  });
});
