import { renderToStaticMarkup } from "react-dom/server";
import { afterEach, expect, it, vi } from "vitest";
import { Loading } from "../components/Loading";
import { startingMcp, startingVerb } from "../composer/StatusLine";
import { warm } from "./warm";

afterEach(() => vi.unstubAllGlobals());

it("tells the workbench once a minute per engine, never for Claude", () => {
  const asked: string[] = [];
  vi.stubGlobal("fetch", (url: string) => {
    asked.push(url);
    return Promise.reject(new Error("offline"));
  });
  warm("claude", "sessions/a/warm", undefined, 0);
  expect(asked).toHaveLength(0);
  warm("codex", "sessions/a/warm", undefined, 0);
  warm("codex", "sessions/a/warm", undefined, 59_000);
  expect(asked).toHaveLength(1);
  warm("codex", "sessions/a/warm", undefined, 60_000);
  expect(asked).toHaveLength(2);
  // Another folder is another engine.
  warm("agy", "engines/warm", { cwd: "/a" }, 60_001);
  warm("agy", "engines/warm", { cwd: "/b" }, 60_002);
  expect(asked).toHaveLength(4);
});

it("says what an engine waits for while it starts", () => {
  expect(startingMcp({ done: 3, total: 8 })).toBe("Starting MCP servers (3/8)");
  expect(
    startingMcp({ done: 3, total: 8, waiting: ["a", "b", "c", "d", "e"] }),
  ).toBe("Starting MCP servers (3/8) · a, b, c +2");
  expect(startingVerb("agy")).toContain("signing in");
  expect(startingVerb("codex")).toBe("Starting Codex");
  expect(startingVerb("dsh")).toBe("Starting DSH");
});

it("does not flash for what is quick", () => {
  expect(renderToStaticMarkup(<Loading>Reading</Loading>)).toBe("");
  const html = renderToStaticMarkup(
    <Loading wait={0} detail="It signs in first.">
      Reading
    </Loading>,
  );
  expect(html).toContain("px-chase");
  expect(html).toContain("It signs in first.");
});
