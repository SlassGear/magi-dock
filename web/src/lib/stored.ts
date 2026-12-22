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
