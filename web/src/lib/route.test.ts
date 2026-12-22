import { describe, expect, it } from "vitest";
import {
  homeSession,
  parseRoute,
  routePath,
  screenRoute,
  type Route,
} from "./route";

describe("page addresses", () => {
  it("go both ways", () => {
    const routes: Route[] = [
      { kind: "home" },
      { kind: "session", id: "codex:01a2-ff" },
      { kind: "session", id: "claude:3f0c 2/x?y#z" },
      { kind: "session", id: "会话-1" },
      { kind: "assistant", dir: "main" },
      { kind: "assistant", dir: "pr review" },
      { kind: "wiki" },
      { kind: "wiki", path: "games.md" },
      { kind: "wiki", path: "example.org/pull requests#1.md" },
      { kind: "wiki", graph: true },
      { kind: "wiki", path: "work/notes.md", graph: true },
    ];
    for (const r of routes) expect(parseRoute(routePath(r))).toEqual(r);
    expect(routePath({ kind: "session", id: "codex:01a2" })).toBe(
      "/session/codex:01a2",
    );
  });
  it("keep a wiki page's folders readable", () => {
    expect(routePath({ kind: "wiki", path: "example.org/a b.md" })).toBe(
      "/wiki/example.org/a%20b.md",
    );
    expect(parseRoute("/wiki/")).toEqual({ kind: "wiki" });
    expect(parseRoute("/wiki-graph/x.md")).toEqual({
      kind: "wiki",
      path: "x.md",
      graph: true,
    });
    for (const p of ["/wiki/a//b.md", "/wiki/../x.md", "/wiki/%zz"])
      expect(parseRoute(p)).toEqual({ kind: "unknown" });
    expect(
      screenRoute({ active: "s", composing: null, wiki: { path: "a.md" } }),
    ).toEqual({ kind: "wiki", path: "a.md" });
  });
  it("know the home page and nothing else", () => {
    expect(parseRoute("/")).toEqual({ kind: "home" });
    expect(parseRoute("")).toEqual({ kind: "home" });
    expect(parseRoute("/index.html")).toEqual({ kind: "home" });
    expect(parseRoute("/session/codex:1/")).toEqual({
      kind: "session",
      id: "codex:1",
    });
    for (const p of [
      "/session/",
      "/session",
      "/foo",
      "/assistant/a/b",
      "/session/%zz",
      "/sessions/codex:1",
    ])
      expect(parseRoute(p), p).toEqual({ kind: "unknown" });
  });
  it("follow what is on screen", () => {
    const main = { dir: "main" };
    expect(screenRoute({ active: "s1", composing: null })).toEqual({
      kind: "session",
      id: "s1",
    });
    expect(
      screenRoute({ active: "s1", composing: null, ongoingDir: "main" }),
    ).toEqual({ kind: "assistant", dir: "main" });
    expect(
      screenRoute({ active: "s1", composing: { assistant: main } }),
    ).toEqual({ kind: "assistant", dir: "main" });
    expect(screenRoute({ active: "s1", composing: {} })).toEqual({
      kind: "home",
    });
    expect(screenRoute({ active: "", composing: null })).toEqual({
      kind: "home",
    });
  });
  it("open home on the most recent session of its own", () => {
    expect(homeSession([])).toBe("");
    expect(
      homeSession([
        { id: "a", updated: "2026-12-01T01:00:00Z" },
        { id: "b", updated: "2026-12-01T03:00:00Z" },
        { id: "c", parentId: "b", updated: "2026-12-01T04:00:00Z" },
        { id: "d" },
      ]),
    ).toBe("b");
    expect(homeSession([{ id: "x", parentId: "y" }])).toBe("x");
  });
});
