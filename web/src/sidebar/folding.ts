import { useState } from "react";
import { readKept, writeKept } from "../lib/stored";
import { LIST_SHOWN } from "./limit";

// What the user unfolded in the sidebar, kept in this browser: the rows that
// are closed at first (a session's subsessions, a project's related sessions,
// an assistant's sessions), and how far each list was opened with Show more.
// Sections, folders and the Other groups keep theirs in lib/stored.ts.
const ROWS = "workbench-rows";
const LIMITS = "workbench-limits";

export const keptOpen = (id: string): boolean => readKept(ROWS)[id] === true;

export const keepOpen = (id: string, open: boolean) =>
  writeKept(ROWS, id, open || undefined);

// The ids kept open that start with prefix, without it.
export const keptUnder = (prefix: string): string[] =>
  Object.keys(readKept(ROWS))
    .filter((id) => id.startsWith(prefix) && keptOpen(id))
    .map((id) => id.slice(prefix.length));

export const keptLimit = (id: string): number => {
  const n = readKept(LIMITS)[id];
  return Number.isSafeInteger(n) && (n as number) > LIST_SHOWN
    ? (n as number)
    : LIST_SHOWN;
};

export const keepLimit = (id: string, limit: number) =>
  writeKept(LIMITS, id, limit > LIST_SHOWN ? limit : undefined);

// A row's open state. show opens it without keeping that (it holds the open
// session, or a match); toggle is the user's click, which is kept, except
// while searching: the search opened it.
export function useKeptOpen(id: string, initial = false, searching = false) {
  const [open, show] = useState(() => initial || keptOpen(id));
  const toggle = () => {
    show(!open);
    if (!searching) keepOpen(id, !open);
  };
  return [open, show, toggle] as const;
}

// How many rows a list shows, as useState gives it.
export function useKeptLimit(id: string) {
  const [limit, set] = useState(() => keptLimit(id));
  const setLimit = (n: number) => {
    set(n);
    keepLimit(id, n);
  };
  return [limit, setLimit] as const;
}
