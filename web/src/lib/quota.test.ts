import { describe, expect, it } from "vitest";
import {
  dshBalance,
  quotaSummary,
  resetTime,
  QUOTA_EVERY,
  quotaDue,
} from "./quota";
const now = Date.parse("2026-11-14T00:00:00Z");
const reset = (now + 1570 * 60000) / 1000;
const window = (minutes: number, used = 18) => ({
  windowDurationMins: minutes,
  usedPercent: used,
  resetsAt: reset,
});
const claude = (
  percent: unknown,
  resets_at: unknown = new Date(reset * 1000).toISOString(),
) => ({
  rate_limits: {
    limits: [
      { kind: "session", percent, resets_at },
      { kind: "weekly_all", percent: 84, resets_at },
    ],
  },
});

describe("quota summaries", () => {
  it("shows Codex 5h and weekly account windows, excluding model-specific pools", () => {
    const result = quotaSummary(
      "codex",
      {
        rateLimitsByLimitId: {
          model: { primary: window(300, 99) },
          codex: { primary: window(300), secondary: window(10080, 84) },
        },
      },
      now,
    );
    expect(result.map(({ label, left }) => ({ label, left }))).toEqual([
      { label: "5h", left: 82 },
      { label: "Weekly", left: 16 },
    ]);
    expect(result.every((q) => q.reset?.endsWith("(in 1d 2h 10m)"))).toBe(true);
  });
  it("supports the legacy Codex response and weekly-only accounts", () => {
    expect(
      quotaSummary(
        "codex",
        { rateLimits: { primary: window(10080) } },
        now,
      ).map((q) => q.label),
    ).toEqual(["Weekly"]);
  });
  it("recognizes Claude session and weekly_all, not model-scoped weekly limits", () => {
    const usage = claude(18);
    usage.rate_limits.limits.unshift({
      kind: "weekly_scoped",
      percent: 99,
      resets_at: new Date(reset * 1000).toISOString(),
    });
    expect(quotaSummary("claude", usage, now).map((q) => q.left)).toEqual([
      82, 16,
    ]);
  });
  it("reads Claude's reply that has only five_hour and seven_day", () => {
    const resets_at = new Date(reset * 1000).toISOString();
    const usage = {
      rate_limits: {
        five_hour: { resets_at, utilization: 2 },
        seven_day: { resets_at, utilization: 73 },
      },
    };
    expect(
      quotaSummary("claude", usage, now).map(({ label, left }) => ({
        label,
        left,
      })),
    ).toEqual([
      { label: "5h", left: 98 },
      { label: "Weekly", left: 27 },
    ]);
  });
  it("parses Antigravity usage groups with 5h and weekly buckets", () => {
    const resets = new Date(reset * 1000).toISOString();
    const usage = {
      groups: [
        {
          name: "Gemini Models",
          buckets: [
            {
              id: "gemini-5h",
              window: "5h",
              remaining_fraction: 0.92,
              reset_time: resets,
            },
            {
              id: "gemini-weekly",
              window: "weekly",
              remaining_fraction: 0.75,
              reset_time: resets,
            },
          ],
        },
        {
          name: "Claude and GPT models",
          buckets: [
            {
              id: "3p-5h",
              window: "5h",
              remaining_fraction: 1,
              reset_time: "1970-01-01T00:00:00Z",
            },
          ],
        },
      ],
    };
    const summary = quotaSummary("agy", usage, now);
    expect(summary.map(({ label, left }) => ({ label, left }))).toEqual([
      { label: "5h", left: 92 },
      { label: "Weekly", left: 75 },
    ]);
    expect(summary.every((q) => q.reset?.endsWith("(in 1d 2h 10m)"))).toBe(
      true,
    );
  });
  it("hides absent, invalid and expired windows", () => {
    expect(quotaSummary("codex", undefined, now)).toEqual([]);
    expect(quotaSummary("claude", {}, now)).toEqual([]);
    for (const percent of [undefined, null, NaN, Infinity, "10"])
      expect(
        quotaSummary("claude", claude(percent), now).map((q) => q.label),
      ).toEqual(["Weekly"]);
    for (const date of ["invalid", now / 1000, now / 1000 - 1])
      expect(quotaSummary("claude", claude(18, date), now)).toEqual([]);
  });
  it("keeps 100% and 0% remaining and bounds values", () => {
    for (const [used, left] of [
      [0, 100],
      [100, 0],
      [-5, 100],
      [110, 0],
    ])
      expect(quotaSummary("claude", claude(used), now)[0].left).toBe(left);
  });
  it("retains the account fallback when other pools are reported", () => {
    expect(
      quotaSummary(
        "codex",
        { rateLimitsByLimitId: {}, rateLimits: { primary: window(300) } },
        now,
      )[0].left,
    ).toBe(82);
  });
  it("does not invent reset times", () => {
    const q = quotaSummary("claude", claude(18, null), now)[0];
    expect(q.left).toBe(82);
    expect(q.reset).toBeUndefined();
    expect(resetTime("invalid", now)).toBeUndefined();
    expect(resetTime(reset, now)).toBe(
      resetTime(new Date(reset * 1000).toISOString(), now),
    );
    expect(resetTime(now / 1000 - 60, now)).toContain("(in 0h 0m)");
  });
});

describe("when quotas are read again", () => {
  it("every 5 minutes, and once a minute at most after the context moved", () => {
    expect(QUOTA_EVERY).toBe(300_000);
    const t = 1_000_000;
    // The context changed and the last read was a minute ago.
    expect(quotaDue(1000, 2000, t - 60_000, t)).toBe(true);
    // Changed again within the minute: wait for the next.
    expect(quotaDue(2000, 3000, t - 30_000, t)).toBe(false);
    // Unchanged, or the first figure seen for a session: nothing to do.
    expect(quotaDue(2000, 2000, 0, t)).toBe(false);
    expect(quotaDue(undefined, 2000, 0, t)).toBe(false);
    expect(quotaDue(2000, undefined, 0, t)).toBe(false);
  });
});

it("reads a DeepSeek account's balance", () => {
  expect(dshBalance(undefined)).toBe("");
  expect(dshBalance({ balance: [{ currency: "CNY", balance: "12.50" }] })).toBe(
    "CNY 12.50",
  );
  expect(
    dshBalance({
      balance: [{ currency: "CNY", balance: "12.50" }],
      bonus: [{ currency: "CNY", balance: "3.00" }],
    }),
  ).toBe("CNY 12.50, plus CNY 3.00 granted");
  // As a real account gives them.
  const none = { currency: "USD", balance: "0E-16" };
  expect(
    dshBalance({
      balance: [none, { currency: "CNY", balance: "7.1234567800000000" }],
      bonus: [{ currency: "USD", balance: "0" }],
    }),
  ).toBe("CNY 7.12");
  expect(dshBalance({ balance: [none] })).toBe("USD 0.00");
});
