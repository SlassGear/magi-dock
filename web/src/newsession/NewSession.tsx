import { PixelChase } from "../components/pixel";
import { startingMcp, startingVerb } from "../composer/StatusLine";
import { warm } from "../lib/warm";
import { useEngineStart } from "./engineStart";
import { useEffect, useLayoutEffect, useMemo, useRef, useState } from "react";
import { flushSync } from "react-dom";
import { ArrowUp, Loader2 } from "lucide-react";
import { Button } from "../components/ui/button";
import { NewSessionOptions, type Options } from "../AgentControls";
import { api } from "../lib/api";
import { randomUUID } from "../lib/uuid";
import { newlineKey } from "../lib/newline";
import {
  shortPath,
  waitingCard,
  type Prefs,
  type Session,
} from "../sidebar/tree";
import { ProjectPicker } from "./ProjectPicker";
import { AgentIcon } from "../components/AgentIcon";
import { recentProjects } from "./recent";
import { pastedImages, useAttachments } from "../composer/attachments";
import { useComposerInbox } from "../composer/inbox";
import {
  AddFiles,
  AttachmentStrip,
  useFileDrop,
} from "../composer/AttachmentStrip";
import type { ViewItem } from "../transcript/media";
import {
  agentsOf,
  assistantsChanged,
  MAIN_ACTIONS,
  MAIN_STARTERS,
  type Assistant,
} from "../lib/assistants";
import { OPTION_KEYS } from "../agentOptions";
import type { AgentId } from "../lib/agents";
import { QuickStart } from "../assistants/QuickStart";
import { AssistantHome } from "../assistants/lazy";
import { CommandMenu } from "../composer/CommandMenu";
import {
  complete,
  freshRoute,
  items as menuItems,
  loadCatalog,
  trigger,
  type Catalog,
  type Item,
} from "../composer/commands";
import {
  snippetItems,
  snippetList,
  snippetRoute,
  snippetTrigger,
  type Snippet,
} from "../composer/snippets";
import { apiUrl, storageKey } from "../lib/base";

type Agent = "claude" | "codex" | "agy";
const STORE = "workbench-new";

function remembered(): { agent?: Agent; cwd?: string } {
  try {
    return JSON.parse(localStorage.getItem(storageKey(STORE)) || "{}");
  } catch {
    return {};
  }
}

// Start a session in place, like a new chat: type the first message, pick the
// project and agent, and press Enter.
export function NewSession({
  sessions,
  workspaces,
  prefs,
  initialCwd,
  assistant,
  continues,
  initialText,
  onCreated,
  onView,
  onEditSnippets,
  installed,
}: {
  sessions: Session[];
  workspaces: string[];
  prefs: Prefs;
  initialCwd?: string;
  // A message for an assistant: its folder and agent are its own, and the
  // server decides where it goes (lib/assistants.ts).
  assistant?: Assistant;
  // The title of the session this new topic continues from.
  continues?: string;
  // A message started for it (Ask Moss in the wiki), not sent.
  initialText?: string;
  onCreated: (s: Session) => void;
  // Opens added images in the viewer.
  onView?: (items: ViewItem[], index: number) => void;
  // "/snippets" (docs/architecture.md#snippets).
  onEditSnippets?: () => void;
  // Which agents' programs are installed (an assistant's choices).
  installed?: Partial<Record<AgentId, boolean>>;
}) {
  // The assistant's sessions that need the user, named on its card.
  const waiting = useMemo(
    () => (assistant ? waitingCard(sessions, prefs, assistant.path) : []),
    [sessions, prefs, assistant],
  );
  const recent = useMemo(
    () => recentProjects(sessions, prefs, workspaces),
    [sessions, prefs, workspaces],
  );
  const saved = remembered();
  // An assistant's request starts on its default agent each time; another
  // can be chosen for this session (docs/usage.md#assistants).
  const [agent, setAgent] = useState<Agent>(
    (assistant?.agent as Agent) || saved.agent || "claude",
  );
  // Its default changed while the page is open: start from the new one.
  const defaultAgent = useRef(assistant?.agent);
  useEffect(() => {
    if (!assistant?.agent || assistant.agent === defaultAgent.current) return;
    defaultAgent.current = assistant.agent;
    setAgent(assistant.agent as Agent);
    setOptions({});
    setStarted(null);
    setSavedDefault(false);
  }, [assistant?.agent]);
  const [chosenCwd, setCwd] = useState(
    initialCwd || saved.cwd || recent[0]?.path || "",
  );
  // Why an assistant's request cannot choose an agent, if it cannot.
  const unavailable = (a: Agent): string | undefined =>
    !assistant
      ? undefined
      : !agentsOf(assistant).includes(a)
        ? `${assistant.name} is not made for it`
        : installed?.[a] === false
          ? "not installed"
          : undefined;
  const cwd = assistant?.path ?? chosenCwd;
  const [options, setOptions] = useState<Options>({});
  // An assistant's settings as they were loaded, to offer saving changes
  // as its own (docs/architecture.md#files-and-settings).
  const [started, setStarted] = useState<Options | null>(null);
  const [savedDefault, setSavedDefault] = useState(false);
  const changed =
    !!assistant &&
    !!started &&
    OPTION_KEYS.some((k) => (options[k] ?? "") !== (started[k] ?? ""));
  const saveAsDefault = async () => {
    if (!assistant || !started) return;
    const agentKey = agent as Agent;
    const table = { ...(assistant.options?.[agentKey] ?? {}) };
    for (const k of OPTION_KEYS)
      if ((options[k] ?? "") !== (started[k] ?? ""))
        table[k] = options[k] ?? "";
    try {
      await api(`assistants/${assistant.dir}`, "PATCH", {
        options: { [agentKey]: table },
      });
      setStarted(options);
      setSavedDefault(true);
      assistantsChanged();
    } catch (e) {
      setError(e instanceof Error ? e.message : String(e));
    }
  };
  const [text, setText] = useState(initialText ?? "");
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const input = useRef<HTMLTextAreaElement>(null);
  const images = useAttachments();
  // The media viewer's "Paste into message" lands here.
  useComposerInbox(images);
  const drop = useFileDrop(!busy, images.add);
  const sendable =
    (!!text.trim() || images.ready.length > 0) && !images.uploading;
  useLayoutEffect(() => {
    const el = input.current;
    if (!el) return;
    el.style.height = "auto";
    el.style.height =
      Math.min(el.scrollHeight, Math.round(innerHeight * 0.4)) + "px";
  }, [text]);
  const remember = (next: { agent?: Agent; cwd?: string }) => {
    try {
      localStorage.setItem(
        storageKey(STORE),
        JSON.stringify({ ...remembered(), ...next }),
      );
    } catch {}
  };
  const project = recent.find((p) => p.path === cwd);
  // Puts text in the box, the caret at its end.
  const fill = (t: string) => {
    setText(t);
    setCaret(t.length);
    setDismissed(false);
    requestAnimationFrame(() => {
      input.current?.focus();
      input.current?.setSelectionRange(t.length, t.length);
    });
  };
  // "/s ": the snippet list, as in a session's composer (snippets.ts).
  const [caret, setCaret] = useState(0);
  const [active, setActive] = useState(0);
  const [dismissed, setDismissed] = useState(false);
  const st = busy ? null : snippetTrigger(text, caret);
  const [snippets, setSnippets] = useState<Snippet[] | null>(null);
  useEffect(() => {
    if (!st) return setSnippets(null);
    let live = true;
    snippetList()
      .then((s) => live && setSnippets(s))
      .catch(() => live && setSnippets([]));
    return () => {
      live = false;
    };
  }, [!!st]);
  // "/" commands and "$" skills that work before the session exists
  // (docs/usage.md#new-sessions), for this agent and folder.
  const catalogURL = apiUrl(
    `agents/${agent}/commands?cwd=${encodeURIComponent(cwd)}`,
  );
  const t = busy || st ? null : trigger(text, caret, agent);
  const [catalog, setCatalog] = useState<{
    url: string;
    value: Catalog;
  } | null>(null);
  const commands = catalog?.url === catalogURL ? catalog.value : null;
  useEffect(() => {
    if (!t || commands) return;
    let live = true;
    loadCatalog(catalogURL)
      .then((value) => live && setCatalog({ url: catalogURL, value }))
      .catch(() => {});
    return () => {
      live = false;
    };
  }, [t?.kind, catalogURL, !!commands]);
  const shown: Item[] = st
    ? snippets
      ? snippetItems(snippets, st.query)
      : []
    : t && commands
      ? menuItems(commands, t)
      : [];
  const menuOpen = (!!st || !!t) && !dismissed;
  useEffect(() => setActive(0), [st?.query, t?.kind, t?.query]);
  const pick = (it: Item) => {
    if (st) return it.insert !== undefined && fill(it.insert);
    if (!t) return;
    const next = complete(text, t, it.name);
    // Rendered at once, so a key typed right after lands after the name.
    flushSync(() => {
      setText(next.text);
      setCaret(next.caret);
    });
    input.current?.focus();
    input.current?.setSelectionRange(next.caret, next.caret);
  };
  const submit = async () => {
    if (!sendable || busy) return;
    // "/s …" is never sent: the best match takes its place. Neither needs a
    // project.
    const sr = snippetRoute(text);
    if (sr?.kind === "edit") {
      setText("");
      return onEditSnippets?.();
    }
    if (sr) {
      if (!sr.query) return fill("/s ");
      const best = snippetItems(
        await snippetList().catch(() => []),
        sr.query,
        1,
      )[0];
      return best?.insert !== undefined
        ? fill(best.insert)
        : setDismissed(false);
    }
    if (!cwd) return;
    // A "/" command: settings for the session, a command it starts with, or
    // the first message as it is (freshRoute).
    let first = text;
    let chosen = options;
    let command: { name: string; args: string } | undefined;
    const trimmed = text.trim();
    if (trimmed.startsWith("/") && !trimmed.startsWith("//")) {
      const cat = await loadCatalog(catalogURL).catch((e) => {
        if (agent === "codex")
          setError(
            `Could not read the commands: ${e instanceof Error ? e.message : e}`,
          );
        return null;
      });
      if (!cat && agent === "codex") return;
      const r = freshRoute(
        text,
        cat ?? { commands: [], skills: [] },
        agent,
        options,
        !assistant,
      );
      if (r.kind === "error") return setError(r.message);
      setError("");
      if (r.kind === "action") {
        if (r.action === "skills") return fill("$");
        if (r.action === "snippets") {
          setText("");
          return onEditSnippets?.();
        }
        return;
      }
      if (r.kind === "options") {
        setOptions(r.options);
        chosen = r.options;
        if (!r.text) {
          setText("");
          if (!images.items.length) return;
        }
        first = r.text;
      }
      if (r.kind === "start") {
        if (images.items.length)
          return setError(
            `Images and files go with a message: send them after /${r.name} starts the session.`,
          );
        command = r;
        first = "";
      }
    }
    setBusy(true);
    setError("");
    try {
      if (assistant) {
        onCreated(
          await api<Session>(`assistants/${assistant.dir}/message`, "POST", {
            text: first,
            agent,
            images: images.images.map((a) => a.id),
            files: images.files.map((a) => a.id),
            options: chosen,
          }),
        );
        return;
      }
      remember({ agent, cwd });
      const s = await api<Session>(
        "sessions",
        "POST",
        command
          ? { agent, cwd, command, options: chosen, requestID: randomUUID() }
          : {
              agent,
              cwd,
              initialMessage: first,
              images: images.images.map((a) => a.id),
              files: images.files.map((a) => a.id),
              options: chosen,
              requestID: randomUUID(),
            },
      );
      onCreated(s);
    } catch (e) {
      setError(e instanceof Error ? e.message : String(e));
      setBusy(false);
    }
  };
  // While it is written, its engine starts; another agent, folder or
  // permission makes it another engine.
  const warmNew = () =>
    cwd && warm(agent, "engines/warm", { agent, cwd, options });
  const writing = !!text.trim() && !busy;
  useEffect(() => {
    if (writing) warmNew();
  }, [writing, agent, cwd, options.permissions]);
  const start = useEngineStart(busy, agent, cwd);
  const agentName =
    agent === "claude"
      ? "Claude Code"
      : agent === "codex"
        ? "Codex"
        : "Antigravity";
  return (
    <div className="new-session">
      <div className="new-hero">
        {assistant ? (
          <>
            <p>
              {assistant.sessions === "continuous"
                ? continues
                  ? `A fresh conversation · picks up from ${continues}`
                  : "A fresh conversation"
                : "A new request"}
              {" · "}
              {agentName}
            </p>
          </>
        ) : (
          <>
            <h1>What should we work on?</h1>
            <p>
              {project?.name ??
                (cwd
                  ? cwd.split("/").filter(Boolean).pop()
                  : "Choose a project")}
              {" · "}
              {agentName}
            </p>
          </>
        )}
      </div>
      {/* The assistant's home card (docs/architecture.md#files-and-settings); its examples fill the box. */}
      {assistant && (
        <AssistantHome assistant={assistant} waiting={waiting} onTry={fill} />
      )}
      {assistant?.dir === "main" && !text && (
        <QuickStart
          // Its card above has the requests to try: the actions here.
          starters={assistant.examples?.length ? MAIN_ACTIONS : MAIN_STARTERS}
          onPick={fill}
        />
      )}
      <form
        className={
          "composer new-composer" +
          (busy ? " busy" : "") +
          (drop.over ? " dropping" : "")
        }
        onSubmit={(e) => {
          e.preventDefault();
          void submit();
        }}
        {...drop.handlers}
      >
        {menuOpen && (
          <CommandMenu
            kind={st ? "snippet" : t!.kind}
            items={shown}
            active={active}
            loading={st ? !snippets : !commands}
            onPick={pick}
            onHover={setActive}
          />
        )}
        <AttachmentStrip
          items={images.items}
          notice={images.notice}
          onRemove={images.remove}
          onView={onView}
        />
        <textarea
          ref={input}
          rows={2}
          autoFocus
          aria-label="First message"
          placeholder={`Describe a task for ${agentName}…`}
          value={text}
          disabled={busy}
          onChange={(e) => {
            setText(e.target.value);
            if (e.target.value.trim()) warmNew();
            setCaret(e.target.selectionStart);
            setDismissed(false);
          }}
          onSelect={(e) => setCaret(e.currentTarget.selectionStart)}
          onPaste={(e) => {
            const files = pastedImages(e.clipboardData);
            if (!files.length) return;
            e.preventDefault();
            images.add(files);
          }}
          onKeyDown={(e) => {
            if (menuOpen && !e.nativeEvent.isComposing) {
              if (e.key === "ArrowDown" || e.key === "ArrowUp") {
                e.preventDefault();
                const n = shown.length || 1;
                setActive((a) => (a + (e.key === "ArrowDown" ? 1 : n - 1)) % n);
                return;
              }
              // Shift+Enter and Alt+Enter still add a line.
              const line = e.key === "Enter" && (e.shiftKey || e.altKey);
              if (
                (e.key === "Enter" || e.key === "Tab") &&
                shown[active] &&
                !line
              ) {
                e.preventDefault();
                pick(shown[active]);
                return;
              }
              if (e.key === "Escape") {
                e.preventDefault();
                setDismissed(true);
                return;
              }
            }
            if (newlineKey(e)) return;
            if (e.key === "Enter" && !e.nativeEvent.isComposing) {
              e.preventDefault();
              void submit();
            }
          }}
        />
        <div className="composer-bottom">
          <AddFiles disabled={busy} onFiles={images.add} />
          <div className="agent-switch" role="radiogroup" aria-label="Agent">
            {(["claude", "codex", "agy"] as Agent[]).map((a) => {
              const name =
                a === "claude"
                  ? "Claude"
                  : a === "codex"
                    ? "Codex"
                    : "Antigravity";
              const why = agent === a ? undefined : unavailable(a);
              return (
                <button
                  type="button"
                  role="radio"
                  aria-checked={agent === a}
                  // Narrow screens show only the icon of agents not chosen.
                  aria-label={name}
                  title={why ? `${name}: ${why}` : name}
                  key={a}
                  className={agent === a ? "on" : ""}
                  disabled={busy || !!why}
                  onClick={() => {
                    if (a === agent) return;
                    setAgent(a);
                    setOptions({});
                    if (assistant) {
                      // Its settings for that agent load again.
                      setStarted(null);
                      setSavedDefault(false);
                    } else remember({ agent: a });
                  }}
                >
                  <AgentIcon agent={a} size={16} decorative />
                  <span className="agent-switch-name">{name}</span>
                </button>
              );
            })}
          </div>
          {assistant ? (
            <NewSessionOptions
              agent={agent}
              cwd={cwd}
              value={options}
              onChange={(o) => {
                setOptions(o);
                setSavedDefault(false);
              }}
              defaultsFrom={`assistants/${assistant.dir}/options?agent=${agent}`}
              onDefaults={setStarted}
            />
          ) : (
            <NewSessionOptions
              agent={agent}
              cwd={cwd}
              value={options}
              onChange={setOptions}
            />
          )}
          {changed && (
            <button
              type="button"
              className="new-save-default"
              disabled={busy}
              title={`Use these settings for ${assistant?.name}'s new sessions`}
              onClick={() => void saveAsDefault()}
            >
              Save as {assistant?.name}'s default
            </button>
          )}
          {savedDefault && !changed && (
            <span className="new-hint" role="status">
              Saved as default
            </span>
          )}
          <div className="composer-actions">
            <Button
              size="icon"
              type="submit"
              className="composer-send"
              aria-label="Start session"
              title="Start (Enter)"
              disabled={busy || !sendable || !cwd}
            >
              {busy ? (
                <Loader2 size={15} className="spin" />
              ) : (
                <ArrowUp size={16} />
              )}
            </Button>
          </div>
        </div>
      </form>
      <div className="new-meta">
        {assistant ? (
          <span className="new-hint" title={assistant.path}>
            {shortPath(assistant.path)}
          </span>
        ) : (
          <ProjectPicker
            value={cwd}
            recent={recent}
            onChange={(p) => {
              setCwd(p);
              remember({ cwd: p });
            }}
          />
        )}
        <span className="new-hint">
          {busy ? (
            <span className="starting-note" role="status">
              <PixelChase size={8} />
              {start.phase === "mcp" && start.mcpTotal
                ? startingMcp({
                    done: start.mcpDone ?? 0,
                    total: start.mcpTotal,
                    waiting: start.mcpWaiting,
                  })
                : startingVerb(agent)}
              …
            </span>
          ) : (
            "↵ start · ⇧↵ / Alt↵ new line"
          )}
        </span>
      </div>
      {error && (
        <p role="alert" className="error-text new-error">
          {error}
        </p>
      )}
    </div>
  );
}
