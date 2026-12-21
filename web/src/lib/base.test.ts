import { describe, expect, it } from "vitest";
import { apiUrl, stripBase, storageKey, withBase } from "./base";
import { socketUrl } from "../preview/terminal";
import { fileFrameSrc, frameBase } from "../preview/frameHistory";
import { movedTo } from "../components/settings/BasePath";
import { parseRoute, routePath } from "./route";

const B = "/aw1/";

describe("the path prefix", () => {
  it("leaves addresses as they are at the root", () => {
    expect(apiUrl("sessions")).toBe("/api/sessions");
    expect(withBase("/api/uploads/x.png")).toBe("/api/uploads/x.png");
    expect(stripBase("/session/a")).toBe("/session/a");
    expect(storageKey("workbench-theme")).toBe("workbench-theme");
  });

  it("puts the workbench's own addresses under it", () => {
    expect(apiUrl("events?after=3", B)).toBe("/aw1/api/events?after=3");
    expect(withBase("/api/uploads/x.png", B)).toBe("/aw1/api/uploads/x.png");
    expect(withBase("/__files/tok/a.html", B)).toBe("/aw1/__files/tok/a.html");
    // Not the workbench's: kept.
    expect(withBase("https://example.com/a", B)).toBe("https://example.com/a");
    expect(withBase("//cdn.example/a", B)).toBe("//cdn.example/a");
  });

  it("gives routes the page address without it", () => {
    expect(stripBase("/aw1/session/codex:1", B)).toBe("/session/codex:1");
    expect(stripBase("/aw1/", B)).toBe("/");
    expect(stripBase("/aw1", B)).toBe("/");
    expect(parseRoute(stripBase("/aw1/session/codex:1", B))).toEqual({
      kind: "session",
      id: "codex:1",
    });
    expect(withBase(routePath({ kind: "assistant", dir: "mail" }), B)).toBe(
      "/aw1/assistant/mail",
    );
  });

  it("keeps browser settings apart per prefix", () => {
    expect(storageKey("workbench-theme", B)).toBe("/aw1/workbench-theme");
  });

  it("reaches the terminal socket under it", () => {
    expect(socketUrl("ab", { protocol: "https:", host: "x.example" }, B)).toBe(
      "wss://x.example/aw1/api/terminals/ab/socket",
    );
  });

  it("frames file previews under it", () => {
    const p = {
      url: "http://p-1.agent.localhost:1",
      fileUrl: "/__files/tok/r/a.html",
    };
    expect(fileFrameSrc(p.fileUrl, 2, "s", B)).toBe(
      "/aw1/__files/tok/r/a.html?r=2#s",
    );
    expect(frameBase(p, "file", "https://x.example", B)).toBe(
      "https://x.example/aw1/__files/tok/",
    );
    expect(frameBase(p, "file", "https://x.example", "/")).toBe(
      "https://x.example/__files/tok/",
    );
  });

  it("moves the page to a new prefix", () => {
    const loc = { pathname: "/aw1/session/a", search: "?x=1" };
    expect(movedTo("/aw2/", loc, B)).toBe("/aw2/session/a?x=1");
    expect(movedTo("/", loc, B)).toBe("/session/a?x=1");
    expect(movedTo("/aw1/", { pathname: "/session/a", search: "" }, "/")).toBe(
      "/aw1/session/a",
    );
  });
});
