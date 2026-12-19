import type { AskState } from "./questions";

// Where in the timeline the thing a session waits for is (its attention,
// internal/workbench/attention.go), so the page can take the reader there.
// Approvals and pending question requests wait in the cards under the
// timeline, always in sight; what can scroll away is a Codex async question
// (asked in passing while the turn goes on) and a plan to decide on.

type LocateBlock = {
  key: string;
  kind: string;
  parent?: string;
  questions?: unknown[];
};

export function attentionSource(
  blocks: LocateBlock[],
  asks: Map<string, AskState>,
  planKey: string | undefined,
  attention: string | undefined,
): string | undefined {
  if (attention === "plan") return planKey;
  if (attention !== "question") return undefined;
  let open: string | undefined;
  let left: string | undefined;
  for (const b of blocks) {
    if (b.kind === "user") {
      // A message answers or sets aside what was asked before it.
      left = undefined;
      continue;
    }
    if (b.kind !== "assistant" || !b.questions?.length) continue;
    const status = asks.get(b.key)?.status;
    if (status === "open") open = b.key;
    // Asked in a turn that ended (a goal went on without the user): Codex
    // still counts it as waiting until the user writes.
    else if (status === "unanswered") left = b.key;
  }
  return open ?? left;
}

// The timeline row a block shows in: its own, or the one of the block it is
// nested under.
export function rowOf(
  key: string,
  blocks: Map<string, LocateBlock>,
  rows: { key: string }[],
): number {
  const seen = new Set<string>();
  let k: string | undefined = key;
  while (k && !seen.has(k)) {
    seen.add(k);
    const i = rows.findIndex((r) => r.key === k);
    if (i >= 0) return i;
    k = blocks.get(k)?.parent;
  }
  return -1;
}
