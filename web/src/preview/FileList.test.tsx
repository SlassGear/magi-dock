import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { renderToStaticMarkup } from "react-dom/server";
import {
  FileList,
  FileMenu,
  absolutePath,
  parentFolder,
  type Entry,
} from "./FileList";

// The menu is drawn in place for the static render.
vi.mock("react-dom", async (actual) => ({
  ...(await actual<typeof import("react-dom")>()),
  createPortal: (node: unknown) => node,
}));

const entries: Entry[] = [
  { name: "dist", path: "dist", directory: true, size: 0 },
  { name: "app.zip", path: "app.zip", directory: false, size: 2048 },
];

const render = (located?: string) =>
  renderToStaticMarkup(
    <FileList
      path=""
      entries={entries}
      located={located}
      refreshing={false}
      hasSession
      onUp={() => {}}
      onRefresh={() => {}}
      onOpen={() => {}}
      onReveal={() => {}}
      onDownload={() => {}}
    />,
  );

describe("the panel's file list", () => {
  it("marks the entry a link pointed at", () => {
    const html = render("app.zip");
    expect(html).toContain('class="located" aria-haspopup="menu"');
    expect(html.match(/located/g)).toHaveLength(1);
    expect(render()).not.toContain("located");
  });
  it("offers each entry a menu", () => {
    expect(render().match(/aria-haspopup="menu"/g)).toHaveLength(2);
  });
});

describe("an entry's menu", () => {
  // Where the portal would go; the static render draws it in place.
  beforeEach(() => vi.stubGlobal("document", { body: null }));
  afterEach(() => vi.unstubAllGlobals());
  const menu = (here?: boolean) =>
    renderToStaticMarkup(
      <FileMenu
        at={{ x: 0, y: 0 }}
        here={here}
        name="app.zip"
        path="/w/out/app.zip"
        onReveal={() => {}}
        onDownload={() => {}}
        onClose={() => {}}
      />,
    );
  it("downloads, and shows it in the file manager on this computer", () => {
    const html = menu(true);
    expect(html).toContain("<span>Copy path</span>");
    expect(html).toContain("<span>Download</span>");
    expect(html).toContain("<span>Open in system file manager</span>");
  });
  it("only downloads away from it", () => {
    const html = menu(false);
    expect(html).toContain("<span>Download</span>");
    expect(html).not.toContain("file manager");
  });
});

describe("the path an entry's menu copies", () => {
  it("is absolute, to paste anywhere", () => {
    expect(absolutePath("out/app.zip", "/home/u/proj")).toBe(
      "/home/u/proj/out/app.zip",
    );
    expect(absolutePath("out/", "/home/u/proj/")).toBe("/home/u/proj/out");
    expect(absolutePath("", "/home/u/proj")).toBe("/home/u/proj");
    expect(absolutePath("a.txt", "/")).toBe("/a.txt");
    expect(absolutePath("/etc/hosts", "/home/u/proj")).toBe("/etc/hosts");
    expect(absolutePath("~/notes.md", "/home/u/proj")).toBe("~/notes.md");
    expect(absolutePath("src/a.go", "C:\\work\\proj")).toBe(
      "C:\\work\\proj\\src\\a.go",
    );
    expect(absolutePath("D:/x/y.txt", "C:\\work")).toBe("D:/x/y.txt");
    expect(absolutePath("a.txt", "")).toBe("a.txt");
  });
});

describe("the folder above", () => {
  it("goes up past the session's directory and stops at the root", () => {
    expect(parentFolder("src/app")).toBe("src");
    expect(parentFolder("src")).toBe("");
    expect(parentFolder("", "/home/u/proj")).toBe("/home/u");
    expect(parentFolder(".", "/proj")).toBe("/");
    expect(parentFolder("/home/u")).toBe("/home");
    expect(parentFolder("/home")).toBe("/");
    expect(parentFolder("/")).toBe("/");
    expect(parentFolder("..")).toBe("../..");
    expect(parentFolder("~/notes")).toBe("~");
    expect(parentFolder("C:/Users")).toBe("C:/");
  });
});
