import { describe, expect, it } from "vitest";
import { renderToStaticMarkup } from "react-dom/server";
import { freshRoute } from "./commands";
import { TodoPanel } from "./TodoPanel";
import { teamSteps } from "./team";

const board = [
  { id: "task-1", subject: "Read", status: "completed", owner: "lead" },
  {
    id: "task-2",
    subject: "Fix",
    status: "in_progress",
    owner: "tester",
    session: "dsh:c1",
    overlaps: ['overlaps with "Write"'],
  },
  { id: "task-3", subject: "Write", status: "pending", waitsFor: ["Fix"] },
];

describe("a DSH agent team", () => {
  it("shows its tasks as todos, with who has them and what they wait for", () => {
    const html = renderToStaticMarkup(
      <TodoPanel title="Team tasks" steps={teamSteps(board)} busy={false} />,
    );
    expect(html).toContain("Team tasks 1/3");
    expect(html).toMatch(/<button[^>]*>tester<\/button>/);
    expect(html).not.toMatch(/<button[^>]*>lead<\/button>/);
    expect(html).toContain("waits for Fix");
    expect(html).toContain("overlaps with &quot;Write&quot;");
  });
  it("shows nothing without tasks, and plain todos as before", () => {
    expect(
      renderToStaticMarkup(<TodoPanel steps={teamSteps(undefined)} busy />),
    ).toBe("");
    const html = renderToStaticMarkup(
      <TodoPanel steps={[{ text: "One", status: "pending" }]} busy />,
    );
    expect(html).toContain("Todos 0/1");
    expect(html).not.toContain("step-who");
  });
  it("starts from the new session box", () => {
    const catalog = {
      skills: [],
      commands: [
        {
          name: "team",
          kind: "command" as const,
          source: "workbench" as const,
          fresh: "option" as const,
        },
      ],
    };
    const go = (t: string) =>
      freshRoute(t, catalog, "dsh", { mode: "plan" }, true);
    expect(go("/team fix it")).toEqual({
      kind: "options",
      options: { mode: "plan", team: "on" },
      text: "fix it",
    });
    expect(go("/team")).toMatchObject({ options: { team: "on" }, text: "" });
    expect(go("/team off")).toMatchObject({
      options: { team: "off" },
      text: "",
    });
  });
});
