// What files changed, as one card with their diff: what a turn did, or what
// is not committed yet (/diff).
import { list, record, text, type Block } from "./model";

function names(files: string[], total = files.length) {
  const shown = files.slice(0, 3);
  const rest = total - shown.length;
  return shown.join(", ") + (rest > 0 ? ` and ${rest} more` : "");
}

export function changesBlock(
  key: string,
  diff: string,
  files: string[],
  more: { asked?: boolean; total?: number; note?: string } = {},
): Block {
  return {
    key,
    kind: "tool",
    local: true,
    tool: {
      name: "Changes",
      nativeType: more.asked ? "gitDiff" : "turnDiff",
      input: { files: names(files, more.total) },
      status: "ok",
      diff,
      note: more.note,
    },
  };
}

// The workbench's own "changes" event (git_diff.go).
export function changesEvent(v: unknown, seq: number): Block {
  const data = record(v);
  const files = list(data.files).map(text);
  const omitted = list(data.omitted).map(text);
  const more = typeof data.more === "number" ? data.more : 0;
  const left = omitted.length + more;
  return changesBlock(
    "changes:" + (text(data.id) || seq),
    text(data.diff),
    files,
    {
      asked: data.asked === true,
      total: files.length + more,
      note: left ? `Not shown here: ${names(omitted, left)}` : undefined,
    },
  );
}
