import { useEffect, useRef, useState } from "react";
import { RefreshCw } from "lucide-react";
import { api } from "../../lib/api";
import { AGENT_IDS, agentName, type AgentId } from "../../lib/agents";
import {
  dshBalance,
  quotaWindows,
  quotaExpired,
  resetTime,
  type QuotaWindow,
  QUOTA_EVERY,
} from "../../lib/quota";
import { Button } from "../ui/button";
import { BankedResets } from "../BankedResets";

type Usage = {
  usage?: Record<string, any>;
  updated?: string;
  error?: string;
  usageError?: string;
};

export function UsageWindow({ window: q }: { window: QuotaWindow }) {
  const expired = quotaExpired(q);
  return (
    <div className="settings-quota-window">
      <strong>
        {q.label}
        {q.scope ? ` · ${q.scope}` : ""}
      </strong>
      <div>
        {expired
          ? "Awaiting updated usage"
          : q.percent == null
            ? "Usage unavailable"
            : `${q.percent.toFixed(0)}% used · ${(100 - q.percent).toFixed(0)}% left`}
      </div>
      <small>Resets {resetTime(q.resetsAt) ?? "Unavailable"}</small>
    </div>
  );
}

export function AgentUsage({
  agent,
  active,
}: {
  agent: AgentId;
  active: boolean;
}) {
  const [data, setData] = useState<Usage>();
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const refresh = useRef<(force?: boolean) => void>(() => {});
  useEffect(() => {
    if (!active) {
      refresh.current = () => {};
      setBusy(false);
      return;
    }
    let live = true,
      pending = false;
    const load = async (force = false) => {
      if (pending || document.visibilityState !== "visible") return;
      pending = true;
      setBusy(true);
      setError("");
      try {
        const next = await api<Usage>(
          `agents/${agent}/usage${force ? "?refresh=1" : ""}`,
        );
        const failure = next.usageError || (!next.usage && next.error);
        if (failure) throw new Error(failure);
        if (live) setData(next);
      } catch (e) {
        if (live) setError(e instanceof Error ? e.message : String(e));
      } finally {
        pending = false;
        if (live) setBusy(false);
      }
    };
    refresh.current = load;
    void load();
    // Quotas move slowly; Refresh reads them at once.
    const timer = setInterval(() => void load(), QUOTA_EVERY);
    const visible = () => {
      if (document.visibilityState === "visible") void load();
    };
    document.addEventListener("visibilitychange", visible);
    const changed = (e: Event) => {
      if ((e as CustomEvent).detail?.agent === agent) void load(true);
    };
    window.addEventListener("workbench:usage", changed);
    return () => {
      live = false;
      clearInterval(timer);
      document.removeEventListener("visibilitychange", visible);
      window.removeEventListener("workbench:usage", changed);
      refresh.current = () => {};
    };
  }, [active, agent]);
  const windows = quotaWindows(agent, data?.usage);
  const balance = agent === "dsh" ? dshBalance(data?.usage) : "";
  return (
    <section
      className="settings-section"
      aria-label={`${agentName(agent)} usage`}
    >
      <div className="settings-usage-head">
        <h3>{agentName(agent)}</h3>
        <Button
          type="button"
          variant="outline"
          size="sm"
          disabled={busy}
          onClick={() => refresh.current(true)}
          aria-label={`Refresh ${agentName(agent)} usage`}
        >
          <RefreshCw size={13} className={busy ? "spin" : undefined} />
          {busy ? "Refreshing…" : "Refresh"}
        </Button>
      </div>
      {error && (
        <p role="alert" className="error-text">
          {data ? "Update failed. Showing the last successful reading. " : ""}
          {error}
        </p>
      )}
      {windows.map((q, i) => (
        <UsageWindow key={i} window={q} />
      ))}
      {balance && (
        <div className="settings-quota-window">
          <strong>Balance</strong>
          <div>{balance}</div>
        </div>
      )}
      {!windows.length && !balance && (
        <p className="subtle">
          {busy && !data
            ? "Loading usage…"
            : error && !data
              ? "Usage unavailable. Check this CLI in Settings → Agents."
              : agent === "dsh"
                ? "DeepSeek reports a balance only when dsh is signed in with a DeepSeek account."
                : "No quota windows reported. This does not establish unlimited usage."}
        </p>
      )}
      <BankedResets
        agent={agent}
        usage={data?.usage}
        onRefresh={() => refresh.current(true)}
      />
      <p className="subtle">
        Last successful update:{" "}
        {data?.updated
          ? new Date(data.updated).toLocaleString()
          : "Unavailable"}
      </p>
    </section>
  );
}

export function UsageTab({ active }: { active: boolean }) {
  return (
    <>
      <p className="subtle">
        Account limits reported by each configured CLI. Refresh reads the latest
        usage; it does not reset your allowance.
      </p>
      {AGENT_IDS.map((agent) => (
        <AgentUsage key={agent} agent={agent} active={active} />
      ))}
    </>
  );
}
