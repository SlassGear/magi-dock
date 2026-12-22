import { describe, expect, it } from "vitest";
import { renderToStaticMarkup } from "react-dom/server";
import type { Page } from "./model";
import { PageGroup } from "./WikiView";

const pages = (n: number) =>
  Array.from({ length: n }, (_, i) => ({
    path: `p${i}.md`,
    title: `Page ${i}`,
    backlinks: [] as string[],
  })) as Page[];
const render = (n: number, path = "") =>
  renderToStaticMarkup(
    <PageGroup
      name="Topics"
      color="red"
      pages={pages(n)}
      path={path}
      onOpen={() => {}}
    />,
  );
const listed = (html: string) =>
  [...html.matchAll(/title="p(\d+)\.md"/g)].map((m) => Number(m[1]));

describe("a group of the wiki's page list", () => {
  it("shows its first five pages and offers the rest", () => {
    const html = render(12);
    expect(listed(html)).toEqual([0, 1, 2, 3, 4]);
    expect(html).toContain("Show 7 more");
  });
  it("keeps the open page listed past them", () => {
    expect(listed(render(12, "p9.md"))).toEqual([0, 1, 2, 3, 4, 9]);
  });
  it("has nothing to fold when short", () => {
    expect(render(5)).not.toContain("show-more");
  });
});
