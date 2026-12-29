import { ATTENTION_LABEL } from "../attention";
import type { AgentId } from "../lib/agents";
// Sidebar view model: pinned, active, later and a project → session → subsession
// tree, derived from native sessions plus workbench-only preferences.

export type Session = {
  workspace?: string;
  parentId?: string;
  readOnly?: boolean;
  // Archived in the native client (Codex); read-only until unarchived.
  archived?: boolean;
  // Its native record is gone (set by the page from the history).
  recordMissing?: boolean;
  source?: string;
  id: string;
  agent: AgentId;
  cwd: string;
  title: string;
  nativeId: string;
  status: string;
  // What the session waits for from the user: approval, question, plan.
  attention?: string;
  // How many tasks or processes run outside its turns.
  background?: number;
  updated: string;
  // project | automation | temporary | chat, decided by the launch directory.
  origin?: string;
  // Subprojects (directory names under the launch directory) the session touched.
  related?: string[];
};

export type Prefs = {
  pinnedSessions: string[];
  pinnedWorkspaces: string[];
  // Assistants (folders) kept under Moss.
  pinnedAssistants: string[];
  // Sessions put aside for later, the last one put there at the end.
  later: string[];
  hidden: string[];
  aliases: Record<string, string>;
};

export const emptyPrefs = (): Prefs => ({
  pinnedSessions: [],
  pinnedWorkspaces: [],
  pinnedAssistants: [],
  later: [],
  hidden: [],
  aliases: {},
});

export type PrefsOp =
  | "pinSession"
  | "unpinSession"
  | "saveLater"
  | "unsaveLater"
  | "pinWorkspace"
  | "unpinWorkspace"
  | "pinAssistant"
  | "unpinAssistant"
  | "hide"
  | "unhide";

// Mirrors SidebarPrefs.UpdatePrefs on the server for optimistic updates.
export function applyOp(p: Prefs, op: PrefsOp, id: string): Prefs {
  const add = (l: string[]) => (l.includes(id) ? l : [...l, id]);
  const drop = (l: string[]) => l.filter((x) => x !== id);
  switch (op) {
    case "pinSession":
      return {
        ...p,
        pinnedSessions: add(p.pinnedSessions),
        later: drop(p.later),
        hidden: drop(p.hidden),
      };
    case "unpinSession":
      return { ...p, pinnedSessions: drop(p.pinnedSessions) };
    case "saveLater":
      return {
        ...p,
        later: add(p.later),
        pinnedSessions: drop(p.pinnedSessions),
        hidden: drop(p.hidden),
      };
    case "unsaveLater":
      return { ...p, later: drop(p.later) };
    case "pinWorkspace":
      return { ...p, pinnedWorkspaces: add(p.pinnedWorkspaces) };
    case "unpinWorkspace":
      return { ...p, pinnedWorkspaces: drop(p.pinnedWorkspaces) };
    case "pinAssistant":
      return { ...p, pinnedAssistants: add(p.pinnedAssistants) };
    case "unpinAssistant":
      return { ...p, pinnedAssistants: drop(p.pinnedAssistants) };
    case "hide":
      return {
        ...p,
        hidden: add(p.hidden),
        pinnedSessions: drop(p.pinnedSessions),
        later: drop(p.later),
      };
    case "unhide":
      return { ...p, hidden: drop(p.hidden) };
  }
}

export const ACTIVE = [
  "running",
  "waiting",
  "starting",
  "idle",
  "external",
  "external_running",
  "error",
];
const BUSY = ["running", "waiting", "starting"];

export const namespaceOf = (s: Session) => s.workspace || s.cwd;

// Shortest unique trailing path label among all projects.
export function workspaceName(path: string, paths: string[]) {
  const parts = path.split("/").filter(Boolean);
  for (let n = 1; n <= parts.length; n++) {
    const label = parts.slice(-n).join("/");
    if (paths.filter((p) => p === path || p.endsWith("/" + label)).length === 1)
      return label;
  }
  return path || "No workspace";
}

export const displayTitle = (s: Session, p: Prefs) =>
  p.aliases[s.id] || s.title || s.nativeId;

// Sessions the sidebar lists by default: not hidden, not archived, and not
// under a parent that is. The tab title and the notifications count only
// these, so the page never counts a session it does not show.
export function listedByDefault<S extends Session>(
  sessions: S[],
  prefs: Prefs,
): S[] {
  const hidden = new Set(prefs.hidden);
  const byId = new Map(sessions.map((s) => [s.id, s]));
  const listed = (s: S, depth = 0): boolean => {
    if (hidden.has(s.id) || s.archived) return false;
    const parent = s.parentId ? byId.get(s.parentId) : undefined;
    return !parent || depth > 8 || listed(parent, depth + 1);
  };
  return sessions.filter((s) => listed(s));
}

// The sessions that need the user at an assistant's folder, as the sidebar
// lists them (pass listedByDefault's list): its own, and the subsessions of
// its own. Its card names them, so its bell leads somewhere.
export function waitingAt<S extends Session>(listed: S[], path: string): S[] {
  const byId = new Map(listed.map((s) => [s.id, s]));
  const root = (s: S, depth = 0): S => {
    const parent = s.parentId ? byId.get(s.parentId) : undefined;
    return parent && depth < 8 ? root(parent, depth + 1) : s;
  };
  return listed.filter(
    (s) =>
      !!s.attention && s.attention in ATTENTION_LABEL && root(s).cwd === path,
  );
}

// What an assistant's card names as waiting: the sessions listed by default
// that need the user there, titled as the sidebar titles them (an alias
// first), less the one the user is in.
export function waitingCard<S extends Session>(
  sessions: S[],
  prefs: Prefs,
  path: string,
  current?: string,
): S[] {
  return waitingAt(listedByDefault(sessions, prefs), path)
    .filter((s) => s.id !== current)
    .map((s) => ({ ...s, title: displayTitle(s, prefs) }));
}

export function relativeTime(iso: string, now: number): string {
  const t = Date.parse(iso);
  if (!t) return "";
  const m = Math.max(0, Math.round((now - t) / 60000));
  if (m < 1) return "now";
  if (m < 60) return `${m}m`;
  const h = Math.round(m / 60);
  if (h < 24) return `${h}h`;
  const d = Math.round(h / 24);
  if (d < 7) return `${d}d`;
  if (d < 30) return `${Math.round(d / 7)}w`;
  return new Date(t).toLocaleDateString(undefined, {
    month: "short",
    day: "numeric",
  });
}

export type Node = {
  session: Session;
  title: string;
  hidden: boolean;
  archived: boolean;
  children: Node[];
};

// One row in a project: a child folder or a session. Folders come first.
export type Entry =
  | { kind: "project"; project: Project; latest: string }
  | { kind: "session"; node: Node; latest: string };

export type Project = {
  path: string;
  name: string;
  pinned: boolean;
  nodes: Node[];
  children: Project[];
  // Child folders and own sessions in display order: pinned folders, other
  // folders, then sessions (urgency), each newest activity first.
  entries: Entry[];
  // Sessions launched elsewhere whose tool calls touched this project.
  related: Node[];
  total: number;
  latest: string;
};

export type OtherGroups = {
  // Put there by the user, from any list, the last one first; the groups
  // below are by launch directory and leave these out.
  later: Node[];
  chats: Node[];
  automated: Node[];
  temporary: Node[];
};

export type SidebarModel = {
  pinned: Node[];
  active: Node[];
  // Sessions in the assistants folder, newest first (lib/assistants.ts):
  // the Assistants section lists them instead of Projects and Other.
  assistants: Node[];
  projects: Project[];
  other: OtherGroups;
  hiddenCount: number;
  archivedCount: number;
  searching: boolean;
};

const isActive = (s: Session) => ACTIVE.includes(s.status) || !!s.attention;
// A subsession at work, or waiting for the user.
const atWork = (s: Session) =>
  [...BUSY, "external_running"].includes(s.status) || !!s.attention;

// Whether a session or one of its subsessions waits for the user.
export const needsYou = (n: Node): boolean =>
  !!n.session.attention || n.children.some(needsYou);

// Something happens in it: at work, in the background too, or its engine
// failed.
const happening = (s: Session) =>
  atWork(s) || !!s.background || s.status === "error";

// Every list of sessions puts those that need the user first (0), then those
// where something happens (1), in them or in a subsession, then the rest (2).
export const urgency = (n: Node): number =>
  needsYou(n)
    ? 0
    : happening(n.session) || n.children.some((c) => urgency(c) < 2)
      ? 1
      : 2;
// A session is as recent as its newest subsession.
export const activityOf = (n: Node): string =>
  n.children
    .map(activityOf)
    .reduce((a, b) => (b > a ? b : a), n.session.updated);
const urgentFirst =
  (then: (a: Node, b: Node) => number) =>
  (a: Node, b: Node): number =>
    urgency(a) - urgency(b) || then(a, b);

// The same in Active, which has those only loaded before those open in
// another client.
const activeRank = (s: Session) =>
  s.attention ? -1 : happening(s) ? 0 : s.status === "external" ? 2 : 1;
const originOf = (s: Session) => s.origin || "project";
const within = (path: string, root: string) =>
  path.startsWith(root.replace(/\/$/, "") + "/");

export function buildSidebar(
  sessions: Session[],
  prefs: Prefs,
  opts: {
    query?: string;
    showHidden?: boolean;
    showArchived?: boolean;
    workspaces?: string[];
    assistantRoot?: string;
  } = {},
): SidebarModel {
  const hidden = new Set(prefs.hidden);
  const tokens = (opts.query ?? "").toLowerCase().split(/\s+/).filter(Boolean);
  const ids = new Set(sessions.map((s) => s.id));
  // Hidden and archived sessions appear only on request, everywhere: in
  // projects, Pinned, Active and search. Their subsessions go with them.
  const visible = (s: Session) =>
    (opts.showHidden || !hidden.has(s.id)) &&
    (opts.showArchived || !s.archived);
  const byActivity = urgentFirst((a, b) =>
    activityOf(b).localeCompare(activityOf(a)),
  );
  // With its subsessions in order, at any depth.
  const arranged = (n: Node): Node => ({
    ...n,
    children: n.children.map(arranged).sort(byActivity),
  });

  // Session tree: children attach to an existing parent, orphans become roots.
  const nodes = new Map<string, Node>();
  for (const s of sessions)
    if (visible(s))
      nodes.set(s.id, {
        session: s,
        title: displayTitle(s, prefs),
        hidden: hidden.has(s.id),
        archived: !!s.archived,
        children: [],
      });
  const roots: Node[] = [];
  for (const n of nodes.values()) {
    const pid = n.session.parentId;
    if (pid && ids.has(pid)) nodes.get(pid)?.children.push(n);
    else roots.push(n);
  }

  const root = opts.assistantRoot?.replace(/\/$/, "");
  const inAssistants = (path: string) =>
    !!root && !!path && (path === root || within(path, root));
  const assistantOf = (n: Node) => inAssistants(n.session.cwd);
  // Project paths: launch directories of project sessions plus registered roots.
  const projectRoots = roots.filter(
    (n) => originOf(n.session) === "project" && !assistantOf(n),
  );
  // A folder whose sessions are all hidden or archived (and not shown)
  // leaves with them, unless pinned or holding a folder that stays: the
  // workspaces list names it for those sessions alone. A registered root
  // without sessions stays.
  const shown = new Set(projectRoots.map((n) => namespaceOf(n.session)));
  const held = new Set(
    sessions
      .filter(
        (s) =>
          originOf(s) === "project" &&
          !(s.parentId && ids.has(s.parentId)) &&
          !inAssistants(s.cwd),
      )
      .map(namespaceOf),
  );
  const emptied = (p: string) =>
    held.has(p) && !shown.has(p) && !prefs.pinnedWorkspaces.includes(p);
  const candidates = [
    ...new Set([
      ...(opts.workspaces ?? []),
      ...projectRoots.map((n) => namespaceOf(n.session)),
    ]),
  ].filter((p) => p && !inAssistants(p));
  const paths = candidates.filter(
    (p) => !emptied(p) || candidates.some((q) => !emptied(q) && within(q, p)),
  );
  const parentOf = new Map<string, string | undefined>();
  const link = () => {
    paths.sort((a, b) => a.length - b.length || a.localeCompare(b));
    parentOf.clear();
    for (const p of paths) {
      let parent: string | undefined;
      for (const q of paths)
        if (q !== p && within(p, q) && (!parent || q.length > parent.length))
          parent = q;
      parentOf.set(p, parent);
    }
  };
  link();
  const implicit = new Set<string>();
  // Siblings sharing a directory prefix get an implicit folder for it, so deep
  // run directories collapse like a file explorer instead of listing flat.
  for (let changed = true; changed;) {
    changed = false;
    const groups = new Map<string, string[]>();
    for (const p of paths) {
      const parent = parentOf.get(p);
      if (!parent) continue;
      const first = p.slice(parent.replace(/\/$/, "").length + 1).split("/")[0];
      const dir = parent.replace(/\/$/, "") + "/" + first;
      if (dir === p) continue;
      groups.set(dir, [...(groups.get(dir) ?? []), p]);
    }
    for (const [dir, members] of groups)
      if (members.length > 1 && !paths.includes(dir)) {
        paths.push(dir);
        implicit.add(dir);
        changed = true;
      }
    if (changed) link();
  }
  const tops = paths.filter((p) => !parentOf.get(p));
  const nameOf = (p: string) => {
    const parent = parentOf.get(p);
    return parent
      ? p.slice(parent.replace(/\/$/, "").length + 1)
      : workspaceName(p, tops);
  };
  const names = new Map(paths.map((p) => [p, nameOf(p)]));
  const projectLabel = (s: Session) => {
    const ns = namespaceOf(s);
    return names.get(ns) ?? ns.split("/").filter(Boolean).slice(-2).join("/");
  };
  const matches = (s: Session) => {
    if (!tokens.length) return true;
    const hay =
      `${displayTitle(s, prefs)} ${projectLabel(s)} ${namespaceOf(s)} ${s.agent} ${(s.related ?? []).join(" ")}`.toLowerCase();
    return tokens.every((t) => hay.includes(t));
  };
  // While searching keep a root when it or any child matches.
  const filter = (n: Node): Node | null => {
    const kids = n.children
      .map(filter)
      .filter((x): x is Node => !!x)
      .sort(byActivity);
    if (!tokens.length || matches(n.session) || kids.length)
      return { ...n, children: kids };
    return null;
  };

  const own = new Map<string, Node[]>(paths.map((p) => [p, []]));
  const related = new Map<string, Node[]>(paths.map((p) => [p, []]));
  for (const r of projectRoots) {
    const kept = filter(r);
    if (!kept) continue;
    const ns = namespaceOf(r.session);
    own.get(ns)?.push(kept);
    for (const name of r.session.related ?? []) {
      const p = ns.replace(/\/$/, "") + "/" + name;
      related.get(p)?.push(kept);
    }
  }
  const pinnedWs = prefs.pinnedWorkspaces;
  const pinRank = (e: Entry) =>
    e.kind === "project" && e.project.pinned
      ? pinnedWs.indexOf(e.project.path)
      : Number.MAX_SAFE_INTEGER;
  const label = (e: Entry) =>
    e.kind === "project" ? e.project.name : e.node.title;
  const compare = (a: Entry, b: Entry) => {
    const pa = pinRank(a);
    const pb = pinRank(b);
    if (pa !== pb) return pa < pb ? -1 : 1;
    // Folders before sessions, so a project's subfolders stay in one place.
    if (a.kind !== b.kind) return a.kind === "project" ? -1 : 1;
    if (a.kind === "session" && b.kind === "session") {
      const by = urgency(a.node) - urgency(b.node);
      if (by) return by;
    }
    if (!a.latest !== !b.latest) return a.latest ? -1 : 1;
    return b.latest.localeCompare(a.latest) || label(a).localeCompare(label(b));
  };
  const build = (path: string): Project | null => {
    const children = paths
      .filter((p) => parentOf.get(p) === path)
      .map(build)
      .filter((x): x is Project => !!x);
    const list = (own.get(path) ?? []).sort(byActivity);
    // Sorted with their subsessions, listed without.
    const rel = (related.get(path) ?? [])
      .sort(byActivity)
      .map((n) => ({ ...n, children: [] }));
    const pinned = pinnedWs.includes(path);
    // A folder with nothing but related sessions adds no information: those
    // sessions already appear in the project they were launched from.
    if (!list.length && !children.length && rel.length && !pinned) return null;
    const entries: Entry[] = [
      ...children.map((project): Entry => ({
        kind: "project",
        project,
        latest: project.latest,
      })),
      ...list.map((node): Entry => ({
        kind: "session",
        node,
        latest: activityOf(node),
      })),
    ].sort(compare);
    const latest = entries.reduce((v, e) => (e.latest > v ? e.latest : v), "");
    // An implicit folder holding a single folder collapses into one chain.
    if (
      implicit.has(path) &&
      !list.length &&
      !rel.length &&
      children.length === 1
    )
      return {
        ...children[0],
        name: (names.get(path) ?? path) + "/" + children[0].name,
      };
    const project: Project = {
      path,
      name: names.get(path) ?? path,
      pinned,
      nodes: list,
      children: entries.flatMap((e) =>
        e.kind === "project" ? [e.project] : [],
      ),
      entries,
      related: rel,
      total: list.length + children.reduce((n, c) => n + c.total, 0),
      latest,
    };
    if (tokens.length) {
      const named = tokens.every((t) =>
        `${project.name} ${path}`.toLowerCase().includes(t),
      );
      if (!named && !list.length && !children.length && !rel.length)
        return null;
    }
    return project;
  };
  const projects = tops
    .map(build)
    .filter((x): x is Project => !!x)
    .map((project): Entry => ({
      kind: "project",
      project,
      latest: project.latest,
    }))
    .sort(compare)
    .flatMap((e) => (e.kind === "project" ? [e.project] : []));

  const inLater = new Set(prefs.later);
  // Under a parent that is in Later too, a session is not listed again.
  const underLater = (n: Node, depth = 0): boolean => {
    const parent = n.session.parentId && nodes.get(n.session.parentId);
    return (
      !!parent &&
      depth < 8 &&
      (inLater.has(parent.session.id) || underLater(parent, depth + 1))
    );
  };
  const other: OtherGroups = {
    later: [...prefs.later]
      .reverse()
      .map((id) => nodes.get(id))
      .map((n) => (n && !underLater(n) ? filter(n) : null))
      .filter((n): n is Node => !!n)
      .sort(urgentFirst(() => 0)),
    chats: [],
    automated: [],
    temporary: [],
  };
  for (const r of roots) {
    const o = originOf(r.session);
    if (o === "project" || assistantOf(r) || inLater.has(r.session.id))
      continue;
    const kept = filter(r);
    if (!kept) continue;
    (o === "automation"
      ? other.automated
      : o === "temporary"
        ? other.temporary
        : other.chats
    ).push(kept);
  }
  other.chats.sort(byActivity);
  other.automated.sort(byActivity);
  other.temporary.sort(byActivity);

  const flat = [...nodes.values()].filter((n) => matches(n.session));
  // Pinned sessions keep their subsessions under them, as in projects.
  const pinned = prefs.pinnedSessions
    .map((id) => flat.find((n) => n.session.id === id))
    .filter((n): n is Node => !!n)
    .map(arranged)
    .sort(urgentFirst(() => 0));
  // Subsessions (subagents) stay under their parent here too: a session is
  // listed when it is active or one of its subsessions is at work or needs
  // you, with those subsessions under it, ranked by the most urgent of them.
  // Subagents done and idle stay in the project tree only. A pinned session
  // is shown in Pinned alone (with its subsessions), not again here. One put
  // aside for later is not listed for being loaded, only when something
  // happens in it: Later is folded away, so it would be missed there.
  const inPinned = new Set(pinned.map((n) => n.session.id));
  const family = (n: Node, sub = false): Node | null => {
    if (inPinned.has(n.session.id)) return null;
    const kids = n.children
      .map((c) => family(c, true))
      .filter((x): x is Node => !!x)
      .sort(byActivity);
    const listed = sub
      ? atWork(n.session)
      : inLater.has(n.session.id)
        ? happening(n.session)
        : isActive(n.session);
    if (!kids.length && !(listed && matches(n.session))) return null;
    return { ...n, children: kids };
  };
  const rankOf = (n: Node): number =>
    Math.min(
      isActive(n.session) ? activeRank(n.session) : 9,
      ...n.children.map(rankOf),
    );
  // Assistants' sessions are listed under their assistant only, never with
  // the other sessions here; the Assistants section shows their state.
  const active = roots
    .filter((n) => !assistantOf(n))
    .map((n) => family(n))
    .filter((n): n is Node => !!n)
    .sort(
      (a, b) =>
        rankOf(a) - rankOf(b) || activityOf(b).localeCompare(activityOf(a)),
    );
  const assistants = roots
    .filter(assistantOf)
    .map((n) => filter(n))
    .filter((n): n is Node => !!n)
    .sort(byActivity);
  return {
    pinned,
    active,
    assistants,
    projects,
    other,
    hiddenCount: sessions.filter((s) => hidden.has(s.id)).length,
    archivedCount: sessions.filter((s) => s.archived).length,
    searching: tokens.length > 0,
  };
}

// Short label for a session's launch directory in flat lists.
export const shortPath = (p: string) => {
  const parts = p.split("/").filter(Boolean);
  return parts.length > 2 ? "…/" + parts.slice(-2).join("/") : p;
};

export function resumeCommand(s: Session) {
  const cwd = `'${s.cwd.replace(/'/g, `'\\''`)}'`;
  if (s.agent === "codex") return `cd ${cwd} && codex resume ${s.nativeId}`;
  if (s.agent === "agy") return `cd ${cwd} && agy --resume ${s.nativeId}`;
  // dsh opens a session in its own page, not from the command line.
  if (s.agent === "dsh") return `cd ${cwd} && dsh`;
  return `cd ${cwd} && claude --resume ${s.nativeId}`;
}

// A Claude subagent's transcript goes with the session that started it.
export const deletable = (s: Pick<Session, "agent" | "parentId">): boolean =>
  !(s.agent === "claude" && s.parentId);
