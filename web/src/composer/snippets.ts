// Snippets (docs/architecture.md#snippets): short prompts kept in the wiki's snippets.md, listed
// by "/s " in the composer and edited with "/snippets". The server only reads
// and writes the file (GET/PUT /api/snippets); it is parsed here.
import { checkAccess } from "../lib/api";
import { Conflict } from "../preview/text";
import type { Item } from "./commands";
import { apiUrl } from "../lib/base";

export type Snippet = { name: string; description?: string; body: string };
export type SnippetsFile = {
  text: string;
  // "" while the file does not exist yet (text is then a template).
  stamp: string;
  exists: boolean;
  // Relative to the repository of assistants.
  path: string;
};

const FENCE = /^ {0,3}(`{3,}|~{3,})/;

// Each "## name" starts a snippet; a first "> " line under it describes it;
// the rest, blank lines around it trimmed, is inserted as it is. Text before
// the first "##" is the file's own; "##" inside a code block is text. The
// first of two snippets with one name wins; one with no text is left out.
export function parseSnippets(text: string): Snippet[] {
  const out: Snippet[] = [];
  const seen = new Set<string>();
  let cur: { name: string; lines: string[] } | null = null;
  let fence = "";
  const finish = () => {
    if (!cur || seen.has(cur.name)) return;
    const lines = cur.lines;
    while (lines.length && !lines[0].trim()) lines.shift();
    let description: string | undefined;
    if (lines.length && /^>\s?/.test(lines[0])) {
      description = lines.shift()!.replace(/^>\s?/, "").trim() || undefined;
    }
    while (lines.length && !lines[0].trim()) lines.shift();
    while (lines.length && !lines[lines.length - 1].trim()) lines.pop();
    const body = lines.join("\n");
    if (!body) return;
    seen.add(cur.name);
    out.push(
      description
        ? { name: cur.name, description, body }
        : { name: cur.name, body },
    );
  };
  for (const line of text.replace(/\r\n?/g, "\n").split("\n")) {
    const f = FENCE.exec(line);
    if (fence) {
      // Closed by a run of the same mark, as long, with nothing after it.
      const close = /^ {0,3}(`{3,}|~{3,})\s*$/.exec(line);
      if (close && close[1][0] === fence[0] && close[1].length >= fence.length)
        fence = "";
    } else if (f) {
      fence = f[1];
    } else {
      // A closing run of "#" counts only after a space ("## C#" is "C#").
      const h = /^##[ \t]+(.*?)(?:[ \t]+#+)?[ \t]*$/.exec(line);
      if (h && h[1]) {
        finish();
        cur = { name: h[1].trim(), lines: [] };
        continue;
      }
    }
    cur?.lines.push(line);
  }
  finish();
  return out;
}

export type SnippetTrigger = { query: string };

// "/s " and what follows, on the message's only line: the list is open.
export function snippetTrigger(
  text: string,
  caret: number,
): SnippetTrigger | null {
  if (text.slice(0, caret).includes("\n")) return null;
  const m = /^\/s[ \t]+([^\n]*)$/.exec(text);
  return m ? { query: m[1].trim() } : null;
}

// What sending the text does with snippets, whatever the command catalog
// says (it may not have loaded, and the new-session page has none): "/s" and
// "/s …" are never sent; "/snippets" opens the editor.
export function snippetRoute(
  text: string,
): { kind: "snippet"; query: string } | { kind: "edit" } | null {
  const t = text.trim();
  if (/^\/snippets(\s|$)/.test(t)) return { kind: "edit" };
  const m = /^\/s(?:\s+([\s\S]*))?$/.exec(t);
  return m ? { kind: "snippet", query: (m[1] ?? "").trim() } : null;
}

const firstLine = (s: string) => {
  const line = s.split("\n").find((l) => l.trim()) ?? "";
  return line.length > 120 ? line.slice(0, 119) + "…" : line;
};

// Matching snippets, best first: the name exactly, its start, anywhere in
// it, then in the description, then in the text; file order among equals.
export function snippetItems(
  snippets: Snippet[],
  query: string,
  limit = 60,
): Item[] {
  const q = query.trim().toLowerCase();
  const rank = (s: Snippet) => {
    if (!q) return 0;
    const n = s.name.toLowerCase();
    if (n === q) return 0;
    if (n.startsWith(q)) return 1;
    if (n.includes(q)) return 2;
    if (s.description?.toLowerCase().includes(q)) return 3;
    if (s.body.toLowerCase().includes(q)) return 4;
    return -1;
  };
  return (
    snippets
      .map((s, i) => [rank(s), i, s] as const)
      .filter(([r]) => r >= 0)
      .sort((a, b) => a[0] - b[0] || a[1] - b[1])
      // Typing narrows the list; all of it shows before that.
      .slice(0, q ? limit : undefined)
      .map(([, , s]) => ({
        name: s.name,
        description: s.description ?? firstLine(s.body),
        badge: "snippet" as const,
        insert: s.body,
      }))
  );
}

// The listed snippets, read each time the list opens (the file is small, and
// Moss or a pull may have changed it): none while there is no file.
export async function snippetList(): Promise<Snippet[]> {
  const f = await readSnippetsFile();
  return f.exists ? parseSnippets(f.text) : [];
}

// The file as it is now.
export async function readSnippetsFile(): Promise<SnippetsFile> {
  const r = await fetch(apiUrl("snippets"), { cache: "no-store" });
  checkAccess(r, "snippets");
  if (!r.ok) throw new Error((await r.text()).trim() || r.statusText);
  return r.json();
}

// Saves text as the whole file; its new stamp. stamp "" creates the file,
// none overwrites whatever is there now. The file changed since: Conflict.
export async function saveSnippetsFile(
  text: string,
  stamp?: string,
): Promise<string> {
  const now = stamp ?? (await readSnippetsFile()).stamp;
  const r = await fetch(
    apiUrl("snippets?stamp=" + encodeURIComponent(now || "new")),
    {
      method: "PUT",
      headers: { "Content-Type": "text/plain; charset=utf-8" },
      body: text,
    },
  );
  checkAccess(r, "snippets");
  if (r.status === 409) throw new Conflict();
  if (!r.ok) throw new Error((await r.text()).trim() || r.statusText);
  return (await r.json()).stamp;
}
