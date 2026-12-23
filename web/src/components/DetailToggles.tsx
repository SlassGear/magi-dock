import { usePreferences, type Preferences } from "../composer/suggestion";
import type { Detail } from "../transcript/details";
import { Choice } from "./Choice";

// How much a conversation shows, for the assistants' sessions and for the
// others (transcript/details.ts). Until the server says, what it starts with.
export const detailOf = (
  prefs: Preferences | null,
  assistant: boolean,
): Detail =>
  (assistant ? prefs?.assistantDetail : prefs?.sessionDetail) ?? "messages";

const LEVELS: [Detail, string][] = [
  ["replies", "Replies"],
  ["messages", "Messages"],
  ["everything", "Everything"],
];
const SHOWS: Record<Detail, string> = {
  replies: "Only the last reply; the work before it folded",
  messages: "All the agent says; thinking and tools folded",
  everything: "Thinking and tools too",
};

export function DetailToggles() {
  const { prefs, error, update } = usePreferences();
  const row = (label: string, assistant: boolean) => {
    const level = detailOf(prefs, assistant);
    return (
      <div className="detail-level">
        <span className="notify-text">
          <span>{label}</span>
          <small>{error || (prefs ? SHOWS[level] : "Loading…")}</small>
        </span>
        <Choice
          label={`Details in ${label.toLowerCase()}`}
          value={level}
          options={LEVELS}
          disabled={!prefs}
          onChange={(v) =>
            void update(
              assistant ? { assistantDetail: v } : { sessionDetail: v },
            )
          }
        />
      </div>
    );
  };
  return (
    <>
      {row("Assistants", true)}
      {row("Other sessions", false)}
    </>
  );
}
