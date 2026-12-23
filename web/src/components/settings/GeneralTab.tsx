import { Appearance } from "../Appearance";
import { DetailToggles } from "../DetailToggles";
import { KeepAwakeToggles } from "../KeepAwakeToggles";
import { NotifyToggle } from "../NotifyToggle";
import { SuggestToggle } from "../SuggestToggle";

// Preferences that apply at once: the same controls as the header's ⋯ menu.
export function GeneralTab() {
  return (
    <>
      <section className="settings-section">
        <h3>Appearance</h3>
        <p className="subtle">Remembered in this browser.</p>
        <Appearance />
      </section>
      <section className="settings-section">
        <h3>Conversation</h3>
        <p className="subtle">
          How much shows of what an agent does; click a folded row to open it.
          The same on every device.
        </p>
        <DetailToggles />
      </section>
      <section className="settings-section">
        <h3>Notifications and suggestions</h3>
        <NotifyToggle />
        <SuggestToggle />
      </section>
      <section className="settings-section">
        <h3>This computer</h3>
        <p className="subtle">
          The computer Magi Dock runs on, while it runs. Off by default.
        </p>
        <KeepAwakeToggles />
      </section>
    </>
  );
}
