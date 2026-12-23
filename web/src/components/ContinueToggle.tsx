import { Play } from "lucide-react";
import { usePreferences } from "../composer/suggestion";

// Settings → About, by the update it belongs to: sessions a restart for an
// update cut short are told to go on afterwards (server continue.go).
export function ContinueToggle() {
  const { prefs, error, update } = usePreferences();
  const on = prefs?.continueAfterUpdate ?? false;
  return (
    <button
      type="button"
      className="notify-toggle continue-toggle"
      role="switch"
      aria-checked={on}
      disabled={!prefs}
      onClick={() => void update({ continueAfterUpdate: !on })}
    >
      <Play size={14} />
      <span className="notify-text">
        <span>Continue sessions after an update</span>
        <small className={error ? "awake-problem" : undefined}>
          {error ||
            (!prefs
              ? "Loading…"
              : "Sessions that were working, waiting for you or running background tasks are told to go on after the restart. Uses your agents' quota.")}
        </small>
      </span>
      <span className="notify-state">{on ? "On" : "Off"}</span>
    </button>
  );
}
