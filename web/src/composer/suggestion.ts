import { useEffect, useState } from "react";
import { api } from "../lib/api";
import type { Detail } from "../transcript/details";

// After a turn, the composer offers what the user would likely type next
// (the server's telemetry "suggestion"; Claude Code makes it, Codex has none
// yet), as Claude Code's own prompt does: in grey in the empty prompt, Tab
// fills it in, Enter then sends it.

// The suggestion the composer shows now, if any: only in an empty prompt,
// between turns, in a session the page can write to, with no "/" menu open.
export function shownSuggestion(v: {
  suggestion?: string;
  prompt: string;
  running: boolean;
  blocked: boolean;
}): string | null {
  const text = v.suggestion?.trim();
  if (!text || v.prompt !== "" || v.running || v.blocked) return null;
  return text;
}

// How the computer the workbench runs on holds a keep-awake switch now
// (server keepawake.go): held and by what, or why it could not be.
export type AwakeItem = { on: boolean; via?: string; error?: string };

export type Preferences = {
  suggestions: boolean;
  preventSleep?: boolean;
  preventLock?: boolean;
  // Tell the sessions an update cut short to go on.
  continueAfterUpdate?: boolean;
  // After a compaction, check the model of sessions set to GPT-6.3 Astra.
  modelCheck?: boolean;
  // How much of the work behind each reply shows, in the assistants'
  // sessions and in the others.
  assistantDetail?: Detail;
  sessionDetail?: Detail;
  // Read only: the server's answer, never sent.
  awake?: { sleep: AwakeItem; lock: AwakeItem };
};

// What one place read or changed is every place's on the page.
const CHANGED = "workbench:preferences";

// The workbench's own settings, for every session and page: read again when
// the page comes back into view, for a change made on another device.
export function usePreferences(enabled = true) {
  const [prefs, setPrefs] = useState<Preferences | null>(null);
  const [error, setError] = useState("");
  useEffect(() => {
    if (!enabled) return;
    let live = true;
    const load = () =>
      api<Preferences>("preferences")
        .then((v) => live && setPrefs(v))
        .catch((e) => live && setError(e.message));
    const changed = ((e: CustomEvent<Preferences>) =>
      setPrefs(e.detail)) as EventListener;
    const visible = () =>
      void (document.visibilityState === "visible" && load());
    void load();
    window.addEventListener(CHANGED, changed);
    document.addEventListener("visibilitychange", visible);
    return () => {
      live = false;
      window.removeEventListener(CHANGED, changed);
      document.removeEventListener("visibilitychange", visible);
    };
  }, [enabled]);
  const update = async (next: Partial<Preferences>) => {
    setError("");
    try {
      const detail = await api<Preferences>("preferences", "PATCH", next);
      setPrefs(detail);
      window.dispatchEvent(new CustomEvent(CHANGED, { detail }));
    } catch (e) {
      setError((e as Error).message);
    }
  };
  return { prefs, error, update };
}
