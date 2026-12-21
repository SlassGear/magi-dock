// Messages agents send each other (docs/architecture.md#agent-messages), as the receiver gets them:
// "[From another session: <who> · message <id>( · now)]" and
// "[Reply from <who> · session <id> · to your message <id>( · automatic)]".
// Older transcripts may also say " · reply expected". The page shows who
// and a link instead of the header and the workbench's note.

export type AgentLabel = {
  kind: "from" | "reply";
  who: string;
  message: string;
  // Sent into the receiver's running turn.
  now: boolean;
  // The receiver's last words, forwarded because it never replied.
  auto: boolean;
  rest: string;
};

const FROM =
  /^\[From another session: (.+?) · message (m-[0-9a-z]+)(?: · reply expected)?( · now)?\]\n\n([\s\S]*)$/;
const REPLY =
  /^\[Reply from (.+?) · session \S+ · to your message (m-[0-9a-z]+)( · automatic)?\]\n\n([\s\S]*)$/;
// "(Workbench: …)" in sessions from before the Magi Dock rename.
const NOTE = /\n\n\((?:Magi Dock|Workbench): [^\n]*\)\s*$/;

export function agentLabel(text: string): AgentLabel | null {
  const f = FROM.exec(text);
  if (f)
    return {
      kind: "from",
      who: f[1],
      message: f[2],
      now: !!f[3],
      auto: false,
      rest: f[4].replace(NOTE, ""),
    };
  const r = REPLY.exec(text);
  if (r)
    return {
      kind: "reply",
      who: r[1],
      message: r[2],
      now: false,
      auto: !!r[3],
      rest: r[3] ? r[4].replace(NOTE, "") : r[4],
    };
  return null;
}
