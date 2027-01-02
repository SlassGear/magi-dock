import { storageKey } from "./base";

// What the user opened and closed in a list, kept in this browser by key.
export const readStored = (key: string): Record<string, boolean> => {
  try {
    return JSON.parse(localStorage.getItem(storageKey(key)) || "{}");
  } catch {
    return {};
  }
};

export const writeStored = (key: string, k: string, v: boolean) => {
  try {
    const stored = readStored(key);
    stored[k] = v;
    localStorage.setItem(storageKey(key), JSON.stringify(stored));
  } catch {}
};

// How many entries writeKept holds: lists keyed by session would otherwise
// grow with every one ever opened.
export const STORED_MAX = 200;

// The last text read of each key and what it held: hundreds of rows read the
// same one as they mount.
const parsed = new Map<string, { raw: string; value: object }>();

// Entries of any value, kept in this browser by key; the caller checks what
// each one holds. Not to be changed in place.
export const readKept = (key: string): Readonly<Record<string, unknown>> => {
  try {
    const raw = localStorage.getItem(storageKey(key)) || "{}";
    const last = parsed.get(key);
    if (last?.raw === raw) return last.value as Record<string, unknown>;
    const v = JSON.parse(raw);
    const value = v && typeof v === "object" && !Array.isArray(v) ? v : {};
    parsed.set(key, { raw, value });
    return value;
  } catch {
    return {};
  }
};

// Keeps an entry, or with undefined (its default) drops it. Past STORED_MAX
// those written longest ago go.
export const writeKept = (key: string, k: string, v: unknown) => {
  try {
    const entries = Object.entries(readKept(key)).filter(([id]) => id !== k);
    if (v !== undefined) entries.push([k, v]);
    localStorage.setItem(
      storageKey(key),
      JSON.stringify(Object.fromEntries(entries.slice(-STORED_MAX))),
    );
  } catch {}
};
