import type { Block } from "./model";

// The replies a session can be forked from: the last of each turn that has
// ended, by its block's key. A message steered into a turn does not end it.
// Claude reads no further back than its last compaction.
export function forkPoints(blocks: Block[], running: boolean): Set<string> {
  const out = new Set<string>();
  let ended = !running;
  for (let i = blocks.length - 1; i >= 0; i--) {
    const b = blocks[i];
    if (b.parent) continue;
    if (b.key.startsWith("compact:")) break;
    if ((b.kind === "user" && !b.steered) || b.kind === "turn") ended = true;
    if (b.kind !== "assistant" || !ended || b.streaming || b.cutOff) continue;
    // One whose place is not known hides those before it in its turn too:
    // a fork there would leave out what was said last.
    if (b.cut && b.text) out.add(b.key);
    ended = false;
  }
  return out;
}
