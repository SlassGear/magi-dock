// Routines: messages and commands the workbench runs on a schedule
// (internal/workbench/routine.go, docs/architecture.md#routines). Types and the pure parts of
// the form.
import type { Options } from "../AgentControls";

export type When =
  | { kind: "once"; at: string }
  | { kind: "daily"; time: string; days?: number[] }
  | { kind: "interval"; minutes: number }
  | { kind: "cron"; cron: string };

export type RoutineTarget =
  | { kind: "session"; session: string }
  | { kind: "assistant"; assistant: string; background?: boolean }
  | {
      kind: "new";
      agent: "claude" | "codex" | "agy" | "dsh";
      cwd: string;
      options?: Options;
    };

export type RoutineCommand = {
  run: string;
  dir: string;
  timeoutMin?: number;
  notifyOnOutput?: boolean;
};

export type RoutineRun = {
  id: string;
  routine: string;
  name: string;
  due: string;
  started: string;
  finished?: string;
  status:
    | "running"
    | "waiting"
    | "held"
    | "sent"
    | "queued"
    | "done"
    | "failed"
    | "skipped"
    | "merged";
  session?: string;
  // The assistant whose lane it went through (docs/architecture.md#routines).
  assistant?: string;
  // merged: the run that carried its output; on that run, how many runs
  // went with it.
  mergedInto?: string;
  merged?: number;
  // held: the routine whose work holds the lane now, and its session.
  behind?: string;
  behindSession?: string;
  exit?: number;
  output?: string;
  error?: string;
  notify?: boolean;
  // A message run: the agent's last reply in its turn (in a list, its first
  // line). forYou: the reply is for the user, shown to them until seen.
  report?: string;
  forYou?: boolean;
  seen?: string;
};

export type Routine = {
  id: string;
  name: string;
  message?: string;
  enabled: boolean;
  when: When;
  target?: RoutineTarget;
  command?: RoutineCommand;
  createdBy: string;
  created: string;
  next?: string;
  last?: RoutineRun;
  // Its latest runs, newest first, outputs cut to their first line
  // (routineRecentShown in routine.go): the heartbeat.
  recent?: RoutineRun[];
  // Its assistant is turned off: it waits.
  assistantOff?: boolean;
  // What its command prints waits for the user's approval (docs/architecture.md#background-runs), with
  // a file to look at first; its runs that wait, oldest first.
  approve?: boolean;
  preview?: string;
  // Its runs that wait for their assistant's other routine work to finish
  // (docs/architecture.md#routines), oldest first.
  held?: RoutineRun[];
  waiting?: RoutineRun[];
  // Its newest run whose report is for the user and not yet seen.
  report?: RoutineRun;
};

export const DAYS = ["Sun", "Mon", "Tue", "Wed", "Thu", "Fri", "Sat"];

const two = (n: number) => String(n).padStart(2, "0");

// "Every 2 hours", "Daily at 09:00", "Mon, Fri at 17:00", "Once on …".
export function describeWhen(w: When): string {
  switch (w.kind) {
    case "once":
      return "Once, " + shortTime(w.at);
    case "daily": {
      const days = [...(w.days ?? [])].sort((a, b) => a - b);
      if (!days.length || days.length === 7) return `Daily at ${w.time}`;
      if (days.join() === "1,2,3,4,5") return `Weekdays at ${w.time}`;
      return `${days.map((d) => DAYS[d]).join(", ")} at ${w.time}`;
    }
    case "interval": {
      const m = w.minutes;
      if (m % (24 * 60) === 0) return plural(m / (24 * 60), "day");
      if (m % 60 === 0) return plural(m / 60, "hour");
      return plural(m, "minute");
    }
    case "cron":
      return `Cron ${w.cron}`;
  }
}

const plural = (n: number, unit: string) =>
  n === 1 ? `Every ${unit}` : `Every ${n} ${unit}s`;

// A time as the list shows it: today's by the clock, others with the date.
export function shortTime(iso: string, now = new Date()): string {
  const d = new Date(iso);
  if (Number.isNaN(d.getTime())) return "";
  const clock = `${two(d.getHours())}:${two(d.getMinutes())}`;
  if (d.toDateString() === now.toDateString()) return `today ${clock}`;
  const tomorrow = new Date(now);
  tomorrow.setDate(now.getDate() + 1);
  if (d.toDateString() === tomorrow.toDateString()) return `tomorrow ${clock}`;
  return `${d.getFullYear()}-${two(d.getMonth() + 1)}-${two(d.getDate())} ${clock}`;
}

// Whether a routine runs, and when next, as every list says it
// (routines/RoutineLine.tsx). An on routine with no next time (a once
// routine that ran) says nothing.
export function routineState(r: Routine, now = new Date()): string {
  if (r.assistantOff) return "Waiting: its assistant is turned off";
  const run = underWay(r);
  if (run) return `Running · ${since(run.started, now.getTime())}`;
  if (!r.enabled) return "Off";
  return r.next ? `Next ${shortTime(r.next, now)}` : "";
}

// The value of a datetime-local input for a time, and back.
export function localInput(d: Date): string {
  return `${d.getFullYear()}-${two(d.getMonth() + 1)}-${two(d.getDate())}T${two(d.getHours())}:${two(d.getMinutes())}`;
}
export function fromLocalInput(v: string): string | undefined {
  const d = new Date(v);
  return Number.isNaN(d.getTime()) ? undefined : d.toISOString();
}

// The form's state: every field, whichever kind is chosen.
export type Draft = {
  id?: string;
  name: string;
  what: "message" | "command";
  message: string;
  run: string;
  dir: string;
  timeoutMin: number;
  notifyOnOutput: boolean;
  // command only: keep the output, or hand it to the target.
  handOff: boolean;
  target: "session" | "new" | "assistant";
  session?: string;
  // The assistant's folder name (lib/assistants.ts).
  assistant: string;
  agent: "claude" | "codex" | "agy" | "dsh";
  cwd: string;
  whenKind: When["kind"];
  at: string;
  time: string;
  days: number[];
  every: number;
  unit: "minutes" | "hours" | "days";
  // cron: the expression.
  cron: string;
  enabled: boolean;
};

export function newDraft(session?: string, cwd = "", now = new Date()): Draft {
  const later = new Date(now.getTime() + 60 * 60 * 1000);
  later.setMinutes(0, 0, 0);
  return {
    name: "",
    what: "message",
    message: "",
    run: "",
    dir: cwd,
    timeoutMin: 10,
    notifyOnOutput: false,
    handOff: false,
    target: session ? "session" : "new",
    session,
    assistant: "",
    agent: "claude",
    cwd,
    whenKind: "daily",
    at: localInput(later),
    time: "09:00",
    days: [],
    every: 1,
    unit: "hours",
    cron: "",
    enabled: true,
  };
}

export function draftOf(r: Routine): Draft {
  const d = newDraft(
    r.target?.kind === "session" ? r.target.session : undefined,
  );
  d.id = r.id;
  d.name = r.name;
  d.enabled = r.enabled;
  d.message = r.message ?? "";
  if (r.command) {
    d.what = "command";
    d.run = r.command.run;
    d.dir = r.command.dir;
    d.timeoutMin = r.command.timeoutMin ?? 10;
    d.notifyOnOutput = !!r.command.notifyOnOutput;
    d.handOff = !!r.target;
  }
  if (r.target?.kind === "assistant") {
    d.target = "assistant";
    d.assistant = r.target.assistant;
  }
  if (r.target?.kind === "new") {
    d.target = "new";
    d.agent = r.target.agent;
    d.cwd = r.target.cwd;
  }
  d.whenKind = r.when.kind;
  if (r.when.kind === "once") d.at = localInput(new Date(r.when.at));
  if (r.when.kind === "daily") {
    d.time = r.when.time;
    d.days = r.when.days ?? [];
  }
  if (r.when.kind === "cron") d.cron = r.when.cron;
  if (r.when.kind === "interval") {
    const m = r.when.minutes;
    if (m % (24 * 60) === 0) [d.every, d.unit] = [m / (24 * 60), "days"];
    else if (m % 60 === 0) [d.every, d.unit] = [m / 60, "hours"];
    else [d.every, d.unit] = [m, "minutes"];
  }
  return d;
}

const UNIT = { minutes: 1, hours: 60, days: 24 * 60 };

// What the server takes, or why the form cannot be sent yet.
export function routineOf(
  d: Draft,
): { routine: Partial<Routine> } | { error: string } {
  let when: When;
  if (d.whenKind === "once") {
    const at = fromLocalInput(d.at);
    if (!at) return { error: "Choose when to run it." };
    when = { kind: "once", at };
  } else if (d.whenKind === "daily") {
    if (!/^\d\d:\d\d$/.test(d.time)) return { error: "Choose a time." };
    when = { kind: "daily", time: d.time, days: d.days };
  } else if (d.whenKind === "cron") {
    const cron = d.cron.trim();
    if (!cron) return { error: "Write the cron expression, like 0 9 1 * *." };
    when = { kind: "cron", cron };
  } else {
    const minutes = Math.round(d.every * UNIT[d.unit]);
    if (!(minutes >= 5)) return { error: "Run it at most every 5 minutes." };
    when = { kind: "interval", minutes };
  }
  const sends = d.what === "message" || d.handOff;
  let target: RoutineTarget | undefined;
  if (sends) {
    if (d.target === "session") {
      if (!d.session) return { error: "Choose a session." };
      target = { kind: "session", session: d.session };
    } else if (d.target === "assistant") {
      if (!d.assistant) return { error: "Choose an assistant." };
      target = { kind: "assistant", assistant: d.assistant };
    } else {
      if (!d.cwd.trim()) return { error: "Choose a folder for the session." };
      target = { kind: "new", agent: d.agent, cwd: d.cwd };
    }
  }
  if (d.what === "message" && !d.message.trim())
    return { error: "Write the message to send." };
  let command: RoutineCommand | undefined;
  if (d.what === "command") {
    if (!d.run.trim()) return { error: "Write the command to run." };
    if (!d.dir.trim()) return { error: "Choose the folder it runs in." };
    command = {
      run: d.run.trim(),
      dir: d.dir,
      timeoutMin: d.timeoutMin,
      notifyOnOutput: d.notifyOnOutput,
    };
  }
  return {
    routine: {
      name: d.name.trim(),
      enabled: d.enabled,
      when,
      target,
      command,
      message: sends ? d.message : "",
    },
  };
}

// A message a routine sent starts with "[Routine: name]" and a blank line
// (routineText in routine.go); the transcript shows that as a label.
// Magi Dock's own messages (a welcome, setting an assistant up) start
// "[Magi Dock: name]" (welcome.go); in sessions from before the rename,
// "[Workbench: name]".
export function routineLabel(
  text: string,
): { kind: "Routine" | "Magi Dock"; name: string; rest: string } | undefined {
  const m = /^\[(Routine|Magi Dock|Workbench): ([^\]\n]*)\]\n\n?/.exec(text);
  if (!m) return undefined;
  return {
    kind: m[1] === "Routine" ? "Routine" : "Magi Dock",
    name: m[2],
    rest: text.slice(m[0].length).replace(REPORT_NOTE, ""),
  };
}

// What the workbench adds to a routine's message about the reply being its
// report (reportNote in routine.go): for the agent, not shown.
const REPORT_NOTE =
  /\n\n\((?:Magi Dock|Workbench): your last reply is shown to the user as this routine's report\.[^\n]*\)$/;

// What a run did, in a few words.
export function runSummary(run: RoutineRun): string {
  switch (run.status) {
    case "running":
      return "Running…";
    case "waiting":
      return "Waiting for your approval";
    case "held":
      return (
        "Waiting for its turn" + (run.behind ? `, after ${run.behind}` : "")
      );
    case "merged":
      return "Sent together with a later run";
    case "sent":
      return (
        "Sent; the agent is working" +
        (run.merged
          ? ` (with ${run.merged} more ${run.merged === 1 ? "run" : "runs"})`
          : "")
      );
    case "queued":
      return "Waiting for the session";
    case "done":
      return run.exit !== undefined && !run.session
        ? "Finished"
        : "Finished; the agent answered";
    case "failed":
      return "Failed" + (run.error ? `: ${run.error}` : "");
    case "skipped":
      return "Skipped" + (run.error ? `: ${run.error}` : "");
  }
}

// What a run amounts to, for the heartbeat (Heartbeat.tsx):
// active: under way; waiting: its output waits for the user's approval;
// delivered: an agent answered or the command printed;
// failed; quiet: it ran and had nothing to say (a command that printed
// nothing skips sending it, routine.go endRun "nothing printed"); missed: it
// did not run (the computer slept, its assistant was off, the previous run
// still ran).
export type RunKind =
  "active" | "waiting" | "delivered" | "failed" | "quiet" | "missed";

// A run under way: its command runs, or the agent works on what it handed
// over (in a conversation or in the background), or its message waits in
// the conversation's queue. Held and waiting runs wait instead.
export const runUnderWay = (run?: RoutineRun) =>
  !!run && ["running", "sent", "queued"].includes(run.status);

// The routine's run under way, if one is.
export function underWay(r: Routine): RoutineRun | undefined {
  return [r.last, ...(r.recent ?? [])].find(runUnderWay);
}

// Where a run under way is: "running its command", "in the background", …
export function whereRuns(run: RoutineRun): string {
  if (run.status === "running") return "running its command";
  if (run.status === "queued") return "waiting in its conversation's queue";
  return run.session
    ? "working in a conversation"
    : "working in the background";
}

export function runKind(run: RoutineRun): RunKind {
  switch (run.status) {
    case "running":
    case "held":
    case "sent":
    case "queued":
      return "active";
    case "merged":
      // Its output went out with another run, which shows what came of it.
      return "quiet";
    case "waiting":
      return "waiting";
    case "failed":
      return "failed";
    case "done":
      return run.session || run.output?.trim() ? "delivered" : "quiet";
    case "skipped":
      // Dismissed by the user instead of approved (routine.go ApproveRun).
      return run.error?.startsWith("nothing printed") ||
        run.error?.startsWith("dismissed")
        ? "quiet"
        : "missed";
  }
}

// How long a run took: "4.9 s", "2 min", "1 h 5 min"; "" while it runs.
export function runDuration(run: RoutineRun): string {
  if (!run.finished) return "";
  return span(Date.parse(run.finished) - Date.parse(run.started));
}

// How long since a run started, in the same words.
export function since(started: string, now = Date.now()): string {
  return span(Math.max(0, now - Date.parse(started)), false);
}

function span(ms: number, tenths = true): string {
  if (!(ms >= 0)) return "";
  if (!tenths && ms < 60_000) return `${Math.floor(ms / 1000)} s`;
  if (ms < 60_000) return `${(ms / 1000).toFixed(ms < 10_000 ? 1 : 0)} s`;
  const min = Math.round(ms / 60_000);
  if (min < 60) return `${min} min`;
  return `${Math.floor(min / 60)} h` + (min % 60 ? ` ${min % 60} min` : "");
}

const KIND_WORD: Record<RunKind, string> = {
  delivered: "sent",
  failed: "failed",
  quiet: "quiet",
  missed: "missed",
  active: "running",
  waiting: "waiting for you",
};

// The heartbeat in words: "24 runs: 22 quiet, 1 sent, 1 failed".
export function heartbeatSummary(runs: RoutineRun[]): string {
  if (!runs.length) return "No runs yet";
  const count = new Map<RunKind, number>();
  for (const r of runs) count.set(runKind(r), (count.get(runKind(r)) ?? 0) + 1);
  const order: RunKind[] = [
    "active",
    "waiting",
    "quiet",
    "delivered",
    "failed",
    "missed",
  ];
  const parts = order
    .filter((k) => count.get(k))
    .map((k) => `${count.get(k)} ${KIND_WORD[k]}`);
  return `${runs.length} ${runs.length === 1 ? "run" : "runs"}: ${parts.join(", ")}`;
}

// What a quiet run did, in a few words; others say it with runSummary.
export function runResult(run: RoutineRun): string {
  if (run.status === "merged") return "Merged: sent with a later run";
  if (runKind(run) === "quiet")
    return run.status !== "skipped"
      ? "Quiet: finished, nothing to show"
      : run.error?.startsWith("dismissed")
        ? "Dismissed: nothing was sent"
        : "Quiet: printed nothing, nothing sent";
  if (run.status === "skipped")
    return "Missed" + (run.error ? `: ${run.error}` : "");
  const printed = firstLine(run.output);
  if (run.status === "done" && !run.session && printed)
    return "Printed: " + printed;
  return runSummary(run);
}

// The first line of an output that has text, cut short.
export function firstLine(out = ""): string {
  const line = out
    .split("\n")
    .map((l) => l.trim())
    .find(Boolean);
  if (!line) return "";
  return line.length > 120 ? line.slice(0, 120) + "…" : line;
}
