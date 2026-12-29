import { describe, expect, it } from "vitest";
import {
  assistantOf,
  changeText,
  folderFor,
  latestFor,
  localeLanguage,
  MAIN_NAME,
  MAIN_STARTERS,
  groupRoutines,
  routinesOf,
  SET_UP_EVENT,
  setUpAssistants,
  type Assistant,
  type AssistantChange,
} from "./assistants";

describe("assistants", () => {
  it("names a folder as the server does", () => {
    expect(folderFor("Weekly Report!")).toBe("weekly-report");
    expect(folderFor("周报")).toBe("");
  });
  it("finds a session's assistant by the folder it started in", () => {
    const a = { dir: "main", path: "/a/main" } as Assistant;
    expect(assistantOf([a], "/a/main")).toBe(a);
    expect(assistantOf([a], "/a/main/sub")).toBeUndefined();
  });
});

describe("changes", () => {
  const base = {
    id: "c",
    assistant: "main",
    kind: "ingest",
    title: "Tea",
    started: "2026-11-19T09:00:00Z",
  } as const;
  it("says what a change did", () => {
    expect(changeText({ ...base, status: "running" })).toBe("Updating memory…");
    expect(
      changeText({ ...base, status: "done", files: ["a"], summary: "tea" }),
    ).toBe("Memory updated: tea");
    expect(changeText({ ...base, status: "done", files: [] })).toBe(
      "Nothing new to remember",
    );
    expect(changeText({ ...base, status: "failed", error: "exit 1" })).toBe(
      "Memory update failed: exit 1",
    );
    expect(
      changeText({ ...base, kind: "routine", title: "Mail", status: "undone" }),
    ).toBe("Undone");
  });
  it("finds a conversation's latest ingest", () => {
    const list: AssistantChange[] = [
      { ...base, id: "r", kind: "routine", status: "done", session: "s" },
      { ...base, id: "new", status: "done", session: "s" },
      { ...base, id: "old", status: "done", session: "s" },
    ];
    expect(latestFor(list, "s")?.id).toBe("new");
    expect(latestFor(list, "x")).toBeUndefined();
  });
});

describe("setting up", () => {
  it("asks the page to show the set-up dialog", () => {
    // Tests run without a DOM: an EventTarget stands in for the window.
    const g = globalThis as unknown as { window?: EventTarget };
    const before = g.window;
    g.window = new EventTarget();
    let asked = 0;
    g.window.addEventListener(SET_UP_EVENT, () => asked++);
    setUpAssistants();
    g.window = before;
    expect(asked).toBe(1);
    expect(MAIN_NAME).toBe("Moss");
  });
});

describe("quick start", () => {
  it("offers short, distinct starts for the personal assistant", () => {
    const labels = MAIN_STARTERS.map((s) => s.label);
    expect(new Set(labels).size).toBe(labels.length);
    for (const s of MAIN_STARTERS) {
      expect(s.label.length).toBeLessThanOrEqual(20);
      expect(!!s.action || s.text.trim() !== "").toBe(true);
    }
    expect(
      MAIN_STARTERS.find((s) => s.label === "Schedule a routine")?.action,
    ).toBe("routine");
    expect(labels).toContain("New assistant");
  });
});

describe("an assistant's routines", () => {
  it("are those in its file and those sent to it", () => {
    const list = [
      { id: "1", createdBy: "file:mail" },
      {
        id: "2",
        createdBy: "page",
        target: { kind: "assistant", assistant: "mail" },
      },
      {
        id: "3",
        createdBy: "page",
        target: { kind: "assistant", assistant: "main" },
      },
      { id: "4", createdBy: "file:main" },
      { id: "5", createdBy: "agent:x", target: { kind: "session" } },
    ];
    expect(routinesOf(list, "mail").map((r) => r.id)).toEqual(["1", "2"]);
  });
});

describe("routines by assistant", () => {
  it("groups by owner, Moss first and taking the rest", () => {
    const list = [
      { id: "1", createdBy: "file:mail" },
      { id: "2", createdBy: "page", target: { kind: "session" } },
      {
        id: "3",
        createdBy: "page",
        target: { kind: "assistant", assistant: "mail" },
      },
      { id: "4", createdBy: "agent:x" },
      { id: "5", createdBy: "file:gone" },
    ];
    const groups = groupRoutines(list, [
      { dir: "main", name: "Moss" },
      { dir: "mail", name: "Mail" },
    ]);
    expect(groups.map((g) => [g.name, g.items.map((r) => r.id)])).toEqual([
      ["Moss", ["2", "4"]],
      ["Mail", ["1", "3"]],
      ["gone", ["5"]],
    ]);
  });
});

describe("localeLanguage", () => {
  it("picks Chinese by script or region, English otherwise", () => {
    const cases: [string, string][] = [
      ["zh-CN", "zh-Hans"],
      ["zh", "zh-Hans"],
      ["zh-SG", "zh-Hans"],
      ["zh-TW", "zh-Hant"],
      ["zh-HK", "zh-Hant"],
      ["zh-Hant-CN", "zh-Hant"],
      ["en-US", "en"],
      ["ja", "en"],
      ["", "en"],
    ];
    for (const [locale, want] of cases)
      expect(localeLanguage(locale)).toBe(want);
  });
});
