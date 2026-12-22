import { useEffect, useState } from "react";
import { api } from "../lib/api";

export type EngineStart = {
  phase: string;
  mcpDone?: number;
  mcpTotal?: number;
  mcpWaiting?: string[];
};

// How far the engine of the session being created is. Asked for while the
// box waits, as the session has no id to follow yet.
export function useEngineStart(busy: boolean, agent: string, cwd: string) {
  const [start, setStart] = useState<EngineStart>({ phase: "" });
  useEffect(() => {
    if (!busy) return;
    let live = true;
    const ask = () =>
      api<EngineStart>(
        `engines/starting?agent=${encodeURIComponent(agent)}&cwd=${encodeURIComponent(cwd)}`,
      )
        .then((v) => live && setStart(v))
        .catch(() => {});
    const timer = setInterval(ask, 400);
    return () => {
      live = false;
      clearInterval(timer);
      setStart({ phase: "" });
    };
  }, [busy, agent, cwd]);
  return start;
}
