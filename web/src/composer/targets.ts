// "%" in the composer (docs/architecture.md#agent-messages): send the message to another session or an
// assistant ("%moss …"), or have the current agent ask it and carry on with
// its answer ("%%moss …"). "%" only counts at the start of a word, so "60%"
// and "%20" in a link stay text; a full-width "％" counts too (Chinese
// input).

export type Target = {
  // What follows "%": an assistant's folder, or a session id's first 8.
  token: string;
  kind: "assistant" | "session";
  name: string;
  detail?: string;
  status?: string;
  // The assistant's folder, or the session's full id.
  id: string;
  // Other words that name it ("moss" for main).
  aliases?: string[];
};

// A session's short name after "%": the first 8 of its own id (after the
// agent's "claude:" or "codex:").
export const sessionToken = (id: string) =>
  (id.includes(":") ? id.slice(id.indexOf(":") + 1) : id).slice(0, 8);

// "%" starts a name after the start, a space, a Chinese character or
// punctuation, or an opening bracket or quote; not after a letter, a digit
// or a link's "/" ("60%", "a%b", "/%20" stay text). A name is what tokens
// are made of: letters, digits, "_", ".", ":" and "-"; anything else (a
// comma, Chinese text) ends it.
const LEAD = "(^|[\\s\\u3000-\\u303f\\u3400-\\u9fff\\uff00-\\uffef(（\"“「'])";
const NAME = "[\\w.:-]";

export type TargetTrigger = {
  kind: "%";
  delegate: boolean;
  query: string;
  start: number;
  end: number;
};

export function targetTrigger(
  text: string,
  caret: number,
): TargetTrigger | null {
  const before = text.slice(0, caret);
  const m = new RegExp(`${LEAD}([%％]{1,2})(${NAME}*)$`).exec(before);
  if (!m) return null;
  const word = new RegExp(`^${NAME}*`).exec(text.slice(caret))![0];
  return {
    kind: "%",
    delegate: m[2].length === 2,
    query: m[3],
    start: caret - m[3].length - m[2].length,
    end: caret + word.length,
  };
}

function rank(query: string, t: Target) {
  const q = query.toLowerCase();
  if (!q) return 2;
  const words = [t.token, ...(t.aliases ?? [])].map((w) => w.toLowerCase());
  const name = t.name.toLowerCase();
  if (words.includes(q) || name === q) return 0;
  if (words.some((w) => w.startsWith(q)) || name.startsWith(q)) return 1;
  if (t.kind === "session" && t.id.toLowerCase().startsWith(q)) return 1;
  if (name.includes(q) || (t.detail ?? "").toLowerCase().includes(q)) return 3;
  return -1;
}

// The targets that match what is typed: best first, assistants before
// sessions at the same rank, then in the given order (most recent first).
export function targetItems(query: string, targets: Target[], limit = 60) {
  return targets
    .map(
      (t, i) => [rank(query, t), t.kind === "assistant" ? 0 : 1, i, t] as const,
    )
    .filter((x) => x[0] >= 0)
    .sort((a, b) => a[0] - b[0] || a[1] - b[1] || a[2] - b[2])
    .slice(0, limit)
    .map((x) => x[3]);
}

export function completeTarget(text: string, t: TargetTrigger, token: string) {
  const insert = (t.delegate ? "%%" : "%") + token + " ";
  const after = text.slice(t.end).replace(/^ /, "");
  return {
    text: text.slice(0, t.start) + insert + after,
    caret: t.start + insert.length,
  };
}

function resolve(word: string, targets: Target[]) {
  const w = word.toLowerCase();
  return targets.find(
    (t) =>
      t.token.toLowerCase() === w ||
      (t.aliases ?? []).some((a) => a.toLowerCase() === w) ||
      (t.kind === "session" &&
        w.length >= 6 &&
        (t.id.toLowerCase().startsWith(w) ||
          t.id
            .toLowerCase()
            .slice(t.id.indexOf(":") + 1)
            .startsWith(w))),
  );
}

export type Mention = {
  target: Target;
  delegate: boolean;
  start: number;
  end: number;
};

// The targets named in the text; a "%word" that names none stays text.
export function mentions(text: string, targets: Target[]): Mention[] {
  const out: Mention[] = [];
  for (const m of text.matchAll(
    new RegExp(`${LEAD}([%％]{1,2})(${NAME}+)`, "g"),
  )) {
    // A name ends before a full stop or colon that ends the sentence.
    const name = m[3].replace(/[.:-]+$/, "");
    const target = resolve(name, targets);
    if (!target) continue;
    const start = m.index! + m[1].length;
    out.push({
      target,
      delegate: m[2].length === 2,
      start,
      end: start + m[2].length + name.length,
    });
  }
  return out;
}

export type TargetRoute =
  | { kind: "none" }
  | { kind: "direct"; targets: Target[]; text: string }
  | { kind: "delegate"; targets: Target[]; text: string }
  | { kind: "error"; message: string };

const unique = (list: Target[]) =>
  list.filter((t, i) => list.findIndex((u) => u.id === t.id) === i);

// What sending the text does. "%x": the text, without the names, goes to
// each x, saying where the user wrote it. "%%x": it goes to this session
// with the name in place and a note for the agent to ask x.
export function routeTargets(
  text: string,
  targets: Target[],
  from: string,
): TargetRoute {
  const found = mentions(text, targets);
  if (!found.length) return { kind: "none" };
  const delegate = found.some((m) => m.delegate);
  if (delegate && found.some((m) => !m.delegate))
    return {
      kind: "error",
      message:
        "Use either %name (send it there) or %%name (ask through this session), not both.",
    };
  let out = "";
  let at = 0;
  for (const m of found) {
    out += text.slice(at, m.start) + (delegate ? m.target.name : "");
    at = m.end;
    // Sent elsewhere, a name goes with one space after it; nothing else
    // of the text changes (indentation, code).
    if (!delegate && text[at] === " ") at++;
  }
  out += text.slice(at);
  const list = unique(found.map((m) => m.target));
  if (delegate) {
    const notes = list.map(
      (t) =>
        `(Workbench: ask ${t.name} with agent-workbench ask ${t.kind === "assistant" ? t.id : t.token} "…"; its answer comes back to you here.)`,
    );
    return {
      kind: "delegate",
      targets: list,
      text: out.trim() + "\n\n" + notes.join("\n"),
    };
  }
  const body = out.trim();
  if (!body)
    return { kind: "error", message: "Write the message after the name." };
  const quoted = from.replace(/["\n\]]/g, " ").trim();
  return {
    kind: "direct",
    targets: list,
    text: `[From the user, sent from "${quoted}"]\n\n` + body,
  };
}
