import { describe, expect, it } from "vitest";
import { renderToStaticMarkup } from "react-dom/server";
import {
  backgroundable,
  changeable,
  clock,
  elapsed,
  memory,
  stoppable,
  summary,
  taskState,
  taskTitle,
  type BackgroundTask,
} from "./background";
import { StatusIcon } from "../components/AgentIcon";
import { applyEvents, emptyState } from "../transcript/reducer";

const now = Date.parse("2026-11-12T10:10:00Z");
const task = (extra: Partial<BackgroundTask>): BackgroundTask => ({
  id: "t1",
  source: "claude",
  kind: "shell",
  description: "npm run dev",
  status: "running",
  started: "2026-11-12T10:00:00Z",
  ...extra,
});

describe("background work", () => {
  it("sums it up in one line", () => {
    expect(summary([task({})], now)).toBe(
      "1 background task · npm run dev 10m 0s",
    );
    expect(
      summary(
        [
          task({}),
          task({ id: "t2", kind: "monitor", description: "watch CI" }),
          task({ id: "t3", status: "completed" }),
        ],
        now,
      ),
    ).toBe("2 background tasks · npm run dev 10m 0s");
    expect(summary([task({ status: "completed" })], now)).toBe(
      "Background shell done",
    );
    expect(summary([], now)).toBe("");
  });

  it("tells DSH's scheduled tasks, also paused ones", () => {
    const at = task({
      source: "dsh",
      kind: "schedule",
      description: "Nightly check",
      status: "scheduled",
      next: "2026-11-14T08:00:00Z",
    });
    const paused = { ...at, id: "t2", status: "paused", next: undefined };
    expect(changeable(at)).toBe(true);
    expect(changeable({ ...at, source: "claude" })).toBe(false);
    expect(stoppable(at)).toBe(false);
    expect(taskState(paused)).toBe("paused");
    expect(summary([at, paused], now)).toContain("1 scheduled task · Nightly");
    expect(summary([paused], now)).toBe(
      "Scheduled task paused · Nightly check",
    );
    expect(summary([paused, { ...paused, id: "t3" }], now)).toBe(
      "2 scheduled tasks paused",
    );
  });

  it("names the day only when it is not today", () => {
    const at = new Date(2026, 10, 14, 8, 30);
    const day = at.toLocaleDateString([], { month: "short", day: "numeric" });
    expect(clock(at.toISOString(), new Date(2026, 10, 14, 1))).not.toContain(
      day,
    );
    expect(clock(at.toISOString(), new Date(2026, 10, 13, 23))).toContain(day);
  });

  it("shows progress while running and the end after", () => {
    expect(taskState(task({ progress: "12 tool uses · Grep" }))).toBe(
      "12 tool uses · Grep",
    );
    expect(
      taskState(
        task({ source: "codex", kind: "terminal", cpu: 3.4, rssKb: 51200 }),
      ),
    ).toBe("3% CPU · 50 MB");
    expect(taskState(task({}))).toBe("running");
    expect(taskState(task({ status: "failed" }))).toBe("failed");
    expect(memory(2 * 1024 * 1024)).toBe("2.0 GB");
    expect(
      elapsed(
        task({ status: "completed", ended: "2026-11-12T10:00:08Z" }),
        now,
      ),
    ).toBe("8s");
  });

  it("shows Codex subagents as agents, as Claude's", () => {
    const codex = task({
      id: "agent:kid",
      source: "codex",
      kind: "agent",
      description: "placement review · gpt-6.2",
      progress: "rg -n spawn",
      session: "codex:kid",
    });
    expect(taskTitle(codex)).toBe("placement review · gpt-6.2");
    expect(taskState(codex)).toBe("rg -n spawn");
    expect(summary([codex], now)).toContain("1 background task");
    expect(stoppable(codex)).toBe(true);
    // Stop only where it can stop, and only while it runs.
    expect(stoppable({ ...codex, noStop: true })).toBe(false);
    expect(stoppable({ ...codex, status: "completed" })).toBe(false);
  });

  it("names Codex terminals by the command typed", () => {
    expect(
      taskTitle(
        task({
          kind: "terminal",
          description: `/usr/bin/zsh -lc "python3 -m http.server"`,
        }),
      ),
    ).toBe("python3 -m http.server");
  });

  it("finds what a Claude turn waits on", () => {
    const blocks = [
      { key: "u1", kind: "user" },
      {
        key: "toolu_1",
        kind: "tool",
        tool: { name: "Bash", status: "running" },
      },
      {
        key: "toolu_2",
        kind: "tool",
        tool: { name: "Read", status: "running" },
      },
    ];
    expect(backgroundable(blocks)).toBe("toolu_1");
    expect(
      backgroundable([
        { key: "toolu_1", kind: "tool", tool: { name: "Bash", status: "ok" } },
      ]),
    ).toBeUndefined();
    // Only within the current turn.
    expect(
      backgroundable([
        {
          key: "toolu_1",
          kind: "tool",
          tool: { name: "Bash", status: "running" },
        },
        { key: "u2", kind: "user" },
      ]),
    ).toBeUndefined();
  });

  it("marks sessions with background work between turns", () => {
    const html = renderToStaticMarkup(
      <StatusIcon status="idle" background={2} />,
    );
    expect(html).toContain('aria-label="2 background tasks"');
    expect(html).toContain("bg-count");
    // A running turn with work in the background shows both, the turn's
    // mark last (at the column's edge); a request for the user wins.
    const both = renderToStaticMarkup(
      <StatusIcon status="running" background={2} />,
    );
    expect(both).toContain("px-chase");
    expect(both).toContain("status-icon background");
    expect(both).toContain('aria-label="Running · 2 background tasks"');
    expect(both.indexOf("bg-count")).toBeLessThan(both.indexOf("px-chase"));
    expect(renderToStaticMarkup(<StatusIcon status="running" />)).not.toContain(
      "background",
    );
    expect(
      renderToStaticMarkup(
        <StatusIcon status="idle" background={2} attention="approval" />,
      ),
    ).toContain("needs-you");
  });

  it("shows a failed task's notice in the warning color", () => {
    const s = applyEvents(
      emptyState(),
      [
        {
          seq: 1,
          session: "s",
          kind: "notice",
          time: "",
          data: { text: "Background shell failed: npm test", tone: "warn" },
        },
      ],
      { agent: "claude", history: false },
    );
    expect([...s.blocks.values()][0].tone).toBe("warn");
  });
});

describe("scheduled tasks", () => {
  const wake = task({
    id: "schedule:wakeup",
    kind: "schedule",
    description: "check the CI run",
    status: "scheduled",
    started: undefined,
    next: "2026-11-12T10:30:00Z",
  });
  const at = clock("2026-11-12T10:30:00Z");

  it("say when they run next, and are not running work", () => {
    expect(taskState(wake)).toBe(`next ${at}`);
    expect(taskState({ ...wake, next: undefined })).toBe("scheduled");
    expect(summary([wake], now)).toBe(
      `1 scheduled task · check the CI run · next ${at}`,
    );
    // Running work comes first in the summary.
    expect(summary([wake, task({})], now)).toMatch(/^1 background task/);
  });
});
