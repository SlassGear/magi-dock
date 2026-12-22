import { api } from "./api";

// Tells the workbench that a message is being written, so the engine is up
// when it is sent (docs/architecture.md#warm-start). Once a minute for the
// same engine: more often says nothing new, and an engine nobody writes to
// is put away.
const EVERY = 60_000;
let last = { key: "", at: 0 };

export function warm(
  agent: string,
  path: string,
  body?: unknown,
  now = Date.now(),
) {
  // Claude starts in an instant.
  if (agent !== "codex" && agent !== "agy") return;
  const key = path + JSON.stringify(body ?? "");
  if (last.key === key && now - last.at < EVERY) return;
  last = { key, at: now };
  // Sending says what is wrong, if something is.
  void api(path, "POST", body).catch(() => {});
}
