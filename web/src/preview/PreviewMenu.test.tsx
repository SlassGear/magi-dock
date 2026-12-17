import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { renderToStaticMarkup } from "react-dom/server";
import { PreviewMenu } from "./PreviewPanel";

// The menu is drawn in place for the static render.
vi.mock("react-dom", async (actual) => ({
  ...(await actual<typeof import("react-dom")>()),
  createPortal: (node: unknown) => node,
}));

describe("the preview's ⋯ menu", () => {
  beforeEach(() => vi.stubGlobal("document", { body: null }));
  afterEach(() => vi.unstubAllGlobals());
  const menu = (path?: string) =>
    renderToStaticMarkup(
      <PreviewMenu
        x={0}
        y={0}
        path={path}
        canNewTab
        fullScreen
        onDownload={() => {}}
        onNewTab={() => {}}
        onFullScreen={() => {}}
        onClose={() => {}}
      />,
    );
  it("copies and downloads a file, opens it in a new tab and full screen", () => {
    const html = menu("/w/site/index.html");
    for (const item of [
      "Copy path",
      "Download",
      "Open in a new tab",
      "Full screen",
    ])
      expect(html).toContain(`<span>${item}</span>`);
  });
  it("has no path to copy for a service", () => {
    const html = menu();
    expect(html).not.toContain("Copy path");
    expect(html).not.toContain("Download");
    expect(html).toContain("<span>Open in a new tab</span>");
  });
});
