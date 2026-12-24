import type { Step } from "../transcript/model";

// A task a DSH agent team shares (internal/workbench/team.go).
export type TeamTask = {
  id: string;
  subject: string;
  status: string;
  owner?: string;
  session?: string;
  waitsFor?: string[];
  overlaps?: string[];
};

const STATUS: Record<string, Step["status"]> = {
  completed: "completed",
  in_progress: "in_progress",
};

// The board as rows of the todo list.
export const teamSteps = (tasks: TeamTask[] | undefined): Step[] =>
  (tasks ?? []).map((t) => ({
    text: t.subject,
    status: STATUS[t.status] ?? "pending",
    who: t.owner,
    session: t.session,
    waits: t.waitsFor?.length
      ? `waits for ${t.waitsFor.join(", ")}`
      : undefined,
    overlaps: t.overlaps?.length ? t.overlaps.join("\n") : undefined,
  }));
