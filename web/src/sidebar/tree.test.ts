import { describe, expect, it } from "vitest";
import {
  applyOp,
  buildSidebar,
  deletable,
  emptyPrefs,
  listedByDefault,
  waitingAt,
  waitingCard,
  needsYou,
  relativeTime,
  resumeCommand,
  type Project,
  type Session,
} from "./tree";

const s = (
  id: string,
  ws: string,
  updated: string,
  extra: Partial<Session> = {},
): Session => ({
  id,
  agent: id.startsWith("codex") ? "codex" : "claude",
  cwd: ws,
  workspace: ws,
  title: id,
  nativeId: id.split(":")[1],
  status: "sleeping",
  updated,
  ...extra,
});

const sessions = [
  s("codex:a", "/w/app", "2026-11-10T10:00:00Z", {
    status: "running",
    title: "設計多模型 Agent 代理",
  }),
  s("codex:a1", "/w/app", "2026-11-10T11:00:00Z", {
    parentId: "codex:a",
    title: "subagent explore",
  }),
  s("claude:b", "/w/app", "2026-11-09T10:00:00Z", { status: "idle" }),
  s("claude:c", "/x/billing", "2026-11-08T10:00:00Z", {
    status: "external",
    title: "結算 方案",
  }),
  s("codex:d", "/x/billing", "2026-11-01T10:00:00Z"),
  s("claude:e", "/y/old", "2026-10-01T10:00:00Z", { status: "waiting" }),
];

describe("sidebar tree", () => {
  it("groups by project, nests subsessions and sorts by activity", () => {
    const m = buildSidebar(sessions, emptyPrefs(), {
      workspaces: ["/z/empty"],
    });
    expect(m.projects.map((p) => p.name)).toEqual([
      "app",
      "billing",
      "old",
      "empty",
    ]);
    const app = m.projects[0];
    expect(app.nodes.map((n) => n.session.id)).toEqual(["codex:a", "claude:b"]);
    expect(app.nodes[0].children.map((n) => n.session.id)).toEqual([
      "codex:a1",
    ]);
    // The subsession's activity counts for the project.
    expect(app.latest).toBe("2026-11-10T11:00:00Z");
  });

  it("lists active sessions busy first, then idle, then active elsewhere", () => {
    const m = buildSidebar(sessions, emptyPrefs());
    expect(m.active.map((n) => n.session.id)).toEqual([
      "codex:a",
      "claude:e",
      "claude:b",
      "claude:c",
    ]);
  });

  it("keeps subagents under their parent in the active list", () => {
    const list = [
      s("codex:p", "/w/app", "2026-11-10T09:00:00Z", { status: "running" }),
      s("codex:k1", "/w/app", "2026-11-10T09:05:00Z", {
        status: "external_running",
        parentId: "codex:p",
        title: "ui_architecture",
      }),
      s("codex:k2", "/w/app", "2026-11-10T09:06:00Z", {
        status: "external",
        parentId: "codex:p",
        title: "state_contracts",
      }),
      // Done and asleep: not listed as at work.
      s("codex:k3", "/w/app", "2026-11-10T09:01:00Z", {
        parentId: "codex:p",
        title: "save_domains",
      }),
      // A parent asleep while its subagent still works.
      s("claude:q", "/w/app", "2026-11-09T09:00:00Z"),
      s("claude:q:agent-a1", "/w/app", "2026-11-09T09:10:00Z", {
        status: "running",
        parentId: "claude:q",
      }),
      // A subagent whose parent is not listed stands alone.
      s("codex:orphan", "/w/app", "2026-11-08T09:00:00Z", {
        status: "idle",
        parentId: "codex:gone",
      }),
    ];
    const tree = (m: ReturnType<typeof buildSidebar>) =>
      m.active.map((n) => [n.session.id, n.children.map((c) => c.session.id)]);
    // Only subagents at work hang under it; idle ones stay in the project.
    expect(tree(buildSidebar(list, emptyPrefs()))).toEqual([
      ["codex:p", ["codex:k1"]],
      ["claude:q", ["claude:q:agent-a1"]],
      ["codex:orphan", []],
    ]);
    // Searching for a subagent shows it under its parent.
    expect(
      tree(buildSidebar(list, emptyPrefs(), { query: "architecture" })),
    ).toEqual([["codex:p", ["codex:k1"]]]);
    // A subagent that needs you counts for its family, which comes first.
    const asking = list.map((x) =>
      x.id === "claude:q:agent-a1" ? { ...x, attention: "approval" } : x,
    );
    const m = buildSidebar(asking, emptyPrefs());
    expect(m.active[0].session.id).toBe("claude:q");
    expect(m.active.filter(needsYou).map((n) => n.session.id)).toEqual([
      "claude:q",
    ]);
    // A pinned parent keeps its subsessions.
    const pinned = buildSidebar(
      list,
      applyOp(emptyPrefs(), "pinSession", "codex:p"),
    );
    expect(pinned.pinned[0].children.map((c) => c.session.id)).toEqual(
      expect.arrayContaining(["codex:k1", "codex:k2", "codex:k3"]),
    );
    // ...and is listed there alone, not again under Active.
    expect(tree(pinned)).toEqual([
      ["claude:q", ["claude:q:agent-a1"]],
      ["codex:orphan", []],
    ]);
    // A pinned subagent leaves its active parent's family.
    expect(
      tree(
        buildSidebar(
          list,
          applyOp(emptyPrefs(), "pinSession", "claude:q:agent-a1"),
        ),
      ),
    ).toEqual([
      ["codex:p", ["codex:k1"]],
      ["codex:orphan", []],
    ]);
  });

  it("shows a session both pinned and active only under Pinned", () => {
    const m = buildSidebar(
      sessions,
      applyOp(emptyPrefs(), "pinSession", "codex:a"),
    );
    expect(m.pinned.map((n) => n.session.id)).toEqual(["codex:a"]);
    expect(m.active.map((n) => n.session.id)).toEqual([
      "claude:e",
      "claude:b",
      "claude:c",
    ]);
    // Unpinned, it is active again.
    const back = buildSidebar(
      sessions,
      applyOp(
        applyOp(emptyPrefs(), "pinSession", "codex:a"),
        "unpinSession",
        "codex:a",
      ),
    );
    expect(back.active[0].session.id).toBe("codex:a");
  });

  it("sorts Pinned by activity and puts pinned projects first", () => {
    let p = emptyPrefs();
    p = applyOp(p, "pinSession", "codex:d");
    p = applyOp(p, "pinSession", "claude:b");
    p = applyOp(p, "pinWorkspace", "/y/old");
    const m = buildSidebar(sessions, p);
    expect(m.pinned.map((n) => n.session.id)).toEqual(["claude:b", "codex:d"]);
    expect(m.projects[0]).toMatchObject({ name: "old", pinned: true });
  });

  it("keeps archived sessions out of every list unless asked for", () => {
    const list = sessions.map((x) =>
      x.id === "codex:d" || x.id === "codex:a" ? { ...x, archived: true } : x,
    );
    const p = applyOp(emptyPrefs(), "pinSession", "codex:d");
    const m = buildSidebar(list, p);
    expect(m.archivedCount).toBe(2);
    const ids = (ps: Project[]): string[] =>
      ps.flatMap((x) => [
        ...x.nodes.flatMap((n) => [
          n.session.id,
          ...n.children.map((c) => c.session.id),
        ]),
        ...ids(x.children),
      ]);
    // Its subsessions go with it.
    expect(ids(m.projects)).not.toContain("codex:a1");
    expect(ids(m.projects)).not.toContain("codex:d");
    expect(m.pinned).toEqual([]);
    expect(m.active.map((n) => n.session.id)).not.toContain("codex:a");
    expect(ids(buildSidebar(list, p, { query: "billing" }).projects)).toEqual([
      "claude:c",
    ]);
    const shown = buildSidebar(list, p, { showArchived: true });
    expect(shown.pinned.map((n) => [n.session.id, n.archived])).toEqual([
      ["codex:d", true],
    ]);
    expect(ids(shown.projects)).toEqual(
      expect.arrayContaining(["codex:a", "codex:a1", "codex:d"]),
    );
  });

  it("hides sessions everywhere unless show hidden is on", () => {
    let p = applyOp(emptyPrefs(), "pinSession", "claude:c");
    p = applyOp(p, "hide", "claude:c");
    expect(p.pinnedSessions).toEqual([]);
    const m = buildSidebar(sessions, p);
    expect(m.hiddenCount).toBe(1);
    expect(m.active.some((n) => n.session.id === "claude:c")).toBe(false);
    expect(
      m.projects
        .find((x) => x.name === "billing")!
        .nodes.map((n) => n.session.id),
    ).toEqual(["codex:d"]);
    const shown = buildSidebar(sessions, p, { showHidden: true });
    expect(
      shown.projects.find((x) => x.name === "billing")!.nodes[0],
    ).toMatchObject({ hidden: true });
    expect(applyOp(p, "unhide", "claude:c").hidden).toEqual([]);
  });

  it("applies display aliases to titles and search", () => {
    const p = { ...emptyPrefs(), aliases: { "codex:d": "Firmware fees" } };
    const m = buildSidebar(sessions, p, { query: "firmware" });
    expect(m.projects.map((x) => x.name)).toEqual(["billing"]);
    expect(m.projects[0].nodes[0].title).toBe("Firmware fees");
  });

  it("searches with multiple keywords across title, project and agent", () => {
    const m = buildSidebar(sessions, emptyPrefs(), { query: "billing 方案" });
    expect(m.searching).toBe(true);
    expect(
      m.projects.map((x) => [x.name, x.nodes.map((n) => n.session.id)]),
    ).toEqual([["billing", ["claude:c"]]]);
    expect(m.active.map((n) => n.session.id)).toEqual(["claude:c"]);
    // A matching subsession keeps its parent visible.
    const sub = buildSidebar(sessions, emptyPrefs(), { query: "explore" });
    expect(sub.projects[0].nodes[0].session.id).toBe("codex:a");
    expect(sub.projects[0].nodes[0].children.map((n) => n.session.id)).toEqual([
      "codex:a1",
    ]);
    // Empty projects disappear while searching unless the project name matches.
    expect(
      buildSidebar(sessions, emptyPrefs(), {
        query: "empty",
        workspaces: ["/z/empty"],
      }).projects.map((x) => x.name),
    ).toEqual(["empty"]);
  });

  it("formats relative times and resume commands", () => {
    const now = Date.parse("2026-11-10T12:00:00Z");
    expect(relativeTime("2026-11-10T11:59:40Z", now)).toBe("now");
    expect(relativeTime("2026-11-10T11:15:00Z", now)).toBe("45m");
    expect(relativeTime("2026-11-10T09:00:00Z", now)).toBe("3h");
    expect(relativeTime("2026-11-07T12:00:00Z", now)).toBe("3d");
    expect(resumeCommand(s("codex:t", "/w/it's", ""))).toBe(
      `cd '/w/it'\\''s' && codex resume t`,
    );
    expect(resumeCommand(s("claude:u", "/w", ""))).toBe(
      `cd '/w' && claude --resume u`,
    );
  });
});

describe("launch directory tree", () => {
  const W = "/w/example.com";
  const all = [
    s("codex:root1", W, "2026-11-10T09:00:00Z", {
      related: ["api-ctl", "api-server"],
      title: "更新同步 api-server、api-ctl",
    }),
    s("codex:root2", W, "2026-11-10T08:00:00Z"),
    s("codex:k1", W + "/api-server", "2026-11-10T11:00:00Z"),
    s("codex:k2", W + "/api-server/api-server", "2026-11-09T11:00:00Z"),
    s("codex:c1", W + "/api-ctl", "2026-11-01T11:00:00Z"),
    s("claude:a", W, "2026-11-10T07:00:00Z", { title: "Lighting demo" }),
    s("claude:a:agent-1", W, "2026-11-10T07:30:00Z", {
      parentId: "claude:a",
      title: "Port holy category",
    }),
    s("codex:exec", W + "/game-demo/build/attempt-01", "2026-11-10T10:00:00Z", {
      origin: "automation",
    }),
    s("codex:tmp", "/tmp/x", "2026-11-10T06:00:00Z", { origin: "temporary" }),
    s(
      "codex:chat",
      "/home/u/Documents/Codex/2026-10-09/chat",
      "2026-11-02T06:00:00Z",
      { origin: "chat" },
    ),
    s("codex:tools", "/w/tools", "2026-10-01T06:00:00Z"),
  ];
  const m = buildSidebar(all, emptyPrefs());
  const site = m.projects.find((p) => p.path === W)!;

  it("nests subprojects under the launch-directory parent and rolls up", () => {
    expect(m.projects.map((p) => p.name)).toEqual(["example.com", "tools"]);
    expect(site.nodes.map((n) => n.session.id)).toEqual([
      "codex:root1",
      "codex:root2",
      "claude:a",
    ]);
    expect(site.children.map((c) => c.name)).toEqual(["api-server", "api-ctl"]);
    const api = site.children[0];
    expect(api.children.map((c) => c.name)).toEqual(["api-server"]);
    expect(api.total).toBe(2);
    expect(site.total).toBe(6);
    // Recency rolls up from the newest descendant.
    expect(site.latest).toBe("2026-11-10T11:00:00Z");
  });

  it("keeps Claude subagents as children of their session", () => {
    const claude = site.nodes.find((n) => n.session.id === "claude:a")!;
    expect(claude.children.map((c) => c.title)).toEqual(["Port holy category"]);
  });

  it("separates automation, temporary and chat sessions", () => {
    expect(m.other.automated.map((n) => n.session.id)).toEqual(["codex:exec"]);
    expect(m.other.temporary.map((n) => n.session.id)).toEqual(["codex:tmp"]);
    expect(m.other.chats.map((n) => n.session.id)).toEqual(["codex:chat"]);
    expect(JSON.stringify(m.projects)).not.toContain("codex:exec");
  });

  it("links cross-project sessions into each related subproject", () => {
    const names = (p: { related: { session: Session }[] }) =>
      p.related.map((n) => n.session.id);
    expect(names(site.children.find((c) => c.name === "api-ctl")!)).toEqual([
      "codex:root1",
    ]);
    expect(names(site.children.find((c) => c.name === "api-server")!)).toEqual([
      "codex:root1",
    ]);
    // The session itself stays where it was launched.
    expect(site.nodes[0].session.id).toBe("codex:root1");
  });

  it("does not create folders that would only hold related sessions", () => {
    const only = buildSidebar(
      [
        s("codex:r", W, "2026-11-10T09:00:00Z", {
          related: ["docker_api-server"],
        }),
      ],
      emptyPrefs(),
      { workspaces: [W + "/registered"] },
    );
    expect(only.projects[0].children.map((c) => c.name)).toEqual([
      "registered",
    ]);
    expect(only.projects[0].nodes.map((n) => n.session.id)).toEqual([
      "codex:r",
    ]);
    // A registered folder whose only content is related sessions is dropped too,
    // unless the user pinned it.
    const withRelated = (prefs = emptyPrefs()) =>
      buildSidebar(
        [s("codex:r", W, "2026-11-10T09:00:00Z", { related: ["registered"] })],
        prefs,
        { workspaces: [W + "/registered"] },
      ).projects[0].children.map((c) => c.name);
    expect(withRelated()).toEqual([]);
    expect(
      withRelated(applyOp(emptyPrefs(), "pinWorkspace", W + "/registered")),
    ).toEqual(["registered"]);
  });

  it("finds sessions in nested subprojects and by related project name", () => {
    const deep = buildSidebar(all, emptyPrefs(), { query: "k2" });
    expect(deep.projects.map((p) => p.name)).toEqual(["example.com"]);
    expect(deep.projects[0].nodes).toEqual([]);
    expect(
      deep.projects[0].children[0].children[0].nodes.map((n) => n.session.id),
    ).toEqual(["codex:k2"]);
    const rel = buildSidebar(all, emptyPrefs(), { query: "api-ctl" });
    expect(rel.projects[0].nodes.map((n) => n.session.id)).toEqual([
      "codex:root1",
    ]);
  });

  it("sorts pinned child projects first among siblings", () => {
    const p = applyOp(emptyPrefs(), "pinWorkspace", W + "/api-ctl");
    expect(
      buildSidebar(all, p).projects[0].children.map((c) => c.name),
    ).toEqual(["api-ctl", "api-server"]);
  });
});

describe("implicit folders", () => {
  it("groups sibling run directories under their shared prefix", () => {
    const W = "/w/example.com";
    const runs = ["lamp", "snow", "timber"].map((n, i) =>
      s(
        "codex:" + n,
        `${W}/game-demo/build/s21-imagegen/${n}/attempt-01`,
        `2026-11-0${i + 1}T00:00:00Z`,
      ),
    );
    const m = buildSidebar(
      [
        s("codex:root", W, "2026-11-10T00:00:00Z"),
        s("codex:solo", `${W}/tools/x`, "2026-11-01T00:00:00Z"),
        ...runs,
      ],
      emptyPrefs(),
    );
    const site = m.projects[0];
    expect(site.children.map((c) => c.name)).toEqual([
      "game-demo/build/s21-imagegen",
      "tools/x",
    ]);
    const group = site.children[0];
    expect(group.total).toBe(3);
    expect(group.children.map((c) => c.name)).toEqual([
      "timber/attempt-01",
      "snow/attempt-01",
      "lamp/attempt-01",
    ]);
  });
});

describe("unified ordering", () => {
  const W = "/w/app";
  const list = [
    s("codex:old", W, "2026-11-01T00:00:00Z"),
    s("codex:new", W, "2026-11-10T00:00:00Z"),
    s("codex:mid", W, "2026-11-05T00:00:00Z"),
    s("codex:busy-parent", W, "2026-10-01T00:00:00Z"),
    s("codex:kid", W, "2026-11-09T00:00:00Z", {
      parentId: "codex:busy-parent",
    }),
    s("codex:f1", W + "/folder-a", "2026-11-06T00:00:00Z"),
    s("codex:f2", W + "/folder-b", "2026-10-15T00:00:00Z"),
  ];
  const labels = (p: Project) =>
    p.entries.map((e) =>
      e.kind === "project" ? "dir:" + e.project.name : e.node.session.id,
    );

  it("lists folders before sessions, each by most recent activity", () => {
    const app = buildSidebar(list, emptyPrefs()).projects[0];
    expect(labels(app)).toEqual([
      "dir:folder-a",
      "dir:folder-b",
      "codex:new",
      "codex:busy-parent",
      "codex:mid",
      "codex:old",
    ]);
    expect(app.latest).toBe("2026-11-10T00:00:00Z");
  });

  it("keeps pinned folders first", () => {
    const p = applyOp(emptyPrefs(), "pinWorkspace", W + "/folder-b");
    expect(labels(buildSidebar(list, p).projects[0]).slice(0, 3)).toEqual([
      "dir:folder-b",
      "dir:folder-a",
      "codex:new",
    ]);
  });

  it("keeps the Related list on folders that have their own sessions", () => {
    const m = buildSidebar(
      [
        ...list,
        s("codex:x", W, "2026-11-08T00:00:00Z", { related: ["folder-a"] }),
      ],
      emptyPrefs(),
    );
    const a = m.projects[0].children.find((c) => c.name === "folder-a")!;
    expect(a.related.map((n) => n.session.id)).toEqual(["codex:x"]);
  });
});

describe("assistants", () => {
  it("lists sessions in the assistants folder apart from projects", () => {
    const list = [
      s("claude:m1", "/home/u/assistants/main", "2026-11-19T09:00:00Z"),
      s("claude:m2", "/home/u/assistants/main", "2026-11-19T10:00:00Z", {
        status: "running",
      }),
      s("codex:r", "/home/u/assistants/report", "2026-11-18T10:00:00Z"),
      s("claude:p", "/w/app", "2026-11-19T08:00:00Z"),
    ];
    const model = buildSidebar(list, emptyPrefs(), {
      assistantRoot: "/home/u/assistants/",
      workspaces: ["/w/app", "/home/u/assistants/main"],
    });
    expect(model.assistants.map((n) => n.session.id)).toEqual([
      "claude:m2",
      "claude:m1",
      "codex:r",
    ]);
    expect(model.projects.map((p) => p.path)).toEqual(["/w/app"]);
    // A running assistant session is listed under its assistant only.
    expect(model.active.map((n) => n.session.id)).not.toContain("claude:m2");
    // Without the folder they are projects like any other.
    expect(buildSidebar(list, emptyPrefs()).assistants).toEqual([]);
  });
});

describe("listedByDefault", () => {
  it("leaves out hidden and archived sessions and their subsessions", () => {
    const list = [
      s("claude:a", "/w", "2026-01-01T00:00:00Z", { attention: "question" }),
      s("codex:b", "/w", "2026-01-01T00:00:00Z", {
        attention: "question",
        archived: true,
      }),
      s("claude:c", "/w", "2026-01-01T00:00:00Z", { attention: "approval" }),
      s("claude:c:agent-1", "/w", "2026-01-01T00:00:00Z", {
        parentId: "claude:c",
        attention: "approval",
      }),
      s("claude:d:agent-1", "/w", "2026-01-01T00:00:00Z", {
        parentId: "claude:gone",
      }),
    ];
    const prefs = { ...emptyPrefs(), hidden: ["claude:c"] };
    expect(listedByDefault(list, prefs).map((x) => x.id)).toEqual([
      "claude:a",
      "claude:d:agent-1",
    ]);
  });
});

describe("a folder whose sessions are all hidden or archived", () => {
  const list = [
    s("claude:p", "/w/pinry", "2026-11-23T10:00:00Z"),
    s("codex:q", "/w/old", "2026-11-20T10:00:00Z", { archived: true }),
    s("claude:r", "/w", "2026-11-19T10:00:00Z"),
    s("codex:t", "/w/app/tool", "2026-11-18T10:00:00Z"),
  ];
  // The server names every session's folder, hidden or archived ones too.
  const workspaces = ["/w", "/w/pinry", "/w/old", "/w/app/tool", "/z/empty"];
  const prefs = { ...emptyPrefs(), hidden: ["claude:p", "claude:r"] };
  const names = (ps: Project[]): string[] =>
    ps.flatMap((p) => [
      p.name,
      ...names(p.children).map((n) => p.name + ">" + n),
    ]);

  it("leaves Projects with them", () => {
    const m = buildSidebar(list, prefs, { workspaces });
    // /w keeps its visible folder; a root without sessions stays.
    expect(names(m.projects)).toEqual(["w", "w>app/tool", "empty"]);
  });
  it("comes back when they are shown, or when it is pinned", () => {
    const shown = buildSidebar(list, prefs, {
      workspaces,
      showHidden: true,
      showArchived: true,
    });
    expect(names(shown.projects)).toContain("w>pinry");
    expect(names(shown.projects)).toContain("w>old");
    const pinned = buildSidebar(
      list,
      { ...prefs, pinnedWorkspaces: ["/w/pinry"] },
      { workspaces },
    );
    expect(names(pinned.projects)).toContain("w>pinry");
  });
});

describe("the sessions waiting at an assistant", () => {
  const at = "/home/u/assistants/mail";
  const s = (id: string, over: Record<string, unknown> = {}) =>
    ({ id, cwd: at, ...over }) as unknown as Session;
  it("lists its own and its subsessions' that need the user", () => {
    const listed = [
      s("a", { attention: "question" }),
      s("b"),
      s("c"),
      s("c1", { parentId: "c", cwd: "/elsewhere", attention: "approval" }),
      s("d", { cwd: "/other", attention: "question" }),
      s("e", { attention: "unknown" }),
    ];
    expect(waitingAt(listed, at).map((x) => x.id)).toEqual(["a", "c1"]);
  });
  it("leaves out what the sidebar does not list", () => {
    const all = [
      s("a", { attention: "question", archived: true }),
      s("b", { attention: "question" }),
    ];
    const prefs = { ...emptyPrefs(), hidden: ["b"] };
    expect(waitingAt(listedByDefault(all, prefs), at)).toEqual([]);
  });
});

describe("the sessions an assistant's card names", () => {
  const at = "/home/u/assistants/mail";
  const s = (id: string, over: Record<string, unknown> = {}) =>
    ({
      id,
      cwd: at,
      title: id,
      attention: "question",
      ...over,
    }) as unknown as Session;
  it("titles them as the sidebar does and leaves out the open one", () => {
    const prefs = { ...emptyPrefs(), aliases: { a: "Renamed" } };
    expect(
      waitingCard([s("a"), s("b"), s("c")], prefs, at, "b").map((x) => x.title),
    ).toEqual(["Renamed", "c"]);
  });
});

it("offers Delete for every agent, but not for a Claude subagent alone", () => {
  for (const agent of ["claude", "codex", "agy", "dsh"] as const)
    expect(deletable({ agent })).toBe(true);
  expect(deletable({ agent: "claude", parentId: "claude:a" })).toBe(false);
});

describe("Later", () => {
  const later = (...ids: string[]) =>
    ids.reduce((p, id) => applyOp(p, "saveLater", id), emptyPrefs());
  const ids = (l: { session: Session }[]) => l.map((n) => n.session.id);

  it("excludes Pinned and Hidden, as on the server", () => {
    let p = applyOp(emptyPrefs(), "pinSession", "codex:a");
    p = applyOp(applyOp(p, "saveLater", "codex:a"), "saveLater", "codex:a");
    expect(p).toMatchObject({ pinnedSessions: [], later: ["codex:a"] });
    p = applyOp(p, "pinSession", "codex:a");
    expect(p).toMatchObject({ pinnedSessions: ["codex:a"], later: [] });
    p = applyOp(applyOp(p, "saveLater", "codex:a"), "hide", "codex:a");
    expect(p).toMatchObject({ later: [], hidden: ["codex:a"] });
    p = applyOp(p, "saveLater", "codex:a");
    expect(p).toMatchObject({ later: ["codex:a"], hidden: [] });
    expect(applyOp(p, "unsaveLater", "codex:a")).toEqual(emptyPrefs());
  });

  it("lists the last one put there first; they stay in their project", () => {
    const m = buildSidebar(sessions, later("codex:d", "codex:gone", "codex:a"));
    expect(ids(m.other.later)).toEqual(["codex:a", "codex:d"]);
    expect(ids(m.other.later[0].children)).toEqual(["codex:a1"]);
    expect(ids(m.projects[0].nodes)).toContain("codex:a");
    // A subsession is listed alone, but under its parent if that is there.
    const both = later("codex:a", "codex:a1");
    const list = (p = both) => buildSidebar(sessions, p).other.later;
    expect(ids(list())).toEqual(["codex:a"]);
    expect(ids(list()[0].children)).toEqual(["codex:a1"]);
    expect(ids(list(later("codex:a1")))).toEqual(["codex:a1"]);
    // Records that name each other as parents do not hang the page.
    const loop = [
      s("codex:x", "/w", "", { parentId: "codex:y" }),
      s("codex:y", "/w", "", { parentId: "codex:z" }),
      s("codex:z", "/w", "", { parentId: "codex:y" }),
    ];
    expect(ids(buildSidebar(loop, later("codex:x")).other.later)).toEqual([
      "codex:x",
    ]);
  });

  it("takes sessions out of the other groups of Other", () => {
    const list = [
      s("codex:chat", "/h", "2026-11-03T10:00:00Z", { origin: "chat" }),
      s("codex:run", "/h", "2026-11-02T10:00:00Z", { origin: "automation" }),
      s("codex:tmp", "/tmp/x", "2026-11-01T10:00:00Z", { origin: "temporary" }),
    ];
    const { other } = buildSidebar(list, later(...list.map((x) => x.id)));
    expect(ids(other.later)).toEqual(["codex:tmp", "codex:run", "codex:chat"]);
    expect([other.chats, other.automated, other.temporary]).toEqual([
      [],
      [],
      [],
    ]);
  });

  it("is searched, and leaves out archived sessions unless shown", () => {
    const p = later("codex:d", "codex:a");
    const search = (query: string) =>
      ids(buildSidebar(sessions, p, { query }).other.later);
    expect(search("billing")).toEqual(["codex:d"]);
    // A match among the subsessions keeps their parent.
    expect(search("explore")).toEqual(["codex:a"]);
    const list = sessions.map((x) =>
      x.id === "codex:d" ? { ...x, archived: true } : x,
    );
    expect(ids(buildSidebar(list, p).other.later)).toEqual(["codex:a"]);
    expect(
      ids(buildSidebar(list, p, { showArchived: true }).other.later),
    ).toEqual(["codex:a", "codex:d"]);
  });

  it("is in Active too only while something happens in it", () => {
    const active = (extra: Partial<Session>) =>
      ids(
        buildSidebar(
          [s("codex:l", "/w/app", "2026-11-10T10:00:00Z", extra)],
          later("codex:l"),
        ).active,
      );
    for (const status of [
      "running",
      "waiting",
      "starting",
      "external_running",
      "error",
    ])
      expect(active({ status }), status).toEqual(["codex:l"]);
    expect(active({ attention: "question" })).toEqual(["codex:l"]);
    expect(active({ status: "idle", background: 1 })).toEqual(["codex:l"]);
    for (const status of ["idle", "external", "sleeping", "stopped"])
      expect(active({ status }), status).toEqual([]);
    // A subagent at work brings its resting parent.
    const m = buildSidebar(
      [
        s("codex:l", "/w/app", "2026-11-10T10:00:00Z", { status: "idle" }),
        s("codex:k", "/w/app", "2026-11-10T10:00:00Z", {
          status: "running",
          parentId: "codex:l",
        }),
      ],
      later("codex:l"),
    );
    expect(ids(m.active)).toEqual(["codex:l"]);
  });
});

describe("sessions where something happens", () => {
  const ids = (l: { session: Session }[]) => l.map((n) => n.session.id);
  const list = (over: Partial<Session> = {}) => [
    s("codex:new", "/w", "2026-01-09", over),
    s("codex:kid", "/w", "2026-01-01", {
      ...over,
      parentId: "codex:parent",
      status: "running",
    }),
    s("codex:parent", "/w", "2026-01-02", over),
    s("codex:loaded", "/w", "2026-01-08", { ...over, status: "idle" }),
    s("codex:asks", "/w", "2026-01-01", { ...over, attention: "question" }),
    s("codex:bg", "/w", "2026-01-03", {
      ...over,
      status: "idle",
      background: 1,
    }),
  ];
  const first = ["codex:asks", "codex:bg", "codex:parent"];
  const byTime = [...first, "codex:new", "codex:loaded"];

  it("lead in a project, in Other and at an assistant", () => {
    // In a project a parent is as recent as its newest subsession.
    expect(ids(buildSidebar(list(), emptyPrefs()).projects[0].nodes)).toEqual(
      byTime,
    );
    const m = buildSidebar(list({ origin: "chat" }), emptyPrefs());
    expect(ids(m.other.chats)).toEqual(byTime);
    const a = buildSidebar(list(), emptyPrefs(), { assistantRoot: "/w" });
    expect(ids(a.assistants)).toEqual(byTime);
  });

  it("lead in Pinned and in Later, which keeps the user's order otherwise", () => {
    const put = (op: "pinSession" | "saveLater") =>
      ["loaded", "new", "parent", "asks"].reduce(
        (p, id) => applyOp(p, op, "codex:" + id),
        emptyPrefs(),
      );
    // The newest activity first, whichever was pinned first.
    expect(ids(buildSidebar(list(), put("pinSession")).pinned)).toEqual([
      "codex:asks",
      "codex:parent",
      "codex:new",
      "codex:loaded",
    ]);
    expect(ids(buildSidebar(list(), put("saveLater")).other.later)).toEqual([
      "codex:asks",
      "codex:parent",
      "codex:new",
      "codex:loaded",
    ]);
  });

  it("lead in Active, and among the subsessions in every list", () => {
    const m = buildSidebar(list(), emptyPrefs());
    expect(ids(m.active)).toEqual([
      "codex:asks",
      "codex:bg",
      "codex:parent",
      "codex:loaded",
    ]);
    const family = [
      s("codex:p", "/w", "2026-01-01"),
      s("codex:done", "/w", "2026-01-09", { parentId: "codex:p" }),
      s("codex:busy", "/w", "2026-01-02", {
        parentId: "codex:p",
        status: "running",
      }),
    ];
    const kids = (op: "pinSession" | "saveLater") =>
      buildSidebar(family, applyOp(emptyPrefs(), op, "codex:p"));
    const want = ["codex:busy", "codex:done"];
    expect(ids(kids("pinSession").pinned[0].children)).toEqual(want);
    expect(ids(kids("saveLater").other.later[0].children)).toEqual(want);
    expect(ids(kids("saveLater").projects[0].nodes[0].children)).toEqual(want);
  });

  it("lead among a project's related sessions, listed without children", () => {
    const at = (id: string, updated: string, over: Partial<Session> = {}) =>
      s(id, "/w", updated, { related: ["api"], ...over });
    const m = buildSidebar(
      [
        at("codex:new", "2026-01-09"),
        at("codex:old", "2026-01-01"),
        s("codex:k", "/w", "2026-01-01", {
          parentId: "codex:old",
          attention: "approval",
        }),
        s("codex:own", "/w/api", "2026-01-01"),
      ],
      emptyPrefs(),
    );
    const api = m.projects[0].children[0];
    expect(ids(api.related)).toEqual(["codex:old", "codex:new"]);
    expect(api.related[0].children).toEqual([]);
  });

  it("go by the newest of a session and its subsessions in Other", () => {
    const m = buildSidebar(
      [
        s("codex:p", "/h", "2026-01-01", { origin: "chat" }),
        s("codex:k", "/h", "2026-01-03", { parentId: "codex:p" }),
        s("codex:q", "/h", "2026-01-02", { origin: "chat" }),
      ],
      emptyPrefs(),
    );
    expect(ids(m.other.chats)).toEqual(["codex:p", "codex:q"]);
  });

  it("pins assistants apart from sessions and projects", () => {
    const p = applyOp(emptyPrefs(), "pinAssistant", "mail");
    expect(p).toEqual({ ...emptyPrefs(), pinnedAssistants: ["mail"] });
    expect(applyOp(p, "unpinAssistant", "mail")).toEqual(emptyPrefs());
  });
});
