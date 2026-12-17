import { describe, expect, it } from "vitest";
import {
  canGo,
  emptyHistory,
  sameDoc,
  frameBase,
  go,
  navReport,
  report,
  unknown,
  fileFrameSrc,
  frameAddress,
} from "./frameHistory";

const B = "http://agent.localhost:17880/__files/tok/";

describe("a preview frame's history", () => {
  it("goes back and forward over the pages followed", () => {
    let h = report(emptyHistory, B + "a.html");
    expect(canGo(h, -1)).toBe(false);
    h = report(h, B + "b.html");
    h = report(h, B + "b.html#part");
    expect(h.entries).toEqual([B + "a.html", B + "b.html", B + "b.html#part"]);
    const back = go(h, -1)!;
    expect(back.url).toBe(B + "b.html");
    h = report(back.history, B + "b.html");
    expect(h.index).toBe(1);
    expect(h.going).toBeUndefined();
    expect(canGo(h, 1)).toBe(true);
    h = report(go(h, -1)!.history, B + "a.html");
    expect([h.index, canGo(h, -1), canGo(h, 1)]).toEqual([0, false, true]);
    h = report(go(h, 1)!.history, B + "b.html");
    expect(h.index).toBe(1);
    // A new page drops what was ahead.
    h = report(h, B + "c.html");
    expect(h.entries).toEqual([B + "a.html", B + "b.html", B + "c.html"]);
    expect(canGo(h, 1)).toBe(false);
  });

  it("keeps a reload and a replaced entry in place", () => {
    let h = report(report(emptyHistory, B + "a.html"), B + "b.html");
    expect(report(h, B + "b.html")).toEqual(h);
    h = report(h, B + "b.html?tab=2", true);
    expect(h.entries).toEqual([B + "a.html", B + "b.html?tab=2"]);
    expect(h.index).toBe(1);
  });

  it("steps past pages that said nothing", () => {
    let h = report(emptyHistory, B + "a.html");
    h = unknown(h);
    expect(h.entries).toEqual([B + "a.html", null]);
    expect(canGo(h, -1)).toBe(true);
    const back = go(h, -1)!;
    h = report(back.history, B + "a.html");
    // Forward would go to a page whose address is not known.
    expect(canGo(h, 1)).toBe(false);
    // Sent somewhere that does not report: it is there all the same.
    h = report(report(emptyHistory, B + "a.html"), B + "big.html");
    h = unknown(go(h, -1)!.history);
    expect(h.index).toBe(0);
  });

  it("knows a move to an #anchor stays on the page", () => {
    expect(sameDoc(B + "b.html", B + "b.html#part")).toBe(true);
    expect(sameDoc(B + "b.html#part", B + "b.html#top")).toBe(true);
    // Dropping the anchor loads the page again.
    expect(sameDoc(B + "b.html#part", B + "b.html")).toBe(false);
    expect(sameDoc(B + "a.html", B + "b.html#part")).toBe(false);
  });

  it("takes only its own pages' reports", () => {
    expect(navReport({ type: "aw-preview-nav", url: B + "a.html" }, B)).toEqual(
      { url: B + "a.html", replace: false, load: false },
    );
    expect(
      navReport(
        { type: "aw-preview-nav", url: B + "a", replace: true, load: true },
        B,
      ),
    ).toEqual({ url: B + "a", replace: true, load: true });
    expect(
      navReport({ type: "aw-preview-nav", url: "https://x.test/" }, B),
    ).toBeNull();
    expect(
      navReport({ type: "aw-preview-nav", url: "javascript:alert(1)" }, B),
    ).toBeNull();
    expect(navReport({ type: "other", url: B }, B)).toBeNull();
    expect(navReport("aw-preview-nav", B)).toBeNull();
  });

  it("knows where a preview's pages are", () => {
    expect(
      frameBase(
        {
          url: "http://p-1.agent.localhost:17880",
          fileUrl: "/__files/tok/site/a.html",
        },
        "file",
        "http://agent.localhost:17880",
      ),
    ).toBe(B);
    expect(
      frameBase({ url: "http://p-1.agent.localhost:17880" }, "origin", "x"),
    ).toBe("http://p-1.agent.localhost:17880/");
  });
});

describe("a file preview's address", () => {
  it("asks again on reload and opens at a section", () => {
    expect(fileFrameSrc("/__files/t/a.html", 0)).toBe("/__files/t/a.html");
    expect(fileFrameSrc("/__files/t/a.html", 2, "compare")).toBe(
      "/__files/t/a.html?r=2#compare",
    );
  });
  it("is where a link to a section moves the frame", () => {
    const p = {
      url: "http://p-abc.agent.localhost:17880",
      entry: "/evidence/index.html",
      fileUrl: "/__files/t/index.html",
    };
    expect(frameAddress(p, "origin", 3, "http://x", "later")).toBe(
      "http://p-abc.agent.localhost:17880/evidence/index.html#later",
    );
    expect(frameAddress(p, "file", 2, "http://h:1", "later")).toBe(
      "http://h:1/__files/t/index.html?r=2#later",
    );
  });
});
