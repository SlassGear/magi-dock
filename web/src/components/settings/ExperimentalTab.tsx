import { ModelCheckToggle } from "../ModelCheckToggle";

// Features still being tried out; each is off until turned on.
export function ExperimentalTab() {
  return (
    <section className="settings-section">
      <h3>Codex</h3>
      <p className="subtle">
        Still being tried out, and may change. Off by default.
      </p>
      <ModelCheckToggle />
    </section>
  );
}
