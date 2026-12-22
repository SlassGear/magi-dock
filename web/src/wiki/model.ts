// The wiki browser's model (docs/architecture.md#wiki-browser): the server
// sends the wiki's pages as they are, and the page works out titles, links,
// backlinks, groups and search here. Built once per answer and dropped with
// the view.

export type WikiPage = {
  path: string;
  size: number;
  mtime: number;
  text: string;
};
export type Wiki = { root: string; pages: WikiPage[]; truncated?: boolean };

export type Page = WikiPage & {
  title: string;
  dir: string;
  // Other pages it links to, and those linking to it, by path.
  links: string[];
  backlinks: string[];
  group: string;
};

export type Model = {
  root: string;
  pages: Page[];
  byPath: Map<string, Page>;
  // In the order index.md lists them, then folders.
  groups: string[];
  truncated: boolean;
};

export const INDEX = "index.md";
const OTHER = "Other";

const dirOf = (p: string) =>
  p.includes("/") ? p.slice(0, p.lastIndexOf("/")) : "";

// "a/./b/../c" → "a/c"; null when it climbs out of the wiki.
export function normalize(path: string): string | null {
  const out: string[] = [];
  for (const s of path.split("/")) {
    if (s === "..") {
      if (!out.length) return null;
      out.pop();
    } else if (s && s !== ".") out.push(s);
  }
  return out.join("/");
}

export type Target =
  | { kind: "page"; path: string; anchor?: string }
  | { kind: "web"; href: string }
  // A file in the wiki that is not a page (an image), or a missing page.
  | { kind: "file"; path: string; anchor?: string }
  // Outside the wiki: an assistant's folder, a project. The absolute path
  // when the root is known.
  | { kind: "outside"; path: string };

function decode(s: string) {
  try {
    return decodeURIComponent(s);
  } catch {
    return s;
  }
}

// Where a link written in page `from` leads. Links are relative to the
// page's folder, as Moss writes them; an absolute path under the root and a
// file:// URL count too.
export function resolveLink(
  from: string,
  href: string,
  root: string,
  has: (path: string) => boolean,
): Target {
  let h = href.trim();
  if (/^file:\/\//i.test(h)) h = decode(h.replace(/^file:\/\//i, ""));
  else if (/^[a-z][\w+.-]*:/i.test(h) || h.startsWith("//"))
    return { kind: "web", href };
  const hash = h.indexOf("#");
  const anchor = hash >= 0 ? decode(h.slice(hash + 1)) || undefined : undefined;
  let p = decode(hash >= 0 ? h.slice(0, hash) : h);
  if (!p) return { kind: "page", path: from, anchor };
  const top = root.replace(/\/$/, "");
  let rel: string | null;
  if (p.startsWith("/") || p.startsWith("~")) {
    if (!top || !p.startsWith(top + "/")) return { kind: "outside", path: p };
    rel = normalize(p.slice(top.length + 1));
  } else {
    const d = dirOf(from);
    rel = normalize((d ? d + "/" : "") + p);
    if (rel === null) {
      const abs = top ? absolute(top + "/" + (d ? d + "/" : "") + p) : p;
      return { kind: "outside", path: abs };
    }
  }
  if (rel === null) return { kind: "outside", path: p };
  if (has(rel)) return { kind: "page", path: rel, anchor };
  // A folder link may mean its index.
  const index = (rel ? rel + "/" : "") + INDEX;
  if (has(index) && !/\.[a-z0-9]+$/i.test(rel))
    return { kind: "page", path: index, anchor };
  return { kind: "file", path: rel, anchor };
}

// An absolute path with "." and ".." taken out.
function absolute(p: string): string {
  const out: string[] = [];
  for (const s of p.split("/")) {
    if (s === "..") out.pop();
    else if (s && s !== ".") out.push(s);
  }
  return "/" + out.join("/");
}

// Lines outside fenced code blocks.
function* prose(text: string): Generator<string> {
  let fence = "";
  for (const line of text.split("\n")) {
    const m = /^\s{0,3}(`{3,}|~{3,})/.exec(line);
    if (m) {
      if (!fence) fence = m[1][0];
      else if (m[1][0] === fence) fence = "";
      continue;
    }
    if (!fence) yield line;
  }
}

const LINK = /(!?)\[(?:[^\]\\]|\\.)*\]\(\s*<?([^)\s>]+)>?(?:\s+["'(][^)]*)?\)/g;
const WIKILINK = /\[\[([^\]|#]+)(?:#[^\]|]*)?(?:\|[^\]]*)?\]\]/g;
const stripCode = (line: string) => line.replace(/`[^`]*`/g, "");

// The hrefs of a page's Markdown links (not images), and its [[name]] links.
export function linksIn(text: string): { hrefs: string[]; names: string[] } {
  const hrefs: string[] = [];
  const names: string[] = [];
  for (const raw of prose(text)) {
    const line = stripCode(raw);
    for (const m of line.matchAll(LINK)) if (!m[1]) hrefs.push(m[2]);
    for (const m of line.matchAll(WIKILINK)) names.push(m[1].trim());
  }
  return { hrefs, names };
}

export function titleOf(path: string, text: string): string {
  for (const line of prose(text)) {
    const m = /^#\s+(.+?)\s*#*\s*$/.exec(line);
    if (m) return m[1].replace(/[`*_]/g, "");
  }
  const name = path.split("/").pop() ?? path;
  return name.replace(/\.md$/i, "");
}

export type Heading = { level: number; text: string; slug: string };

// A heading's anchor as GitHub makes it: lower case, spaces to hyphens,
// punctuation dropped (letters of any script kept).
export function slug(text: string): string {
  return text
    .trim()
    .toLowerCase()
    .replace(/[^\p{L}\p{N}\s_-]/gu, "")
    .replace(/\s/g, "-");
}

export function headings(text: string): Heading[] {
  const out: Heading[] = [];
  for (const line of prose(text)) {
    const m = /^(#{1,6})\s+(.+?)\s*#*\s*$/.exec(line);
    if (!m) continue;
    const t = m[2]
      .replace(/[`*_]/g, "")
      .replace(/\[([^\]]*)\]\([^)]*\)/g, "$1");
    out.push({ level: m[1].length, text: t, slug: slug(t) });
  }
  return out;
}

export function buildModel(wiki: Wiki): Model {
  const has = new Set(wiki.pages.map((p) => p.path));
  const stems = new Map<string, string>();
  for (const p of wiki.pages) {
    const stem = (p.path.split("/").pop() ?? "")
      .replace(/\.md$/i, "")
      .toLowerCase();
    if (!stems.has(stem)) stems.set(stem, p.path);
  }
  const pages: Page[] = wiki.pages.map((p) => ({
    ...p,
    title: titleOf(p.path, p.text),
    dir: dirOf(p.path),
    links: [],
    backlinks: [],
    group: "",
  }));
  const byPath = new Map(pages.map((p) => [p.path, p]));
  for (const p of pages) {
    const { hrefs, names } = linksIn(p.text);
    const out = new Set<string>();
    for (const h of hrefs) {
      const t = resolveLink(p.path, h, wiki.root, (x) => has.has(x));
      if (t.kind === "page" && t.path !== p.path) out.add(t.path);
    }
    for (const n of names) {
      const t = stems.get(n.toLowerCase().replace(/\.md$/i, ""));
      if (t && t !== p.path) out.add(t);
    }
    p.links = [...out].sort();
  }
  for (const p of pages)
    for (const t of p.links) byPath.get(t)!.backlinks.push(p.path);

  // Groups: the heading in index.md above the line that first lists a page.
  const groups: string[] = [];
  const index = byPath.get(INDEX);
  if (index) {
    let head = "";
    for (const raw of prose(index.text)) {
      const h = /^#{2,3}\s+(.+?)\s*#*\s*$/.exec(raw);
      if (h) {
        head = h[1].replace(/[`*_]/g, "");
        continue;
      }
      if (!head) continue;
      for (const m of stripCode(raw).matchAll(LINK)) {
        if (m[1]) continue;
        const t = resolveLink(INDEX, m[2], wiki.root, (x) => has.has(x));
        const page = t.kind === "page" ? byPath.get(t.path) : undefined;
        if (page && !page.group && page !== index) {
          page.group = head;
          if (!groups.includes(head)) groups.push(head);
        }
      }
    }
  }
  const rest: string[] = [];
  for (const p of pages) {
    if (p.group) continue;
    p.group = p.path === INDEX ? "Index" : p.dir || OTHER;
    if (!groups.includes(p.group) && !rest.includes(p.group))
      rest.push(p.group);
  }
  // The index first, then index.md's groups, then folders, Other last.
  rest.sort((a, b) =>
    a === "Index"
      ? -1
      : b === "Index"
        ? 1
        : a === OTHER
          ? 1
          : b === OTHER
            ? -1
            : a.localeCompare(b),
  );
  const all =
    rest[0] === "Index"
      ? ["Index", ...groups, ...rest.slice(1)]
      : [...groups, ...rest];
  return {
    root: wiki.root,
    pages,
    byPath,
    groups: all,
    truncated: !!wiki.truncated,
  };
}

export type Hit = {
  path: string;
  title: string;
  snippet?: [string, string, string];
};

// Pages whose title or text has the term (case ignored): title matches
// first, then by how early the text has it.
export function search(model: Model, term: string, limit = 50): Hit[] {
  const q = term.trim().toLowerCase();
  if (!q) return [];
  const hits: (Hit & { rank: number })[] = [];
  for (const p of model.pages) {
    const inTitle = p.title.toLowerCase().includes(q);
    const at = p.text.toLowerCase().indexOf(q);
    if (!inTitle && at < 0) continue;
    const hit: Hit & { rank: number } = {
      path: p.path,
      title: p.title,
      rank: inTitle ? 0 : 1,
    };
    if (at >= 0) {
      const start = Math.max(0, at - 30);
      const flat = (s: string) => s.replace(/\s+/g, " ");
      hit.snippet = [
        (start ? "…" : "") + flat(p.text.slice(start, at)),
        p.text.slice(at, at + q.length),
        flat(p.text.slice(at + q.length, at + q.length + 60)) + "…",
      ];
    }
    hits.push(hit);
  }
  hits.sort((a, b) => a.rank - b.rank || a.title.localeCompare(b.title));
  return hits.slice(0, limit).map(({ rank: _, ...h }) => h);
}

// The line of `from` that links to `to`, as plain text, for the backlinks
// list.
export function backlinkLine(model: Model, from: string, to: string): string {
  const page = model.byPath.get(from);
  if (!page) return "";
  const has = (x: string) => model.byPath.has(x);
  for (const raw of prose(page.text)) {
    const line = stripCode(raw);
    for (const m of line.matchAll(LINK)) {
      const t = resolveLink(from, m[2], model.root, has);
      if (!m[1] && t.kind === "page" && t.path === to)
        return raw
          .replace(/!?\[([^\]]*)\]\([^)]*\)/g, "$1")
          .replace(/^\s*(?:[-*+]|\d+\.|>|#+)\s*/, "")
          .replace(/[`*_]/g, "")
          .trim()
          .slice(0, 160);
    }
  }
  return "";
}

// A page and its neighbours, for the local graph. The index links to every
// page, so it stays out unless it is the page.
export function neighbourhood(model: Model, path: string): Set<string> {
  const page = model.byPath.get(path);
  const ids = new Set<string>(
    page ? [path, ...page.links, ...page.backlinks] : [],
  );
  if (path !== INDEX) ids.delete(INDEX);
  return ids;
}
