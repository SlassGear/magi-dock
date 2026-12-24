import { renderToStaticMarkup } from "react-dom/server";
import { describe, expect, it } from "vitest";
import { UsageDetails } from "./AgentControls";
import { applyEvents, emptyState } from "./transcript/reducer";

type Props = Parameters<typeof UsageDetails>[0];
const html = (
  compact: boolean,
  status: string,
  chosen?: string,
  running?: string,
) =>
  renderToStaticMarkup(
    <UsageDetails
      session={
        { id: "s", agent: "claude", status, cwd: "/w" } as Props["session"]
      }
      ctl={
        {
          meta: { compact },
          options: { compact: chosen },
          data: {
            effective: { compact: running },
            context: { used: 1, window: 1e6, autoCompactThreshold: 967000 },
          },
          summaries: [],
          error: "",
        } as unknown as Props["ctl"]
      }
    />,
  );

describe("Claude's auto-compact window", () => {
  it("can be chosen where the threshold was", () => {
    const now = html(true, "idle");
    expect(now).toContain("Auto-compact window");
    expect(now).toContain("Compacts at 967K.");
    expect(html(false, "idle")).toContain("Auto-compact threshold: 967K");
    expect(html(false, "idle")).not.toContain("<select");
  });
  it("says when a choice waits for the engine", () => {
    expect(html(true, "idle", "200000")).toContain("next wakes");
    expect(html(true, "idle", "200000", "200000")).not.toContain("next wakes");
    expect(html(true, "sleeping", "200000")).not.toContain("next wakes");
  });
});

describe("a session of another account", () => {
  it("is one line, which goes on once the user says so", () => {
    const event = (seq: number, refused: boolean) => ({
      seq,
      session: "s",
      kind: "account",
      data: { refused },
      time: "",
    });
    const ctx = { agent: "claude" as const, history: false };
    const s = applyEvents(emptyState(), [event(1, true), event(2, true)], ctx);
    expect(s.keys).toEqual(["account"]);
    expect(s.blocks.get("account")).toMatchObject({
      kind: "error",
      accountRefused: true,
    });
    const on = applyEvents(s, [event(3, false)], ctx).blocks.get("account");
    expect(on?.kind).toBe("notice");
    expect(on?.accountRefused).toBeUndefined();
  });
});
