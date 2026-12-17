import { describe, expect, it, vi } from "vitest";
import { renderToStaticMarkup } from "react-dom/server";
import { Markdown } from "./Markdown";
import {
  EnvContext,
  MediaList,
  PathChip,
  PathCode,
  UrlLink,
  openWorkspacePath,
  pathItem,
  splitLineRef,
  opensInPanel,
  markdownPath,
  workspacePath,
  refusalHint,
  refusalOf,
  type Env,
} from "./media";

const env = (over: Partial<Env> = {}): Env => ({
  cwd: "/w",
  openUrl: () => {},
  openPath: () => {},
  media: () => null,
  reveal: () => {},
  locate: () => {},
  view: () => {},
  ...over,
});

const render = (node: React.ReactNode, e: Env = env()) =>
  renderToStaticMarkup(
    <EnvContext.Provider value={e}>{node}</EnvContext.Provider>,
  );

describe("what opens in the preview panel", () => {
  it("pages, documents, Markdown and text", () => {
    for (const p of [
      "docs/plan.md",
      "README.markdown",
      "out/report.html",
      "a.pdf",
      "data.json",
      "run.log",
      "src/main.go",
      "web/App.tsx",
      "Makefile",
      "deploy/Dockerfile",
      ".env.local",
    ])
      expect(opensInPanel(p), p).toBe(true);
  });
  it("not binaries, archives or folders", () => {
    for (const p of [
      "dist/app.zip",
      "sound.wav",
      "scene.blend",
      "bin/agent-workbench",
      "build/",
    ])
      expect(opensInPanel(p), p).toBe(false);
  });
});

describe("a path a session wrote", () => {
  it("previews what the panel shows and locates the rest", () => {
    const openPath = vi.fn();
    const locate = vi.fn();
    const reveal = vi.fn();
    const e = env({ openPath, locate, reveal });
    openWorkspacePath(e, "notes/plan.md", "/w/sub");
    openWorkspacePath(e, "dist/app.zip", "/w/sub");
    expect(openPath).toHaveBeenCalledWith("notes/plan.md", "/w/sub");
    expect(locate).toHaveBeenCalledWith("dist/app.zip", "/w/sub");
    expect(reveal).not.toHaveBeenCalled();
  });
  it("says so on links and inline code", () => {
    expect(render(<PathCode path="build/out.log" />)).toContain(
      'title="Preview build/out.log"',
    );
    expect(render(<PathCode path="dist/app.zip" />)).toContain(
      'title="Show dist/app.zip in Files"',
    );
    const chip = render(<PathChip path="/w/report.pdf" />);
    expect(chip).toContain('title="Preview report.pdf"');
    // Its side button shows it in the panel's file list, never the file
    // manager directly.
    expect(chip).toContain('aria-label="Show report.pdf in Files"');
    expect(chip).not.toContain("this computer");
  });
});

describe("the lines a link points to", () => {
  it("are read from the end of the path, as editors and GitHub write them", () => {
    expect(splitLineRef("/w/a.gd:127")).toEqual({
      path: "/w/a.gd",
      at: { line: 127 },
    });
    expect(splitLineRef("a.go:12:5")).toEqual({
      path: "a.go",
      at: { line: 12 },
    });
    expect(splitLineRef("a.go:12-20")).toEqual({
      path: "a.go",
      at: { line: 12, end: 20 },
    });
    expect(splitLineRef("a.go:12:5-20:3")).toEqual({
      path: "a.go",
      at: { line: 12, end: 20 },
    });
    expect(splitLineRef("a.go#L12")).toEqual({
      path: "a.go",
      at: { line: 12 },
    });
    expect(splitLineRef("a.go#L12C5")).toEqual({
      path: "a.go",
      at: { line: 12 },
    });
    expect(splitLineRef("a.go#L12-L20")).toEqual({
      path: "a.go",
      at: { line: 12, end: 20 },
    });
  });
  it("take a page's section off its path", () => {
    expect(splitLineRef("/w/goal-01/index.html#compare")).toEqual({
      path: "/w/goal-01/index.html",
      at: { anchor: "compare" },
    });
    expect(splitLineRef("docs/a.md#%E5%AF%B9%E6%AF%94")).toEqual({
      path: "docs/a.md",
      at: { anchor: "%E5%AF%B9%E6%AF%94" },
    });
    // A line is still a line; a name without an extension keeps its #.
    expect(splitLineRef("a.md#L3").at).toEqual({ line: 3 });
    for (const p of [
      "notes#1",
      "x.html#a/b",
      "x.html#",
      "dir#x/a.html",
      "D:\\work\\Lib.v2#beta\\readme.md",
    ])
      expect(splitLineRef(p), p).toEqual({ path: p });
    expect(splitLineRef("https://x.test/a.html#s")).toEqual({
      path: "https://x.test/a.html#s",
    });
    const openPath = vi.fn();
    const e = env({ openPath });
    const href = "/home/u/sky/evidence/goal-01/index.html#compare";
    const html = render(<UrlLink href={href}>对比</UrlLink>, e);
    expect(html).toContain('href="#/home/u/sky/evidence/goal-01/index.html"');
    expect(html).toContain("at #compare");
    openWorkspacePath(e, "/home/u/sky/evidence/goal-01/index.html", undefined, {
      anchor: "compare",
    });
    expect(openPath).toHaveBeenCalledWith(
      "/home/u/sky/evidence/goal-01/index.html",
      undefined,
      { anchor: "compare" },
    );
  });
  it("leave other paths as they are", () => {
    for (const p of ["a:b.txt", "notes.md", "a.go:0", "a.go:", ":12", "v1:2x"])
      expect(splitLineRef(p), p).toEqual({ path: p });
    // Web addresses keep their port and fragment; file:// is a path.
    for (const u of [
      "http://x:80",
      "https://example.com/a.go#L12",
      "http://localhost:5173/src/a.ts:12",
      "vscode://file/w/a.go:3",
    ])
      expect(splitLineRef(u), u).toEqual({ path: u });
    expect(splitLineRef("file:///w/a.go:12")).toEqual({
      path: "file:///w/a.go",
      at: { line: 12 },
    });
    // A range that runs backwards marks its first line only.
    expect(splitLineRef("a.go:20-12")).toEqual({
      path: "a.go",
      at: { line: 20 },
    });
  });
  it("open the file at them, or locate it without them", () => {
    const openPath = vi.fn();
    const locate = vi.fn();
    const e = env({ openPath, locate });
    const html = render(<UrlLink href="/w/sub/fx.gd:127">fx</UrlLink>, e);
    expect(html).toContain('href="#sub/fx.gd"');
    expect(html).toContain('title="Preview sub/fx.gd at line 127"');
    openWorkspacePath(e, "sub/fx.gd", "/w", { line: 127 });
    openWorkspacePath(e, "dist/app.zip", "/w", { line: 3 });
    expect(openPath).toHaveBeenCalledWith("sub/fx.gd", "/w", { line: 127 });
    expect(locate).toHaveBeenCalledWith("dist/app.zip", "/w");
  });
  it("leave web links as they are", () => {
    const openUrl = vi.fn();
    const openPath = vi.fn();
    const e = env({ openUrl, openPath });
    const gh = render(
      <UrlLink href="https://example.com/a.go#L12">gh</UrlLink>,
      e,
    );
    expect(gh).toContain('href="https://example.com/a.go#L12"');
    expect(gh).toContain('target="_blank"');
    const local = render(
      <UrlLink href="http://localhost:5173/src/a.ts:12">dev</UrlLink>,
      e,
    );
    expect(local).toContain('href="http://localhost:5173/src/a.ts:12"');
    expect(local).toContain("Open in preview panel");
    const file = render(<UrlLink href="file:///w/sub/a.go:12">f</UrlLink>, e);
    expect(file).toContain('href="#sub/a.go"');
    expect(file).toContain('title="Preview sub/a.go at line 12"');
  });
});

describe("paths outside the working directory", () => {
  const media = (p: string, _b?: string, _s?: string, thumb?: boolean) =>
    `/api/${thumb ? "thumb" : "media"}?path=${encodeURIComponent(p)}`;
  it("are asked for as written", () => {
    expect(workspacePath("/tmp/cmp/a.webp", "/w")).toBe("/tmp/cmp/a.webp");
    expect(workspacePath("file:///tmp/a%20b.png", "/w")).toBe("/tmp/a b.png");
    expect(workspacePath("~/notes/todo.md", "/w")).toBe("~/notes/todo.md");
    expect(workspacePath("../other/x.txt", "/w")).toBe("../other/x.txt");
    expect(workspacePath("C:/Users/x/a.md", "/w")).toBe("C:/Users/x/a.md");
    expect(workspacePath("file:///C:/x/a.md", "/w")).toBe("C:/x/a.md");
    expect(workspacePath("mailto:x@y.test", "/w")).toBeNull();
    expect(workspacePath("//host/x.md", "/w")).toBeNull();
  });
  it("open as workspace paths do", () => {
    const view = vi.fn();
    const e = env({ media, view });
    expect(
      render(<MediaList media={[{ kind: "path", path: "/tmp/a.png" }]} />, e),
    ).toContain(`src="/api/thumb?path=%2Ftmp%2Fa.png"`);
    // The conversation shows the thumbnail; the viewer, the original.
    openWorkspacePath(e, "/tmp/a.png");
    expect(view).toHaveBeenCalledWith(
      [
        expect.objectContaining({
          src: "/api/media?path=%2Ftmp%2Fa.png",
          thumb: "/api/thumb?path=%2Ftmp%2Fa.png",
        }),
      ],
      0,
    );
    // Videos have no thumbnail.
    expect(pathItem(e, "clip.mp4")?.thumb).toBeUndefined();
    expect(render(<UrlLink href="/tmp/a.png">shot</UrlLink>, e)).toContain(
      `href="#/tmp/a.png"`,
    );
    expect(render(<UrlLink href="/tmp/a.txt">notes</UrlLink>, e)).toContain(
      'title="Preview /tmp/a.txt"',
    );
    expect(render(<PathCode path="~/notes/todo.md" />, e)).toContain(
      'title="Preview ~/notes/todo.md"',
    );
    expect(render(<PathChip path="/etc/hosts" />, e)).toContain(
      "Show /etc/hosts in Files",
    );
  });
  it("says why the server did not give it", () => {
    expect(refusalOf(404)).toBe("not found");
    expect(refusalOf(415)).toBe("not an image");
    expect(refusalOf(500)).toBe("");
    expect(refusalHint(404)).toMatch(/not there/);
  });
});

describe("Markdown links to files with non-ASCII names", () => {
  const media = (p: string, _b?: string, _s?: string, thumb?: boolean) =>
    `/api/${thumb ? "thumb" : "media"}?path=${encodeURIComponent(p)}`;
  it("open the file by its name, not the renderer's escapes", () => {
    const e = env({ media });
    const md = (text: string) => render(<Markdown text={text} />, e);
    expect(md("[分镜脚本](xiaoxiao-renjian/out/art/分镜脚本.md)")).toContain(
      'href="#xiaoxiao-renjian/out/art/分镜脚本.md"',
    );
    expect(md("[s](out/分镜.md#L3)")).toContain(
      'title="Preview out/分镜.md at line 3"',
    );
    expect(md("![shot](shots/截图.png)")).toContain(
      `src="/api/thumb?path=${encodeURIComponent("shots/截图.png")}"`,
    );
    expect(md("[n](<my notes.md>)")).toContain('href="#my notes.md"');
  });
  it("decode only what decodes, and leave addresses alone", () => {
    expect(markdownPath("a/%E5%88%86%E9%95%9C.md")).toBe("a/分镜.md");
    expect(markdownPath("my%20notes.md")).toBe("my notes.md");
    expect(markdownPath("bad%E5.md")).toBe("bad%E5.md");
    expect(markdownPath("https://x.test/a%20b")).toBe("https://x.test/a%20b");
    expect(markdownPath("file:///tmp/a%20b")).toBe("file:///tmp/a%20b");
  });
});
