import { describe, expect, it } from "vitest";
import { applyEvents, emptyState, reconcile, settled } from "./reducer";
import type { WorkbenchEvent } from "./model";

const ev = (
  seq: number,
  kind: string,
  data: Record<string, unknown>,
): WorkbenchEvent =>
  ({ seq, session: "dsh:s1", kind, data, time: "" }) as WorkbenchEvent;

describe("DSH live transcript without native replay", () => {
  it("keeps the user echo and reply when the history source has no records", () => {
    const events: WorkbenchEvent[] = [
      ev(1, "status", { status: "running" }),
      ev(2, "user", { text: "hello" }),
      ev(3, "delta", { channel: "text", text: "world" }),
      ev(4, "status", { status: "idle" }),
    ];
    let live = applyEvents(emptyState(), events, {
      agent: "dsh",
      history: false,
    });
    live = settled(live);
    const noNativeHistory = applyEvents(emptyState(), [], {
      agent: "dsh",
      history: true,
    });
    const merged = reconcile(live, noNativeHistory);
    expect(merged).not.toBeNull();
    expect(merged!.keys.map((k) => merged!.blocks.get(k)!.text)).toEqual([
      "hello",
      "world",
    ]);
  });
});
