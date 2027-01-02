import { ScanSearch } from "lucide-react";
import { usePreferences } from "../composer/suggestion";

// For Codex sessions set to GPT-6.3 Astra (server model_check.go).
export function ModelCheckToggle() {
  const { prefs, error, update } = usePreferences();
  const on = prefs?.modelCheck ?? false;
  return (
    <button
      type="button"
      className="notify-toggle"
      role="switch"
      aria-checked={on}
      disabled={!prefs}
      onClick={() => void update({ modelCheck: !on })}
    >
      <ScanSearch size={14} />
      <span className="notify-text">
        <span>Check GPT-6.3 Astra after compaction</span>
        <small className={error ? "awake-problem" : undefined}>
          {error ||
            (!prefs
              ? "Loading…"
              : "In every session set to GPT-6.3 Astra, once it is idle: asks GPT-6.2 Sol, then Astra again, which model it is. Two short turns in the conversation, from your quota.")}
        </small>
      </span>
      <span className="notify-state">{on ? "On" : "Off"}</span>
    </button>
  );
}
