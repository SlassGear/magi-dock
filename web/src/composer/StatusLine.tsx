import { useEffect, useState } from "react";
import { formatDuration } from "../transcript/Timeline";
import { toolTitle } from "../transcript/summarize";
import { PixelChase } from "../components/pixel";
import type { State } from "../transcript/reducer";

// What the agent is doing right now, derived from the newest live block.
export function activity(state: State, status: string): string {
  if (status === "waiting") return "Awaiting approval";
  if (status === "starting") return "Starting engine";
  if (status === "stopping") return "Stopping";
  for (
    let i = state.keys.length - 1;
    i >= Math.max(0, state.keys.length - 30);
    i--
  ) {
    const b = state.blocks.get(state.keys[i])!;
    if (b.tool?.status === "running") {
      const { name, arg } = toolTitle(b.tool);
      return `Running ${name}${arg ? `(${arg.length > 48 ? arg.slice(0, 47) + "…" : arg})` : ""}`;
    }
    if (b.streaming) return b.kind === "thinking" ? "Thinking" : "Responding";
    if (b.kind === "user") break;
  }
  return "Working";
}

// What the turn is doing between visible output, from the server's telemetry.
const PHASE: Record<string, string> = {
  thinking: "Thinking",
  responding: "Responding",
  tool: "Running a tool",
  requesting: "Waiting for the model",
  compacting: "Compacting conversation",
};
// How far Codex's MCP servers are, and which it still waits for.
export function startingMcp(mcp: {
  done: number;
  total: number;
  waiting?: string[];
}): string {
  const names = mcp.waiting ?? [];
  const more = names.length - 3;
  return (
    `Starting MCP servers (${mcp.done}/${mcp.total})` +
    (names.length
      ? ` · ${names.slice(0, 3).join(", ")}${more > 0 ? ` +${more}` : ""}`
      : "")
  );
}
// What an agent does while it starts, before any turn.
export const startingVerb = (agent?: string) =>
  agent === "codex"
    ? "Starting Codex"
    : agent === "agy"
      ? "Starting Antigravity · signing in, reading its models"
      : agent === "dsh"
        ? "Starting DSH"
        : "Starting Claude";

// A specific verb (a running tool, streaming text) wins over the phase;
// waiting for MCP servers is shown whatever the local guess.
export const statusVerb = (
  verb: string,
  phase: string,
  mcp?: { done: number; total: number; waiting?: string[] },
) =>
  phase === "mcp" && mcp?.total
    ? startingMcp(mcp)
    : verb === "Working" && PHASE[phase]
      ? PHASE[phase]
      : verb;

export const compact = (n: number) =>
  n < 1000
    ? String(Math.round(n))
    : new Intl.NumberFormat("en", {
        notation: "compact",
        maximumFractionDigits: 1,
      })
        .format(n)
        .toLowerCase();

// The turn clock: from the send on this page when the turn followed it
// (within two minutes), else from when the turn started.
export function turnClock(
  started: number | null,
  sent: number | null,
): number | null {
  if (started && sent && sent <= started && started - sent < 120_000)
    return sent;
  return started;
}

export function StatusLine({
  sessionId,
  status,
  startedAt,
  verb,
  hint,
  onBackground,
  onRetry,
}: {
  sessionId: string;
  status: string;
  startedAt: number | null;
  verb: string;
  // In place of the key hint ("esc to interrupt") where Esc does otherwise.
  hint?: string;
  // Moves the command or subagent the turn waits on to the background.
  onBackground?: () => void;
  // While Codex waits to reconnect to the model: try now (a steer).
  onRetry?: () => void;
}) {
  const busy = [
    "running",
    "waiting",
    "starting",
    "stopping",
    "external_running",
  ].includes(status);
  const [now, setNow] = useState(() => Date.now());
  const [live, setLive] = useState({
    speed: 0,
    tokens: 0,
    phase: "",
    detail: "",
    retrySince: "",
    mcp: { done: 0, total: 0, waiting: [] as string[] },
  });
  useEffect(() => {
    if (!busy) return;
    const timer = setInterval(() => setNow(Date.now()), 1000);
    return () => clearInterval(timer);
  }, [busy]);
  useEffect(() => {
    const update = (e: Event) => {
      const v = (e as CustomEvent).detail;
      if (v.session === sessionId)
        setLive({
          speed: Number(v.data?.speed) || 0,
          tokens: Number(v.data?.turnTokens) || 0,
          phase: String(v.data?.phase ?? ""),
          detail: String(v.data?.detail ?? ""),
          retrySince: String(v.data?.retrySince ?? ""),
          mcp: {
            done: Number(v.data?.mcpDone) || 0,
            total: Number(v.data?.mcpTotal) || 0,
            waiting: Array.isArray(v.data?.mcpWaiting)
              ? v.data.mcpWaiting.map(String)
              : [],
          },
        });
    };
    window.addEventListener("workbench:telemetry", update);
    return () => window.removeEventListener("workbench:telemetry", update);
  }, [sessionId]);
  if (!busy) return null;
  // What the turn waits on, when the server knows (a retry, a hook, a
  // check), says more than the activity.
  const shown =
    (status !== "waiting" && live.detail) ||
    statusVerb(verb, live.phase, live.mcp);
  const retrying = status === "running" && !!live.retrySince;
  const waited = retrying ? now - Date.parse(live.retrySince) : 0;
  const meta = [
    startedAt ? formatDuration(Math.max(0, now - startedAt)) : null,
    retrying && waited > 0 ? `waiting ${formatDuration(waited)}` : null,
    status === "running" && live.tokens > 0
      ? `↓ ${compact(live.tokens)} ${Math.round(live.tokens) === 1 ? "token" : "tokens"}`
      : null,
    status === "running" && live.speed >= 1
      ? `~${live.speed.toFixed(0)} tok/s`
      : null,
    hint ??
      (status === "waiting"
        ? "respond below"
        : status === "external_running"
          ? "in another client"
          : "esc to interrupt"),
  ].filter(Boolean);
  return (
    <div className={"status-line " + status}>
      <span className="status-glyph" aria-hidden>
        {status === "waiting" ? (
          "◆"
        ) : status === "starting" ? (
          <PixelChase size={8} />
        ) : (
          "✻"
        )}
      </span>
      <span className="status-verb" role="status">
        {shown}…
      </span>
      <span className="status-meta" aria-hidden>
        ({meta.join(" · ")})
      </span>
      {onRetry && retrying && (
        <button
          type="button"
          className="status-background"
          title="Codex may wait minutes before its next attempt; a short message in the turn makes it try now"
          onClick={onRetry}
        >
          Retry now
        </button>
      )}
      {onBackground && status === "running" && (
        <button
          type="button"
          className="status-background"
          title="Move it to the background and keep going (Ctrl+B)"
          onClick={onBackground}
        >
          ⌃B background
        </button>
      )}
    </div>
  );
}
