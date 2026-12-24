import { frameBatch } from "./frameBatch";
import { useCallback, useEffect, useReducer, useRef, useState } from "react";
import { text, type Agent, type WorkbenchEvent } from "./model";
import { checkAccess } from "../lib/api";
import type { Queued } from "../composer/QueueList";
import {
  applyEvents,
  emptyState,
  follow,
  fromHistory,
  mergeBlock,
  prepend,
  reconcile,
  settled,
  type State,
} from "./reducer";
import { apiUrl } from "../lib/base";

type Page = {
  events: WorkbenchEvent[];
  before?: string;
  hasMore: boolean;
  // A turn is in flight here or in another client (decided by the server).
  running?: boolean;
  // The native record is gone; what the CLI's index still keeps.
  recordMissing?: RecordRemains;
};

export type RecordRemains = {
  firstMessage?: string;
  tokensUsed?: number;
  created?: string;
};

type Action =
  | { type: "reset" }
  | { type: "kept"; page: State }
  | { type: "live"; events: WorkbenchEvent[]; agent: Agent }
  | { type: "initial"; page: State }
  | { type: "earlier"; page: State }
  | { type: "reconcile"; page: State }
  | { type: "follow"; events: WorkbenchEvent[]; agent: Agent }
  | { type: "settle" };

// Pushed while another client runs the session (see external.go).
export type ExternalUpdate = {
  session: string;
  external: boolean;
  running: boolean;
  startedAt?: string;
  status: string;
  events?: WorkbenchEvent[];
  reset?: boolean;
};

// First page: replace the live region, keeping live records the CLI has not written yet.
export function loadInitial(cur: State, page: State): State {
  const merged = reconcile(cur, page);
  if (merged) return merged;
  const blocks = new Map(page.blocks);
  const keys = page.keys.slice();
  for (const k of cur.keys) {
    const b = cur.blocks.get(k)!;
    if (blocks.has(k)) blocks.set(k, mergeBlock(blocks.get(k)!, b));
    else {
      keys.push(k);
      blocks.set(k, b);
    }
  }
  return { keys, blocks, liveStart: page.keys.length };
}

type SettledAction = Exclude<
  Action,
  { type: "reset" | "kept" | "initial" | "reconcile" }
>;

function step(s: State, a: SettledAction): State {
  switch (a.type) {
    case "live":
      return applyEvents(s, a.events, { agent: a.agent, history: false });
    case "earlier":
      return prepend(s, a.page);
    case "follow":
      return follow(s, a.events, a.agent);
    case "settle":
      return settled(s);
  }
}

// What is shown and, while that starts with the page kept from the last
// time, what came since without it: the record's page goes on from there, so
// nothing only the kept page had is left.
export type Shown = { state: State; since: State | null };

export const emptyShown = (): Shown => ({ state: emptyState(), since: null });

export function reducer(s: Shown, a: Action): Shown {
  switch (a.type) {
    case "reset":
      return emptyShown();
    case "kept":
      return { state: loadInitial(s.state, a.page), since: s.state };
    case "initial":
      return { state: loadInitial(s.since ?? s.state, a.page), since: null };
    case "reconcile": {
      // The record was read after all: the kept page has served.
      const next = reconcile(s.since ?? s.state, a.page);
      return next ? { state: next, since: null } : s;
    }
    default:
      return {
        state: step(s.state, a),
        since: s.since && step(s.since, a),
      };
  }
}

async function getJSON<T>(path: string): Promise<T> {
  const r = await fetch(apiUrl(path));
  checkAccess(r, path);
  if (!r.ok) throw new Error(await r.text());
  return r.json();
}

const BUSY = ["running", "waiting", "starting"];
// A turn is in flight here or in another client: unfinished tools still run.
const IN_TURN = [...BUSY, "external_running"];

export type Session = { id: string; agent: Agent; status: string };

export function useTranscript(
  session: Session | undefined,
  onError: (e: unknown) => void,
) {
  const [{ state, since }, dispatch] = useReducer(
    reducer,
    undefined,
    emptyShown,
  );
  const [approvals, setApprovals] = useState<Map<string, WorkbenchEvent>>(
    new Map(),
  );
  const [hasMore, setHasMore] = useState(false);
  const [loading, setLoading] = useState(true);
  const [loadingEarlier, setLoadingEarlier] = useState(false);
  const [recordMissing, setRecordMissing] = useState<RecordRemains | null>(
    null,
  );
  const [turnStarted, setTurnStarted] = useState<number | null>(null);
  const [pendingQueue, setQueue] = useState<{
    items: Queued[];
    paused: boolean;
  }>({
    items: [],
    paused: false,
  });
  const before = useRef<string | undefined>(undefined);
  const stateRef = useRef(state);
  stateRef.current = state;
  const sinceRef = useRef(since);
  sinceRef.current = since;
  const busy = useRef(false);
  // The last status seen, to tell a new turn from an approval resuming one.
  const lastStatus = useRef("");
  const timers = useRef<number[]>([]);
  // Live events, applied once per frame.
  const [batch] = useState(() =>
    frameBatch<WorkbenchEvent>((events) => applyRef.current(events)),
  );
  const id = session?.id;
  const agent = session?.agent;
  const errorRef = useRef(onError);
  errorRef.current = onError;
  // Bumped to load the history again from the newest page.
  const [generation, setGeneration] = useState(0);
  const retry = useCallback(() => setGeneration((g) => g + 1), []);

  const page = useCallback(
    (cursor?: string, limit = 200) =>
      getJSON<Page>(
        `history?session=${encodeURIComponent(id!)}&limit=${limit}` +
          (cursor ? "&before=" + encodeURIComponent(cursor) : ""),
      ),
    [id],
  );

  useEffect(() => {
    if (!id || !agent) return;
    dispatch({ type: "reset" });
    setApprovals(new Map());
    setHasMore(false);
    setRecordMissing(null);
    setLoading(true);
    setTurnStarted(null);
    setQueue({ items: [], paused: false });
    before.current = undefined;
    busy.current = BUSY.includes(session?.status ?? "");
    lastStatus.current = session?.status ?? "";
    let cancelled = false;
    let read = false;
    // The page as it was last read, at once, while the record is read again.
    fetch(apiUrl(`history?session=${encodeURIComponent(id)}&kept=1`))
      .then((r) => (r.status === 200 ? (r.json() as Promise<Page>) : null))
      .then((p) => {
        if (cancelled || read || !p?.events.length) return;
        // A tool without a result may have one by now: not interrupted.
        dispatch({ type: "kept", page: fromHistory(p.events, agent, true) });
      })
      .catch(() => {});
    page()
      .then((p) => {
        if (cancelled) return;
        read = true;
        dispatch({
          type: "initial",
          page: fromHistory(
            p.events,
            agent,
            // The list status can be seconds old; the server reads the record.
            typeof p.running === "boolean"
              ? p.running
              : IN_TURN.includes(session?.status ?? ""),
          ),
        });
        before.current = p.before;
        setHasMore(p.hasMore);
        setRecordMissing(p.recordMissing ?? null);
      })
      .catch((e) => {
        if (cancelled) return;
        // What was kept stays: nothing in it is known to still run.
        if (!busy.current) dispatch({ type: "settle" });
        errorRef.current(e);
      })
      .finally(() => !cancelled && setLoading(false));
    // Approvals raised before this page subscribed are not in the event stream.
    getJSON<{
      // As the approval events have them (planResume and the like too).
      pending: { id: string; request: unknown; [key: string]: unknown }[];
      turnStartedAt?: string;
      queue?: Queued[];
      queuePaused?: boolean;
    }>(`sessions/${encodeURIComponent(id)}/live`)
      .then((live) => {
        if (cancelled) return;
        if (live.turnStartedAt) setTurnStarted(Date.parse(live.turnStartedAt));
        if (live.queue?.length)
          setQueue({ items: live.queue, paused: !!live.queuePaused });
        if (!live.pending.length) return;
        setApprovals((old) => {
          const next = new Map(old);
          for (const p of live.pending)
            next.set(p.id, {
              seq: 0,
              session: id,
              kind: "approval",
              time: "",
              data: { ...p },
            });
          return next;
        });
      })
      .catch(() => {});
    return () => {
      cancelled = true;
      // Nothing of this session's may wait, and nothing may stay scheduled
      // (a frame left behind held every later event back; docs/architecture.md#store-and-events).
      batch.reset();
      timers.current.forEach(clearTimeout);
      timers.current = [];
    };
  }, [id, agent, generation]);

  // After a turn the CLI's own record replaces the live rendering.
  const scheduleReconcile = useCallback(() => {
    if (!agent) return;
    const attempt = (n: number) => {
      // A queued follow-up may already be running; its own end will reconcile.
      if (busy.current) return;
      page()
        .then((p) => {
          const tail = fromHistory(p.events, agent, false);
          const kept = sinceRef.current;
          const next = reconcile(kept ?? stateRef.current, tail);
          if (next) {
            dispatch({ type: "reconcile", page: tail });
            // Started over from this page: earlier ones go on from it.
            if (kept || (tail.keys.length && next.keys[0] === tail.keys[0])) {
              before.current = p.before;
              setHasMore(p.hasMore);
            }
          } else if (n < 2)
            timers.current.push(
              window.setTimeout(() => attempt(n + 1), 1500 * (n + 1)),
            );
        })
        .catch(() => {});
    };
    timers.current.push(window.setTimeout(() => attempt(0), 700));
  }, [agent, page]);

  const apply = useCallback(
    (events: WorkbenchEvent[]) => {
      if (!events.length || !agent) return;
      dispatch({ type: "live", events, agent });
      let approvalsChanged = false;
      const next = new Map(approvals);
      for (const e of events) {
        if (e.kind === "approval") {
          next.set(text(e.data.id), e);
          approvalsChanged = true;
        } else if (
          e.kind === "approval_resolved" ||
          e.kind === "approval_cancelled"
        ) {
          approvalsChanged = next.delete(text(e.data.id)) || approvalsChanged;
        } else if (e.kind === "queue") {
          setQueue({
            items: Array.isArray(e.data.items)
              ? (e.data.items as Queued[])
              : [],
            paused: e.data.paused === true,
          });
        } else if (e.kind === "status") {
          const status = text(e.data.status);
          // A turn starts when running begins, including after the engine
          // (and Codex's MCP servers) finished starting.
          if (status === "running" && lastStatus.current !== "running")
            setTurnStarted(Date.parse(e.time) || Date.now());
          if (status !== "waiting") lastStatus.current = status;
          if (["idle", "sleeping", "stopped", "error"].includes(status)) {
            if (next.size) approvalsChanged = true;
            next.clear();
            setTurnStarted(null);
            if (busy.current) scheduleReconcile();
          }
          // The engine is gone: nothing it ran is still running, and a
          // question it was waiting on becomes answerable later.
          if (["sleeping", "stopped", "error"].includes(status))
            dispatch({ type: "settle" });
          busy.current = BUSY.includes(status);
        }
      }
      if (approvalsChanged) setApprovals(next);
    },
    [agent, approvals, scheduleReconcile],
  );
  const applyRef = useRef(apply);
  applyRef.current = apply;

  const push = useCallback((e: WorkbenchEvent) => batch.push(e), [batch]);
  // A hidden page runs no frames: what waited is applied once it shows.
  useEffect(() => {
    const shown = () => {
      if (document.visibilityState === "visible") batch.flush();
    };
    document.addEventListener("visibilitychange", shown);
    return () => document.removeEventListener("visibilitychange", shown);
  }, [batch]);

  // Records another client wrote, read from its native record by the server.
  const external = useCallback(
    (u: ExternalUpdate) => {
      if (!agent || u.session !== id) return;
      setTurnStarted(
        u.running && u.startedAt ? Date.parse(u.startedAt) || null : null,
      );
      if (u.reset) {
        // A rewound branch or a gap: start over from the newest page.
        setGeneration((g) => g + 1);
        return;
      }
      if (u.events?.length)
        dispatch({ type: "follow", events: u.events, agent });
      if (!u.running) dispatch({ type: "settle" });
    },
    [agent, id],
  );

  const loadEarlier = useCallback(() => {
    if (!agent || !before.current || loadingEarlier) return;
    setLoadingEarlier(true);
    page(before.current)
      .then((p) => {
        dispatch({
          type: "earlier",
          page: fromHistory(p.events, agent, false),
        });
        before.current = p.before;
        setHasMore(p.hasMore);
      })
      .catch((e) => errorRef.current(e))
      .finally(() => setLoadingEarlier(false));
  }, [agent, page, loadingEarlier]);

  return {
    state,
    // The record is still being read behind what was kept.
    updating:
      since === null
        ? undefined
        : loading
          ? ("reading" as const)
          : ("failed" as const),
    retry,
    approvals,
    hasMore,
    loading,
    loadingEarlier,
    loadEarlier,
    push,
    external,
    turnStarted,
    queue: pendingQueue,
    recordMissing,
  };
}
