// CLI reset timestamps are Unix seconds (Codex) or ISO strings (Claude).
function resetMillis(value: unknown): number {
  return typeof value === "number"
    ? value * 1000
    : typeof value === "string"
      ? Date.parse(value)
      : NaN;
}

export function resetTime(
  value: unknown,
  now = Date.now(),
): string | undefined {
  const at = resetMillis(value);
  if (!Number.isFinite(at)) return undefined;
  const minutes = Math.max(0, Math.ceil((at - now) / 60000));
  const days = Math.floor(minutes / 1440);
  return `${new Date(at).toLocaleString()} (in ${days ? `${days}d ` : ""}${Math.floor((minutes % 1440) / 60)}h ${minutes % 60}m)`;
}

// What is left on a DeepSeek account ("CNY 12.30"), with what was given.
export function dshBalance(usage?: Record<string, any>): string {
  // The amounts come as DeepSeek keeps them: "0E-16", 16 decimals.
  const amount = (v: unknown) =>
    v != null && v !== "" && Number.isFinite(Number(v))
      ? Number(v).toFixed(2)
      : String(v);
  const all = (v: unknown): any[] => (Array.isArray(v) ? v : []);
  // An empty wallet says nothing beside one with money in it.
  const wallets = (v: unknown) => {
    const filled = all(v).filter((w) => Number(w?.balance) !== 0);
    return (filled.length ? filled : all(v).slice(0, 1)).map(
      (w) => `${w?.currency} ${amount(w?.balance)}`,
    );
  };
  const paid = wallets(usage?.balance);
  const bonus = wallets(
    all(usage?.bonus).filter((w) => Number(w?.balance) !== 0),
  );
  return [paid.join(" · "), bonus.length ? `${bonus.join(" · ")} granted` : ""]
    .filter(Boolean)
    .join(", plus ");
}

export type QuotaWindow = {
  kind: string;
  label: string;
  scope?: string;
  percent?: number;
  resetsAt?: string | number;
};

// One interpretation of the CLI data for Settings, details and the footer.
export function quotaWindows(
  agent: string,
  usage?: Record<string, any>,
): QuotaWindow[] {
  const percent = (value: unknown) =>
    typeof value === "number" && Number.isFinite(value)
      ? Math.max(0, Math.min(100, value))
      : undefined;
  if (agent === "codex") {
    const pools = { ...(usage?.rateLimitsByLimitId ?? {}) };
    if (!pools.codex && usage?.rateLimits) pools.codex = usage.rateLimits;
    return Object.entries(pools).flatMap(([id, raw]) => {
      const pool = raw as any;
      if (!pool) return [];
      return [pool.primary, pool.secondary].filter(Boolean).map((w) => ({
        kind:
          w.windowDurationMins === 300
            ? "session"
            : w.windowDurationMins === 10080
              ? "weekly_all"
              : String(w.windowDurationMins),
        label:
          w.windowDurationMins === 300
            ? "5h"
            : w.windowDurationMins === 10080
              ? "Weekly"
              : w.windowDurationMins > 0
                ? `${w.windowDurationMins}m`
                : "Quota",
        scope:
          id === "codex" ? undefined : pool.limitName || pool.limitId || id,
        percent: percent(w.usedPercent),
        resetsAt: w.resetsAt,
      }));
    });
  }
  if (agent === "agy") {
    const groups = Array.isArray(usage?.groups) ? usage.groups : [];
    return groups.flatMap((g: any, gi: number) => {
      const buckets = Array.isArray(g?.buckets) ? g.buckets : [];
      const primary = gi === 0 || /gemini/i.test(String(g?.name ?? ""));
      return buckets.map((b: any) => {
        const rem =
          typeof b?.remaining_fraction === "number" &&
          Number.isFinite(b.remaining_fraction)
            ? Math.max(0, Math.min(1, b.remaining_fraction))
            : undefined;
        const win = String(b?.window ?? "");
        const kind =
          win === "5h"
            ? "session"
            : win === "weekly"
              ? "weekly_all"
              : win || "quota";
        const label =
          win === "5h"
            ? "5h"
            : win === "weekly"
              ? "Weekly"
              : String(b?.name || "Quota");
        // agy reports epoch zero when a bucket hasn't been touched yet.
        const resetsAt =
          b?.reset_time && !String(b.reset_time).startsWith("1970-01-01")
            ? b.reset_time
            : undefined;
        return {
          kind,
          label,
          scope: primary ? undefined : String(g?.name || "Other"),
          percent: rem == null ? undefined : percent((1 - rem) * 100),
          resetsAt,
        };
      });
    });
  }
  const rates = usage?.rate_limits;
  // Some get_usage replies carry only the older five_hour and seven_day.
  const limits = Array.isArray(rates?.limits)
    ? rates.limits
    : [
        rates?.five_hour && { kind: "session", ...rates.five_hour },
        rates?.seven_day && { kind: "weekly_all", ...rates.seven_day },
      ].map((w) => w && { ...w, percent: w.percent ?? w.utilization });
  return limits.filter(Boolean).map((q: any) => ({
    kind: q.kind,
    label:
      q.kind === "session"
        ? "5h"
        : q.kind === "weekly_all" || q.kind === "weekly_scoped"
          ? "Weekly"
          : String(q.kind || "Quota"),
    scope:
      typeof q.scope === "string"
        ? q.scope
        : q.scope?.model?.display_name ||
          (q.kind === "weekly_scoped" ? "Model-specific" : undefined),
    percent: percent(q.percent),
    resetsAt: q.resets_at,
  }));
}

export function quotaExpired(q: QuotaWindow, now = Date.now()): boolean {
  return q.resetsAt != null && !(resetMillis(q.resetsAt) > now);
}

export function quotaSummary(
  agent: string,
  usage?: Record<string, any>,
  now = Date.now(),
): { label: string; left: number; reset?: string }[] {
  const windows = quotaWindows(agent, usage);
  return ["session", "weekly_all"].flatMap((kind) => {
    const q = windows.find((q) => q.kind === kind && !q.scope);
    if (!q || q.percent == null || quotaExpired(q, now)) return [];
    return [
      {
        label: q.label,
        left: 100 - q.percent,
        reset: resetTime(q.resetsAt, now),
      },
    ];
  });
}

// How often quotas (5h, weekly) are read again: each read starts the CLI
// once on the workbench, and they move slowly.
export const QUOTA_EVERY = 5 * 60_000;
// Sooner when the session's context changed (the agent did work, which
// spends quota), but at most once a minute.
export const QUOTA_AFTER_WORK = 60_000;

export function quotaDue(
  before: number | undefined,
  after: number | undefined,
  lastRead: number,
  now: number,
): boolean {
  return (
    before !== undefined &&
    after !== undefined &&
    before !== after &&
    now - lastRead >= QUOTA_AFTER_WORK
  );
}
