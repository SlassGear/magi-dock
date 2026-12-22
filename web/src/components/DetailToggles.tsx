import { ListCollapse, ListTree } from "lucide-react";
import { usePreferences, type Preferences } from "../composer/suggestion";

// Whether a conversation shows the work behind each reply, for the
// assistants' sessions and for the others (transcript/details.ts). Until the
// server says, what it starts with.
export const showsDetails = (prefs: Preferences | null, assistant: boolean) =>
  assistant
    ? (prefs?.assistantDetails ?? false)
    : (prefs?.sessionDetails ?? true);

export function DetailToggles() {
  const { prefs, error, update } = usePreferences();
  const row = (label: string, assistant: boolean) => {
    const on = showsDetails(prefs, assistant);
    return (
      <button
        type="button"
        className="notify-toggle"
        role="switch"
        aria-checked={on}
        disabled={!prefs}
        title="Thinking, tool calls and what is said on the way. Off, they fold into one row that shows the progress; click it to open them."
        onClick={() =>
          void update(
            assistant ? { assistantDetails: !on } : { sessionDetails: !on },
          )
        }
      >
        {on ? <ListTree size={14} /> : <ListCollapse size={14} />}
        <span className="notify-text">
          <span>{label}</span>
          <small>
            {error ||
              (!prefs
                ? "Loading…"
                : on
                  ? "Thinking and tools shown"
                  : "Folded behind each reply")}
          </small>
        </span>
        <span className="notify-state">{on ? "On" : "Off"}</span>
      </button>
    );
  };
  return (
    <>
      {row("Assistant details", true)}
      {row("Session details", false)}
    </>
  );
}
