import { describe, expect, it } from "vitest";
import {
  backlinkLine,
  buildModel,
  headings,
  linksIn,
  neighbourhood,
  resolveLink,
  search,
  slug,
  titleOf,
  type Wiki,
} from "./model";

const page = (path: string, text: string) => ({
  path,
  size: text.length,
  mtime: 1,
  text,
});

const wiki: Wiki = {
  root: "/home/u/assistants/shared/wiki",
  pages: [
    page(
      "index.md",
      "# Index\n\n## Topics\n\n- [Games](games.md)\n- [Art](games/art%20notes.md)\n\n## Work\n\n- [Pull requests](work/prs.md)\n- [Games again](games.md)\n",
    ),
    page(
      "games.md",
      "# Games\n\nSee [art](games/art%20notes.md#palette) and [[prs]].\n\n```\n[not a link](index.md)\n```\n\n`[nor this](index.md)`\n\n![shot](assets/a.png)\n\nOut: [mail](../../mail/AGENTS.md), [web](https://example.com).\n",
    ),
    page(
      "games/art notes.md",
      "# *Art* notes\n\n## Palette\n\nBack to [games](../games.md).\n",
    ),
    page(
      "work/prs.md",
      "No title here, see [index](/home/u/assistants/shared/wiki/index.md).\n",
    ),
    page("loose.md", "# Loose\n"),
  ],
};

describe("links", () => {
  const has = (p: string) => wiki.pages.some((x) => x.path === p);
  const root = wiki.root;
  it("resolves links relative to the page", () => {
    expect(resolveLink("games/art notes.md", "../games.md", root, has)).toEqual(
      {
        kind: "page",
        path: "games.md",
        anchor: undefined,
      },
    );
    expect(
      resolveLink("games.md", "games/art%20notes.md#palette", root, has),
    ).toEqual({
      kind: "page",
      path: "games/art notes.md",
      anchor: "palette",
    });
    expect(resolveLink("games.md", "#top", root, has)).toEqual({
      kind: "page",
      path: "games.md",
      anchor: "top",
    });
  });
  it("tells files, web addresses and paths outside the wiki apart", () => {
    expect(resolveLink("games.md", "assets/a.png", root, has)).toEqual({
      kind: "file",
      path: "assets/a.png",
      anchor: undefined,
    });
    expect(resolveLink("games.md", "https://example.com", root, has).kind).toBe(
      "web",
    );
    expect(resolveLink("games.md", "../../mail/AGENTS.md", root, has)).toEqual({
      kind: "outside",
      path: "/home/u/assistants/mail/AGENTS.md",
    });
    expect(resolveLink("x.md", "/etc/passwd", root, has).kind).toBe("outside");
    expect(resolveLink("x.md", root + "/index.md", root, has).kind).toBe(
      "page",
    );
    expect(
      resolveLink("x.md", "file://" + root + "/loose.md", root, has),
    ).toMatchObject({
      kind: "page",
      path: "loose.md",
    });
  });
  it("leaves code and images out", () => {
    const { hrefs, names } = linksIn(wiki.pages[1].text);
    expect(hrefs).toEqual([
      "games/art%20notes.md#palette",
      "../../mail/AGENTS.md",
      "https://example.com",
    ]);
    expect(names).toEqual(["prs"]);
  });
});

describe("model", () => {
  const m = buildModel(wiki);
  it("titles pages by their first heading, else their name", () => {
    expect(m.byPath.get("games/art notes.md")!.title).toBe("Art notes");
    expect(titleOf("work/prs.md", wiki.pages[3].text)).toBe("prs");
  });
  it("links pages both ways, once each", () => {
    expect(m.byPath.get("games.md")!.links).toEqual([
      "games/art notes.md",
      "work/prs.md",
    ]);
    expect(m.byPath.get("games.md")!.backlinks.sort()).toEqual([
      "games/art notes.md",
      "index.md",
    ]);
    expect(m.byPath.get("index.md")!.backlinks).toEqual(["work/prs.md"]);
    expect(m.byPath.get("loose.md")!.backlinks).toEqual([]);
  });
  it("groups pages as index.md does, the rest by folder", () => {
    expect(m.groups).toEqual(["Index", "Topics", "Work", "Other"]);
    expect(m.byPath.get("games.md")!.group).toBe("Topics");
    expect(m.byPath.get("work/prs.md")!.group).toBe("Work");
    expect(m.byPath.get("loose.md")!.group).toBe("Other");
  });
  it("searches titles before text", () => {
    const hits = search(m, "games");
    expect(hits[0]).toMatchObject({ path: "games.md", title: "Games" });
    expect(hits.map((h) => h.path)).toContain("index.md");
    expect(search(m, "PALETTE")[0].snippet?.[1]).toBe("Palette");
    expect(search(m, "  ")).toEqual([]);
  });
  it("quotes the line that links", () => {
    expect(backlinkLine(m, "games/art notes.md", "games.md")).toBe(
      "Back to games.",
    );
  });
  it("keeps the index out of a page's neighbourhood", () => {
    expect([...neighbourhood(m, "games.md")].sort()).toEqual([
      "games.md",
      "games/art notes.md",
      "work/prs.md",
    ]);
  });
});

describe("headings", () => {
  it("lists headings outside code with GitHub's anchors", () => {
    expect(
      headings("# A\n```\n# no\n```\n## Two words, [link](x.md)\n"),
    ).toEqual([
      { level: 1, text: "A", slug: "a" },
      { level: 2, text: "Two words, link", slug: "two-words-link" },
    ]);
    expect(slug("中文 标题！")).toBe("中文-标题");
  });
});
