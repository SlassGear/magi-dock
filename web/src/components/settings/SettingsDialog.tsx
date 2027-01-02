import { useEffect, useState } from "react";
import { X } from "lucide-react";
import { Dialog, DialogContent, DialogTitle } from "../ui/dialog";
import { AccessTab } from "./AccessTab";
import { AboutTab } from "./AboutTab";
import { AgentsTab } from "./AgentsTab";
import { ExperimentalTab } from "./ExperimentalTab";
import { GeneralTab } from "./GeneralTab";
import { RoutinesTab } from "./RoutinesTab";
import { AssistantsTab } from "../../assistants/lazy";
import { openSessionLater, type Assistants } from "../../lib/assistants";
import { UsageTab } from "./UsageTab";
import type { Draft } from "../../routines/when";
import { storageKey } from "../../lib/base";

export type SettingsTab =
  | "general"
  | "agents"
  | "assistants"
  | "routines"
  | "usage"
  | "access"
  | "experimental"
  | "about";
export const TABS: { id: SettingsTab; label: string }[] = [
  { id: "general", label: "General" },
  { id: "agents", label: "Agents" },
  { id: "assistants", label: "Assistants" },
  { id: "routines", label: "Routines" },
  { id: "usage", label: "Usage" },
  { id: "access", label: "Access & security" },
  { id: "experimental", label: "Experimental" },
  { id: "about", label: "About" },
];
// Tabs with unsaved changes.
export type Dirty = Partial<Record<SettingsTab, boolean>>;
const KEY = "workbench:settings-tab";

function storedTab(): SettingsTab {
  try {
    const v = localStorage.getItem(storageKey(KEY));
    if (TABS.some((t) => t.id === v)) return v as SettingsTab;
  } catch {
    // Private windows and blocked storage: the first tab.
  }
  return "general";
}

// The tab bar: arrow keys move between tabs, as in a tablist.
export function SettingsTabs({
  tab,
  dirty,
  onSelect,
}: {
  tab: SettingsTab;
  dirty: Dirty;
  onSelect: (t: SettingsTab) => void;
}) {
  return (
    <div
      role="tablist"
      aria-label="Settings"
      className="settings-tabs"
      onKeyDown={(e) => {
        if (e.key !== "ArrowRight" && e.key !== "ArrowLeft") return;
        e.preventDefault();
        const i = TABS.findIndex((t) => t.id === tab);
        const next =
          TABS[
            (i + (e.key === "ArrowRight" ? 1 : TABS.length - 1)) % TABS.length
          ];
        onSelect(next.id);
        document.getElementById(`settings-tab-${next.id}`)?.focus();
      }}
    >
      {TABS.map((t) => (
        <button
          key={t.id}
          type="button"
          role="tab"
          id={`settings-tab-${t.id}`}
          aria-selected={tab === t.id}
          aria-controls={`settings-panel-${t.id}`}
          tabIndex={tab === t.id ? 0 : -1}
          onClick={() => onSelect(t.id)}
        >
          {t.label}
          {dirty[t.id] && (
            <span
              className="tab-dot"
              title="Not saved"
              aria-label="(not saved)"
            />
          )}
        </button>
      ))}
    </div>
  );
}

// Settings includes read-only Usage and About tabs. Unsaved changes
// stay across tabs and are confirmed before closing.
export function SettingsDialog({
  open,
  onOpenChange,
  sessionTitle,
  onEditRoutine,
  assistants,
  onOpenAssistant,
  openTab,
  openRoutine,
}: {
  open: boolean;
  onOpenChange: (open: boolean) => void;
  sessionTitle: (id: string) => string;
  onEditRoutine: (d: Draft) => void;
  assistants: Assistants;
  onOpenAssistant: (dir: string) => void;
  // A tab to show when it opens (the ⋯ menu's Routines).
  openTab?: SettingsTab;
  // A routine to show open on its runs, on the Routines tab.
  openRoutine?: string;
}) {
  const [tab, setTab] = useState<SettingsTab>(storedTab);
  useEffect(() => {
    if (open && openTab) setTab(openTab);
  }, [open, openTab]);
  const [dirty, setDirty] = useState<Dirty>({});
  const [working, setWorking] = useState<Dirty>({});
  const busy = Object.values(working).some(Boolean);
  const mark = (set: typeof setDirty, id: SettingsTab) => (v: boolean) =>
    set((x) => (!!x[id] === v ? x : { ...x, [id]: v }));
  const select = (t: SettingsTab) => {
    setTab(t);
    try {
      localStorage.setItem(storageKey(KEY), t);
    } catch {
      // Remembered for this page view only.
    }
  };
  const close = () => {
    if (busy) return;
    if (
      Object.values(dirty).some(Boolean) &&
      !confirm("Discard the settings you haven't saved?")
    )
      return;
    onOpenChange(false);
  };
  const panel = (id: SettingsTab) => ({
    role: "tabpanel" as const,
    id: `settings-panel-${id}`,
    "aria-labelledby": `settings-tab-${id}`,
    hidden: tab !== id,
    className: "settings-panel",
  });
  return (
    <Dialog
      open={open}
      onOpenChange={(next) => (next ? onOpenChange(true) : close())}
    >
      <DialogContent className="modal modal-content settings-modal">
        <DialogTitle asChild>
          <h2>Settings</h2>
        </DialogTitle>
        <button
          className="modal-close"
          aria-label="Close settings"
          disabled={busy}
          onClick={close}
        >
          <X size={18} />
        </button>
        <SettingsTabs tab={tab} dirty={dirty} onSelect={select} />
        <div {...panel("general")}>
          <GeneralTab />
        </div>
        <div {...panel("agents")}>
          <AgentsTab
            open={open}
            onDirty={mark(setDirty, "agents")}
            onBusy={mark(setWorking, "agents")}
          />
        </div>
        <div {...panel("assistants")}>
          <AssistantsTab
            value={assistants}
            onOpen={(dir) => {
              onOpenChange(false);
              onOpenAssistant(dir);
            }}
          />
        </div>
        <div {...panel("routines")}>
          <RoutinesTab
            open={open && tab === "routines"}
            sessionTitle={sessionTitle}
            onEdit={onEditRoutine}
            onOpenSession={(id) => {
              onOpenChange(false);
              openSessionLater(id);
            }}
            assistants={assistants.assistants}
            focus={openRoutine}
          />
        </div>
        <div {...panel("usage")}>
          <UsageTab active={open && tab === "usage"} />
        </div>
        <div {...panel("access")}>
          <AccessTab
            open={open}
            onDirty={mark(setDirty, "access")}
            onBusy={mark(setWorking, "access")}
          />
        </div>
        <div {...panel("experimental")}>
          <ExperimentalTab />
        </div>
        <div {...panel("about")}>
          <AboutTab active={open && tab === "about"} />
        </div>
      </DialogContent>
    </Dialog>
  );
}
