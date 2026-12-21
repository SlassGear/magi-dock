import { useEffect, useState } from "react";
import { ArrowUpRight, Check, Copy, RefreshCw } from "lucide-react";
import { api } from "../../lib/api";
import {
  AGENT_NAMES,
  ENGINES,
  bytes,
  diagnostics,
  newer,
  uptime,
  type About,
  type AboutAgent,
} from "../../lib/about";
import { copyField } from "../../lib/copy";
import {
  busySessions,
  lastUpdate,
  restartEffect,
  updateUnderWay,
} from "../../lib/update";
import { Button } from "../ui/button";
import sg00Unit from "../../assets/sg-00-unit-64.png";

const SLASSGEAR_UNITS = [
  { id: "SG-01", name: "Rift Frame", href: "https://slassgear.com/#sg-01" },
  { id: "SG-02", name: "Null Matte", href: "https://slassgear.com/#sg-02" },
  { id: "SG-03", name: "Tape Deck", href: "https://slassgear.com/#sg-03" },
] as const;

// Restrained industrial nameplate card for SG-00 Magi Dock (About tab).
export function UnitNameplate({
  version,
  license = "MIT",
}: {
  version: string;
  license?: string;
}) {
  return (
    <div className="about-nameplate">
      <div className="about-nameplate-main">
        <div className="about-nameplate-art">
          <span className="about-unit-tag">[SG-00]</span>
          <img
            src={sg00Unit}
            width={128}
            height={128}
            alt="SG-00 Magi Dock unit"
            className="about-unit-sprite"
          />
        </div>
        <div className="about-nameplate-info">
          <div className="about-nameplate-title">
            <strong>SG-00 Magi Dock</strong>
            <span className="about-nameplate-ver">{version}</span>
          </div>
          <p className="subtle">
            Local-first command dock for Claude Code, Codex and Antigravity.
            Drives your official CLIs directly and keeps logins and session
            records on this machine.
          </p>
          <p className="about-nameplate-meta">{license} · Offline-First</p>
        </div>
      </div>
      <div className="about-nameplate-foot">
        <span>
          SlassGear Toolkit · Made by winkidney ·{" "}
          <a href="https://slassgear.com" target="_blank" rel="noreferrer">
            slassgear.com <ArrowUpRight size={11} aria-hidden />
          </a>
        </span>
        <span className="about-nameplate-series">
          {SLASSGEAR_UNITS.map((u) => (
            <a key={u.id} href={u.href} target="_blank" rel="noreferrer">
              {u.id} {u.name}
            </a>
          ))}
        </span>
      </div>
    </div>
  );
}

const HOME_SOURCES: Record<string, string> = {
  setting: " (chosen in Settings)",
  environment: " (from the environment)",
  default: "",
};

const FEATURES: Record<string, string> = {
  "--prompt-suggestions": "Prompt suggestions",
  "--include-hook-events": "Hook events",
};

export function CopyValue({ id, value }: { id: string; value: string }) {
  const [done, setDone] = useState(false);
  return (
    <span className="about-copy">
      <input id={id} readOnly value={value} aria-label={id} />
      <button
        type="button"
        className="about-copy-button"
        aria-label="Copy"
        title={done ? "Copied" : "Copy"}
        onClick={() =>
          copyField(id, value, () => {
            setDone(true);
            setTimeout(() => setDone(false), 1200);
          })
        }
      >
        {done ? <Check size={13} /> : <Copy size={13} />}
      </button>
    </span>
  );
}

// Exported for tests.
export function AgentRow({ agent }: { agent: AboutAgent }) {
  const name = AGENT_NAMES[agent.name] ?? agent.name;
  return (
    <div className="about-agent">
      <div className="about-agent-head">
        <strong>{name}</strong>
        {agent.path ? (
          <span>{agent.version || agent.error || "version unknown"}</span>
        ) : (
          <span className="warn">{agent.error || "Not found"}</span>
        )}
      </div>
      {agent.path && (
        <CopyValue id={`about-path-${agent.name}`} value={agent.path} />
      )}
      {(agent.source === "setting" || agent.home) && (
        <p className="subtle about-agent-home">
          {agent.source === "setting" && "Program chosen in Settings. "}
          {agent.home &&
            `Home: ${agent.home}${HOME_SOURCES[agent.homeSource ?? "default"]}`}
        </p>
      )}
      {(agent.features?.length || agent.missing?.length) && (
        <ul className="about-features" aria-label={`${name} features`}>
          {agent.features?.map((f) => (
            <li key={f}>
              <Check size={12} aria-hidden /> {FEATURES[f] ?? f}
            </li>
          ))}
          {agent.missing?.map((f) => (
            <li key={f} className="warn">
              {FEATURES[f] ?? f}: needs a newer {name}
            </li>
          ))}
        </ul>
      )}
    </div>
  );
}

type Update = { current: string; latest: string; url?: string };
type Busy = { id: string; title?: string; nativeId?: string };

// About: this workbench, the agents it runs, its data; read when the tab
// is shown, and gone with the dialog.
export function AboutTab({ active }: { active: boolean }) {
  const [about, setAbout] = useState<About | null>(null);
  const [error, setError] = useState("");
  const [update, setUpdate] = useState<Update | null>(null);
  const [checking, setChecking] = useState(false);
  const [updateError, setUpdateError] = useState("");
  const [copied, setCopied] = useState(false);
  // Install and restart (docs/architecture.md#this-computer): the release being installed, and the
  // sessions to confirm a restart over.
  const [installing, setInstalling] = useState("");
  const [confirm, setConfirm] = useState<Busy[] | null>(null);
  const lastState = about?.update?.last?.state;
  // While an update runs, About is read again until the workbench it
  // restarts says how it went; requests fail meanwhile.
  useEffect(() => {
    if (!active || (!installing && !updateUnderWay(about?.update?.last)))
      return;
    const t = window.setInterval(() => {
      api<About>("about")
        .then((v) => {
          setAbout(v);
          if (!updateUnderWay(v.update?.last)) setInstalling("");
        })
        .catch(() => {});
    }, 3000);
    return () => window.clearInterval(t);
  }, [active, installing, lastState]);
  useEffect(() => {
    if (!active || about) return;
    let live = true;
    api<About>("about")
      .then((v) => live && setAbout(v))
      .catch(
        (e) => live && setError(e instanceof Error ? e.message : String(e)),
      );
    return () => {
      live = false;
    };
  }, [active, about]);
  if (error)
    return (
      <p role="alert" className="error-text">
        {error}
      </p>
    );
  if (!about) return <p className="subtle">Loading…</p>;
  const w = about.workbench;
  // A release build prints its version without the tag's v (0.7.24);
  // a build of the repository says how far past a tag it is.
  const release = /^v?\d+\.\d+\.\d+$/.test(w.version);
  const check = async () => {
    setChecking(true);
    setUpdateError("");
    try {
      setUpdate(await api<Update>("updates"));
    } catch (e) {
      setUpdateError(e instanceof Error ? e.message : String(e));
    } finally {
      setChecking(false);
    }
  };
  const install = async (to: string) => {
    setConfirm(null);
    setUpdateError("");
    try {
      await api("update", "POST", { to });
      setInstalling(to);
    } catch (e) {
      setUpdateError(e instanceof Error ? e.message : String(e));
    }
  };
  // Sessions that work or wait for the user are named first.
  const begin = async (to: string) => {
    setUpdateError("");
    const busy = busySessions(
      await api<(Busy & { status: string; attention?: string })[]>(
        "sessions",
      ).catch(() => []),
    );
    if (busy.length) setConfirm(busy);
    else await install(to);
  };
  const last = lastUpdate(about.update?.last, w.version);
  const report = diagnostics(about);
  const sessions = about.data.sessions ?? {};
  return (
    <>
      <section className="settings-section">
        <UnitNameplate version={w.version} license={w.license} />
        <h3>Magi Dock</h3>
        <dl className="about-list">
          <dt>Version</dt>
          <dd>
            {w.version}
            {release && w.repo && (
              <a
                className="about-link"
                href={`${w.repo}/releases/tag/v${w.version.replace(/^v/, "")}`}
                target="_blank"
                rel="noreferrer"
              >
                Release notes <ArrowUpRight size={12} aria-hidden />
              </a>
            )}
          </dd>
          {w.build && (
            <>
              <dt>Web build</dt>
              <dd>
                <code>{w.build}</code>
              </dd>
            </>
          )}
          {w.started && (
            <>
              <dt>Running for</dt>
              <dd title={new Date(w.started).toLocaleString()}>
                {uptime(w.started)}
              </dd>
            </>
          )}
          {w.engines && (
            <>
              <dt>Engines</dt>
              <dd>{ENGINES[w.engines] ?? w.engines}</dd>
            </>
          )}
          <dt>Platform</dt>
          <dd>
            {w.platform} · {w.go}
          </dd>
          {w.instance &&
            w.instance !== "magi-dock" &&
            w.instance !== "agent-workbench" && (
              <>
                <dt>Instance</dt>
                <dd>
                  <code>{w.instance}</code>
                </dd>
              </>
            )}
          {w.listen && (
            <>
              <dt>Address</dt>
              <dd>
                <code>{w.listen}</code>
              </dd>
            </>
          )}
          {w.dataDir && (
            <>
              <dt>Data directory</dt>
              <dd>
                <CopyValue id="about-data-dir" value={w.dataDir} />
              </dd>
            </>
          )}
          {w.autostart && (
            <>
              <dt>Start at login</dt>
              <dd>{w.autostart}</dd>
            </>
          )}
        </dl>
        <div className="about-update">
          <Button
            type="button"
            variant="outline"
            size="sm"
            disabled={checking}
            onClick={() => void check()}
          >
            <RefreshCw size={14} className={checking ? "spin" : undefined} />
            Check for updates
          </Button>
          {update &&
            (newer(w.version, update.latest) ? (
              <>
                <a href={update.url} target="_blank" rel="noreferrer">
                  {update.latest} is available{" "}
                  <ArrowUpRight size={12} aria-hidden />
                </a>
                {about.update?.can ? (
                  <Button
                    type="button"
                    size="sm"
                    disabled={!!installing || !!confirm}
                    onClick={() => void begin(update.latest)}
                  >
                    Install and restart
                  </Button>
                ) : (
                  about.update?.blocked && (
                    <span className="subtle">
                      Not from here: {about.update.blocked}.
                    </span>
                  )
                )}
              </>
            ) : release ? (
              <span className="subtle">You have the latest release.</span>
            ) : (
              <span className="subtle">
                A development build; the latest release is {update.latest}.
              </span>
            ))}
          {updateError && <span className="warn">{updateError}</span>}
        </div>
        {confirm && update && (
          <div
            role="alertdialog"
            aria-label={`Install ${update.latest} and restart?`}
            className="about-update-confirm"
          >
            <p>
              Install {update.latest} and restart? {confirm.length}{" "}
              {confirm.length === 1
                ? "session is working or waiting"
                : "sessions are working or waiting"}{" "}
              for you:
            </p>
            <ul>
              {confirm.slice(0, 5).map((s) => (
                <li key={s.id}>{s.title || s.nativeId || s.id}</li>
              ))}
              {confirm.length > 5 && <li>+{confirm.length - 5} more</li>}
            </ul>
            <p className="subtle">{restartEffect(w.engines)}</p>
            <div className="confirm-actions">
              <Button
                type="button"
                variant="ghost"
                size="sm"
                onClick={() => setConfirm(null)}
              >
                Cancel
              </Button>
              <Button
                type="button"
                size="sm"
                onClick={() => void install(update.latest)}
              >
                Restart now
              </Button>
            </div>
          </div>
        )}
        {installing && !updateUnderWay(about.update?.last) ? (
          <p className="about-update-status" role="status">
            Installing {installing}… the page reconnects when it is back.
          </p>
        ) : (
          last && (
            <p
              className={
                "about-update-status" + (last.warn ? " about-update-warn" : "")
              }
              role="status"
            >
              {last.text}
            </p>
          )
        )}
      </section>
      <section className="settings-section">
        <h3>Agents</h3>
        {about.agents.map((a) => (
          <AgentRow key={a.name} agent={a} />
        ))}
      </section>
      <section className="settings-section">
        <h3>Data</h3>
        <dl className="about-list">
          <dt>Local data</dt>
          <dd>{bytes(about.data.storageBytes)}</dd>
          <dt>Live events kept</dt>
          <dd>{about.data.retentionDays ?? 7} days</dd>
          <dt>Sessions</dt>
          <dd>
            Claude {sessions.claude ?? 0} · Codex {sessions.codex ?? 0} ·
            Antigravity {sessions.agy ?? 0}
            {sessions.subagents ? ` · subagents ${sessions.subagents}` : ""}
          </dd>
        </dl>
        <p className="subtle">
          Conversations stay in each CLI's own records; the workbench keeps
          settings and a short buffer of live events.
        </p>
      </section>
      <section className="settings-section">
        <h3>Diagnostics</h3>
        <textarea
          id="about-diagnostics"
          className="about-diagnostics"
          readOnly
          rows={6}
          value={report}
          aria-label="Diagnostics"
        />
        <div className="about-update">
          <Button
            type="button"
            variant="outline"
            size="sm"
            onClick={() =>
              copyField("about-diagnostics", report, () => {
                setCopied(true);
                setTimeout(() => setCopied(false), 1200);
              })
            }
          >
            {copied ? <Check size={14} /> : <Copy size={14} />}
            Copy diagnostics
          </Button>
          {w.repo && (
            <a href={w.repo} target="_blank" rel="noreferrer">
              GitHub <ArrowUpRight size={12} aria-hidden />
            </a>
          )}
          {w.license && <span className="subtle">{w.license} license</span>}
        </div>
      </section>
    </>
  );
}
