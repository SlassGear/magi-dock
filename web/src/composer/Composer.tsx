import { warm } from "../lib/warm";
import { useEffect, useLayoutEffect, useRef, useState } from "react";
import { flushSync } from "react-dom";
import { ArrowUp, ListPlus, Square } from "lucide-react";
import { Button } from "../components/ui/button";
import {
  AgentSelectors,
  ContextRing,
  UsageDetails,
  useAgentControls,
} from "../AgentControls";
import { CommandMenu } from "./CommandMenu";
import {
  completeTarget,
  mentions,
  routeTargets,
  targetItems,
  targetTrigger,
  type Target,
} from "./targets";
import { newlineKey } from "../lib/newline";
import {
  complete,
  items as menuItems,
  loadCatalog,
  route,
  trigger,
  type Catalog,
  type Item,
  type Route,
} from "./commands";
import { goalIntent, type Goal } from "./goal";
import {
  snippetItems,
  snippetList,
  snippetRoute,
  snippetTrigger,
  type Snippet,
} from "./snippets";
import { ElsewhereBar } from "./ElsewhereBar";
import { shownSuggestion } from "./suggestion";
import { pastedImages, useAttachments, type Attachment } from "./attachments";
import { AddFiles, AttachmentStrip, useFileDrop } from "./AttachmentStrip";
import { useComposerInbox } from "./inbox";
import { QuickStart } from "../assistants/QuickStart";
import type { Starter } from "../lib/assistants";
import type { ViewItem } from "../transcript/media";
import { apiUrl } from "../lib/base";

export type SendMode = "send" | "steer" | "queue";
// What a message carries besides its text: images (their upload, and where
// each is shown from) and files (their upload).
export type SentImage = { id: string; url: string };
export type Attached = { images: SentImage[]; files: string[] };

type ComposerSession = {
  id: string;
  agent: string;
  cwd: string;
  readOnly?: boolean;
  archived?: boolean;
  status: string;
  source?: string;
  // A subagent's session: the parent session takes its messages.
  parentId?: string;
  // Its native record is gone.
  recordMissing?: boolean;
};

// Unsent drafts survive switching sessions: the text, and the images and
// files added (only their names; the workbench keeps them).
const drafts = new Map<string, string>();
const imageDrafts = new Map<string, Attachment[]>();

// Starts a message in a session's composer without sending it: kept as its
// draft, which a composer shown later starts from, and put in the box of
// one shown now.
export function prefillDraft(session: string, text: string) {
  drafts.set(session, text);
  window.dispatchEvent(
    new CustomEvent("workbench:compose", { detail: { session, text } }),
  );
}

// A session's commands and skills (commands.ts keeps them a minute).
const catalogFor = (id: string) =>
  loadCatalog(apiUrl(`sessions/${encodeURIComponent(id)}/commands`));

export function Composer({
  session,
  running,
  disabled,
  goal,
  inputRef,
  onSend,
  onCommand,
  onAction,
  onInterrupt,
  onBackground,
  onView,
  starters,
  targets,
  fromTitle,
  onDirect,
}: {
  session: ComposerSession;
  running: boolean;
  disabled: boolean;
  // The session's /goal, for "/goal edit" and replacing a goal.
  goal?: Goal | null;
  inputRef: React.RefObject<HTMLTextAreaElement | null>;
  // send: a new turn; steer: into the running turn; queue: after it.
  onSend: (
    text: string,
    how: SendMode,
    attached?: Attached,
  ) => Promise<unknown>;
  // A workbench (or Codex) "/" command.
  // replaces: the goal the user agreed to replace.
  onCommand: (
    name: string,
    args: string,
    replaces?: string,
  ) => Promise<unknown>;
  // A command the page carries out, such as /new.
  onAction: (action: string, args: string) => void;
  onInterrupt: () => void;
  // Ctrl+B: move what the turn waits on to the background (Claude).
  onBackground?: () => void;
  // Opens added images in the viewer.
  onView?: (items: ViewItem[], index: number) => void;
  // Ways to start, shown while nothing is written (the personal assistant).
  starters?: Starter[];
  // Where "%name" sends a message (docs/architecture.md#agent-messages), this session's title for the
  // receiver, and sending it there.
  targets?: Target[];
  fromTitle?: string;
  onDirect?: (
    targets: Target[],
    text: string,
  ) => Promise<{ text: string; open?: () => void }>;
}) {
  const ctl = useAgentControls({ session });
  const [prompt, setPromptState] = useState(() => drafts.get(session.id) ?? "");
  const setPrompt = (v: string) => {
    drafts.set(session.id, v);
    setPromptState(v);
  };
  const images = useAttachments(imageDrafts.get(session.id));
  useEffect(() => {
    if (images.ready.length) imageDrafts.set(session.id, images.ready);
    else imageDrafts.delete(session.id);
  }, [images.items, session.id]);
  const local = useRef<HTMLTextAreaElement>(null);
  const ref = inputRef ?? local;
  // "/" and "$" menu: the token at the caret decides what is listed.
  const [caret, setCaret] = useState(0);
  const [catalog, setCatalog] = useState<Catalog | null>(null);
  const [active, setActive] = useState(0);
  const [dismissed, setDismissed] = useState(false);
  const wrap = useRef<HTMLDivElement>(null);
  const t = trigger(prompt, caret, session.agent);
  useEffect(() => {
    setCatalog(null);
  }, [session.id]);
  useEffect(() => {
    if (!t || catalog) return;
    let live = true;
    catalogFor(session.id)
      .then((c) => live && setCatalog(c))
      .catch(() => {});
    return () => {
      live = false;
    };
  }, [t?.kind, catalog, session.id]);
  // "/s ": snippets (snippets.ts), read each time the list opens.
  const st = snippetTrigger(prompt, caret);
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
  // "%": another session or an assistant (targets.ts).
  const tt = !t && !st && targets?.length ? targetTrigger(prompt, caret) : null;
  const shown: Item[] = st
    ? snippets
      ? snippetItems(snippets, st.query)
      : []
    : t
      ? catalog
        ? menuItems(catalog, t)
        : []
      : tt
        ? targetItems(tt.query, targets!).map((x) => ({
            name: x.token,
            hint: x.name,
            description: [x.detail, x.status].filter(Boolean).join(" · "),
            badge: x.kind,
          }))
        : [];
  const open = (!!st || !!t || !!tt) && !dismissed && !session.readOnly;
  const query = st?.query ?? t?.query ?? tt?.query;
  useEffect(() => setActive(0), [!!st, t?.kind, tt?.delegate, query]);
  // The list changed under the selection (sessions came and went).
  useEffect(() => {
    if (active >= shown.length) setActive(0);
  }, [shown.length, active]);
  const named = targets?.length ? mentions(prompt, targets) : [];
  const [targetError, setTargetError] = useState("");
  // What a "%name" message did: "Sent to Moss", with Open.
  const [sentNote, setSentNote] = useState<{
    text: string;
    open?: () => void;
  } | null>(null);
  useEffect(() => {
    if (!sentNote) return;
    const t = setTimeout(() => setSentNote(null), 8000);
    return () => clearTimeout(t);
  }, [sentNote]);

  const syncCaret = (el: HTMLTextAreaElement) => setCaret(el.selectionStart);
  const pick = (item: Item) => {
    // A snippet replaces the whole message, to be edited before it is sent.
    if (st) return item.insert !== undefined && startWith(item.insert);
    if (!t && !tt) return;
    const next = t
      ? complete(prompt, t, item.name)
      : completeTarget(prompt, tt!, item.name);
    // Rendered at once, the caret placed before the next key arrives
    // (typing right after Enter would land before the inserted name).
    flushSync(() => {
      setPrompt(next.text);
      setCaret(next.caret);
    });
    ref.current?.focus();
    ref.current?.setSelectionRange(next.caret, next.caret);
  };
  const startWith = (text: string) => {
    setPrompt(text);
    setCaret(text.length);
    setDismissed(false);
    requestAnimationFrame(() => {
      ref.current?.focus();
      ref.current?.setSelectionRange(text.length, text.length);
    });
  };
  // A new Codex objective over an unfinished goal waits for this answer.
  const [replace, setReplace] = useState<{ args: string; text: string } | null>(
    null,
  );
  useEffect(() => {
    const fill = (e: Event) => {
      const v = (e as CustomEvent).detail;
      if (v.session === session.id) startWith(v.text);
    };
    window.addEventListener("workbench:compose", fill);
    return () => window.removeEventListener("workbench:compose", fill);
  }, [session.id]);
  // Grow with the content up to 40% of the viewport.
  useLayoutEffect(() => {
    const el = ref.current;
    if (!el) return;
    el.style.height = "auto";
    el.style.height =
      Math.min(el.scrollHeight, Math.round(innerHeight * 0.4)) + "px";
  }, [prompt, ref]);
  const readOnly = !!session.readOnly || !!session.archived;
  const drop = useFileDrop(!readOnly, images.add);
  // The media viewer's "Paste into message" lands here.
  useComposerInbox(readOnly ? null : images);
  // Something to send: text, images or files, none still being added.
  const sendable =
    (!!prompt.trim() || images.ready.length > 0) && !images.uploading;
  // What the user would likely type next: in grey in the empty prompt, as
  // Claude Code shows it; Tab (or the key cap) fills it in.
  const suggestion = shownSuggestion({
    suggestion: ctl.suggestion,
    prompt,
    running,
    blocked: readOnly || disabled || !!replace || session.status !== "idle",
  });
  // During a turn Enter steers; the Queue button keeps it for after.
  const submit = async (queue = false) => {
    const text = prompt;
    if (!sendable || disabled || readOnly) return;
    // "/s …" is never sent, even with the list closed or the catalog not
    // loaded: the best match takes its place, or nothing happens.
    const sr = snippetRoute(text);
    if (sr?.kind === "edit") {
      setPrompt("");
      return onAction("snippets", "");
    }
    if (sr) {
      if (!sr.query) return startWith("/s ");
      const best = snippetItems(
        await snippetList().catch(() => []),
        sr.query,
        1,
      )[0];
      return best?.insert !== undefined
        ? startWith(best.insert)
        : setDismissed(false);
    }
    let r: Route = { kind: "send" };
    // "%name": the message goes there instead; "%%name": here, asking it.
    const to = targets?.length
      ? routeTargets(text, targets, fromTitle ?? session.id)
      : ({ kind: "none" } as const);
    if (to.kind === "error") return setTargetError(to.message);
    if (to.kind === "direct") {
      if (!onDirect) return;
      if (images.ready.length)
        return setTargetError(
          "Images and files go with a message to this session: send them without %name.",
        );
      setPrompt("");
      return onDirect(to.targets, to.text)
        .then(setSentNote)
        .catch((e) => {
          setPrompt(text);
          setTargetError(e instanceof Error ? e.message : String(e));
        });
    }
    const trimmed = text.trim();
    if (trimmed.startsWith("/") && !trimmed.startsWith("//")) {
      const cat = await catalogFor(session.id).catch(() => null);
      r = cat
        ? route(text, cat, session.agent)
        : route(text, { commands: [], skills: [] }, session.agent);
    }
    if (r.kind === "command" && r.name === "goal") {
      const intent = goalIntent(session.agent, r.args, goal);
      if (intent?.kind === "prefill") return startWith(intent.text);
      if (intent?.kind === "confirm") {
        setPrompt("");
        return setReplace({ args: intent.args, text });
      }
    }
    setReplace(null);
    setPrompt("");
    if (r.kind === "action") {
      if (r.action === "skills") return startWith("$");
      if (r.action === "status")
        return wrap.current
          ?.querySelector(".usage-details")
          ?.setAttribute("open", "");
      return onAction(r.action, r.args);
    }
    if (r.kind === "command")
      return onCommand(r.name, r.args).catch(() => setPrompt(text));
    // Commands leave images and files for the next message; a message takes
    // them.
    const sent = images.ready;
    images.set([]);
    onSend(
      to.kind === "delegate" ? to.text : text,
      !running ? "send" : queue ? "queue" : "steer",
      {
        images: sent
          .filter((a) => a.kind === "image")
          .map((a) => ({ id: a.id!, url: a.url! })),
        files: sent.filter((a) => a.kind === "file").map((a) => a.id!),
      },
    ).catch(() => {
      setPrompt(text);
      images.set(sent);
    });
  };
  return (
    <div className="composer-wrap" ref={wrap}>
      {starters && !prompt && !running && !readOnly && (
        <QuickStart starters={starters} onPick={startWith} />
      )}
      {open && (st || t || tt) && (
        <CommandMenu
          kind={st ? "snippet" : t ? t.kind : "%"}
          items={shown}
          active={active}
          loading={st ? !snippets : !!t && !catalog}
          onPick={pick}
          onHover={setActive}
        />
      )}
      {sentNote && !named.length && !targetError && (
        <div className="target-bar" role="status">
          <span>{sentNote.text}.</span>
          {sentNote.open && (
            <button
              type="button"
              className="target-open"
              onClick={() => {
                sentNote.open?.();
                setSentNote(null);
              }}
            >
              Open
            </button>
          )}
        </div>
      )}
      {(named.length > 0 || targetError) && !readOnly && (
        <div className="target-bar">
          {targetError ? (
            <span className="error-text" role="alert">
              {targetError}
            </span>
          ) : (
            <>
              <span className="subtle">
                {named[0].delegate
                  ? "Ask through this session:"
                  : "Send there, not here:"}
              </span>
              {named.map((m) => (
                <span key={m.start} className="target-chip">
                  {m.target.name}
                  <button
                    type="button"
                    aria-label={`Remove ${m.target.name}`}
                    onMouseDown={(e) => e.preventDefault()}
                    onClick={() => {
                      // The name and one space after it.
                      const end = prompt[m.end] === " " ? m.end + 1 : m.end;
                      const next = prompt.slice(0, m.start) + prompt.slice(end);
                      flushSync(() => {
                        setPrompt(next);
                        setCaret(m.start);
                      });
                      ref.current?.focus();
                      ref.current?.setSelectionRange(m.start, m.start);
                    }}
                  >
                    ×
                  </button>
                </span>
              ))}
            </>
          )}
        </div>
      )}
      {replace && goal && (
        <div
          className="goal-replace"
          role="alertdialog"
          aria-label="Replace goal"
        >
          <span className="goal-replace-text">
            Replace the current goal <q>{goal.objective}</q>?
          </span>
          <span className="goal-replace-actions">
            <button
              type="button"
              className="goal-action primary"
              autoFocus
              onClick={() => {
                const { args, text } = replace;
                setReplace(null);
                onCommand("goal", args, goal.objective).catch(() =>
                  setPrompt(text),
                );
              }}
            >
              Replace goal
            </button>
            <button
              type="button"
              className="goal-action"
              onClick={() => {
                // Nothing is lost: the new objective goes back to the composer.
                startWith(replace.text);
                setReplace(null);
              }}
            >
              Keep current
            </button>
          </span>
        </div>
      )}
      <ElsewhereBar session={session} />
      <form
        className={
          "composer" +
          (readOnly ? " read-only" : "") +
          (drop.over ? " dropping" : "")
        }
        onSubmit={(e) => {
          e.preventDefault();
          void submit();
        }}
        {...drop.handlers}
      >
        <AttachmentStrip
          items={images.items}
          notice={images.notice}
          onRemove={images.remove}
          onView={onView}
        />
        <textarea
          ref={ref}
          rows={1}
          aria-label="Task"
          disabled={readOnly}
          placeholder={
            suggestion
              ? suggestion
              : session.source === "subagent" || session.parentId
                ? "Subagent transcript · read only; continue in the parent session"
                : session.recordMissing
                  ? "This conversation's record is gone · it cannot continue"
                  : session.archived
                    ? "Archived · unarchive to continue"
                    : readOnly
                      ? "Active in another client · read only"
                      : running
                        ? "Steer this turn — Enter sends it now"
                        : "Describe a task or continue this conversation…"
          }
          className={suggestion ? "suggesting" : undefined}
          aria-describedby={suggestion ? "composer-suggestion" : undefined}
          value={prompt}
          onChange={(e) => {
            setPrompt(e.target.value);
            if (e.target.value.trim() && !running && !readOnly)
              warm(
                session.agent,
                `sessions/${encodeURIComponent(session.id)}/warm`,
              );
            syncCaret(e.target);
            setDismissed(false);
            // Cleared by typing only: a failed send puts the text back.
            setTargetError("");
          }}
          onSelect={(e) => syncCaret(e.currentTarget)}
          onPaste={(e) => {
            const files = pastedImages(e.clipboardData);
            if (!files.length) return;
            e.preventDefault();
            images.add(files);
          }}
          onKeyDown={(e) => {
            if (open && !e.nativeEvent.isComposing) {
              if (e.key === "ArrowDown" || e.key === "ArrowUp") {
                e.preventDefault();
                const n = shown.length || 1;
                setActive((a) => (a + (e.key === "ArrowDown" ? 1 : n - 1)) % n);
                return;
              }
              // In the snippet list Shift+Enter and Alt+Enter add a line.
              const line =
                !!st && e.key === "Enter" && (e.shiftKey || e.altKey);
              if (
                (e.key === "Enter" || e.key === "Tab") &&
                shown[active] &&
                !line
              ) {
                // Pick, unless the token already names the item exactly
                // (a snippet is always picked: "/s name" is never sent).
                const exact = !st && query === shown[active].name;
                if (!(exact && e.key === "Enter")) {
                  e.preventDefault();
                  pick(shown[active]);
                  return;
                }
              }
              if (e.key === "Escape") {
                // Close the menu instead of interrupting the turn.
                e.preventDefault();
                setDismissed(true);
                return;
              }
            }
            if (
              suggestion &&
              e.key === "Tab" &&
              !e.shiftKey &&
              !e.ctrlKey &&
              !e.altKey &&
              !e.metaKey &&
              !e.nativeEvent.isComposing
            ) {
              e.preventDefault();
              startWith(suggestion);
              return;
            }
            if (
              onBackground &&
              e.ctrlKey &&
              !e.altKey &&
              !e.metaKey &&
              e.key.toLowerCase() === "b"
            ) {
              e.preventDefault();
              onBackground();
              return;
            }
            if (newlineKey(e)) return;
            if (e.key === "Enter" && !e.nativeEvent.isComposing) {
              e.preventDefault();
              void submit();
            }
          }}
        />
        {suggestion && (
          <button
            type="button"
            className="suggest-take"
            title="Use this suggestion (Tab)"
            aria-label="Use the suggestion"
            onMouseDown={(e) => e.preventDefault()}
            onClick={() => startWith(suggestion)}
          >
            Tab
          </button>
        )}
        {suggestion && (
          <span id="composer-suggestion" className="sr-only">
            Suggested next message; Tab fills it in.
          </span>
        )}
        <div className="composer-bottom">
          <AddFiles disabled={readOnly} onFiles={images.add} />
          <AgentSelectors ctl={ctl} session={session} />
          <div className="composer-actions">
            <ContextRing ctl={ctl} />
            {running && (
              <Button
                size="icon"
                type="button"
                variant="outline"
                className="composer-stop"
                aria-label="Interrupt turn"
                title="Interrupt (Esc)"
                disabled={readOnly || session.status === "stopping"}
                onClick={onInterrupt}
              >
                <Square size={11} fill="currentColor" />
              </Button>
            )}
            {running && (
              <Button
                size="icon"
                type="button"
                variant="outline"
                className="composer-queue"
                aria-label="Queue message"
                title="Queue: send when this turn ends"
                disabled={
                  disabled ||
                  readOnly ||
                  !sendable ||
                  session.status === "stopping"
                }
                onClick={() => void submit(true)}
              >
                <ListPlus size={15} />
              </Button>
            )}
            <Button
              size="icon"
              type="submit"
              className="composer-send"
              aria-label={
                running ? "Steer: send into this turn" : "Send message"
              }
              title={
                running
                  ? "Steer: send into this turn now (Enter)"
                  : "Send (Enter)"
              }
              disabled={
                disabled ||
                readOnly ||
                !sendable ||
                session.status === "stopping"
              }
            >
              <ArrowUp size={16} />
            </Button>
          </div>
        </div>
      </form>
      <div className="composer-hint">
        <UsageDetails
          ctl={ctl}
          session={session}
          hint={
            running
              ? "↵ steer · queue button sends after this turn · esc interrupt"
              : suggestion
                ? "tab use suggestion · ↵ send · ⇧↵ / Alt↵ new line"
                : "↵ send · ⇧↵ / Alt↵ new line"
          }
        />
      </div>
    </div>
  );
}
