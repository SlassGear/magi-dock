import {
  useEffect,
  useLayoutEffect,
  useRef,
  useState,
  type ReactNode,
} from "react";
import {
  ArrowLeft,
  ArrowRight,
  Copy,
  Download,
  ExternalLink,
  FileText,
  Folder,
  Globe,
  Maximize,
  Maximize2,
  Minimize2,
  MoreHorizontal,
  RefreshCw,
  SquarePen,
  SquareTerminal,
  X,
} from "lucide-react";
import { api, download } from "../lib/api";
import { withBase, storageKey } from "../lib/base";
import { PopupMenu } from "../components/PopupMenu";
import { absolutePath } from "./FileList";
import {
  canonicalAddress,
  fileFrameSandbox,
  previewMode,
  type PreviewMode,
} from "../lib/preview";
import { Button } from "../components/ui/button";
import {
  VIEWPORTS,
  scaleFor,
  tabLabel,
  tabTitle,
  type Preview,
  type PreviewTab,
  type ViewportId,
} from "./tabs";
import type { PreviewTabsApi } from "./usePreviewTabs";
import { TextEditor } from "./TextEditor";
import { TextView } from "./TextView";
import { TerminalView } from "./TerminalView";
import { inTerminal } from "./terminal";
import {
  canGo,
  emptyHistory,
  sameDoc,
  frameBase,
  go,
  navReport,
  report,
  unknown,
  fileFrameSrc,
  frameAddress,
} from "./frameHistory";

const VIEWPORT_KEY = "workbench-preview-viewport";

function storedViewport(): ViewportId {
  try {
    const v = localStorage.getItem(storageKey(VIEWPORT_KEY));
    if (VIEWPORTS.some((x) => x.id === v)) return v as ViewportId;
  } catch {
    // Blocked storage: Fit.
  }
  return "fit";
}

// The preview panel's tabs: the file list, then what the session opened.
// Only the tab shown has a page; the panel hidden, it has none.
export function PreviewPanel({
  session,
  cwd = "",
  tabs,
  opening,
  files,
  expanded,
  onExpand,
  onError,
}: {
  session: string;
  // The session's directory, to copy absolute paths.
  cwd?: string;
  tabs: PreviewTabsApi;
  // Something is being opened into a tab.
  opening?: boolean;
  files: ReactNode;
  expanded: boolean;
  onExpand: (expanded: boolean) => void;
  onError: (e: unknown) => void;
}) {
  const { state } = tabs;
  const active = state.tabs[state.active];
  const [starting, setStarting] = useState(false);
  // A new terminal: a shell in the session's directory, in a tab of its own.
  const newTerminal = (replace?: number) => {
    if (starting) return;
    setStarting(true);
    api<{ id: string; title: string }>(
      `sessions/${encodeURIComponent(session)}/terminals`,
      "POST",
    )
      .then((t) => {
        const tab: PreviewTab = {
          kind: "terminal",
          terminal: t.id,
          title: t.title,
          running: true,
          code: undefined,
          missing: false,
        };
        if (replace === undefined) return tabs.open(tab);
        // In an ended terminal's place, which is forgotten.
        const old = state.tabs[replace]?.terminal;
        if (old)
          void api(`terminals/${encodeURIComponent(old)}`, "DELETE").catch(
            () => {},
          );
        tabs.update(replace, tab);
      })
      .catch(onError)
      .finally(() => setStarting(false));
  };
  return (
    <>
      <div className="preview-tabs" role="tablist" aria-label="Previews">
        <button
          role="tab"
          aria-selected={state.active === -1}
          className="preview-tab files-tab"
          onClick={() => tabs.show(-1)}
        >
          <Folder size={13} aria-hidden />
          <span>Files</span>
        </button>
        {state.tabs.map((t, i) => (
          <div
            key={`${t.kind}:${t.terminal ?? t.path ?? t.command ?? t.target}`}
            className={
              "preview-tab" +
              (i === state.active ? " active" : "") +
              (t.missing ? " missing" : "")
            }
            role="presentation"
          >
            <button
              role="tab"
              aria-selected={i === state.active}
              title={tabLabel(t)}
              onClick={() => tabs.show(i)}
            >
              {t.kind === "terminal" ? (
                <SquareTerminal size={13} aria-hidden />
              ) : t.kind === "file" ? (
                <FileText size={13} aria-hidden />
              ) : (
                <Globe size={13} aria-hidden />
              )}
              <span>{tabTitle(t)}</span>
            </button>
            <button
              className="preview-tab-close"
              aria-label={`Close ${tabTitle(t)}`}
              onClick={() => void closeTab(tabs, i, onError)}
            >
              <X size={12} />
            </button>
          </div>
        ))}
        <button
          className="preview-tab new-terminal"
          aria-label="New terminal"
          title="New terminal (a shell in this session's folder)"
          disabled={starting}
          onClick={() => newTerminal()}
        >
          <SquareTerminal size={13} aria-hidden />
        </button>
      </div>
      {opening && (
        <div
          className="preview-progress"
          role="progressbar"
          aria-label="Opening"
        />
      )}
      {active?.kind === "terminal" ? (
        <TerminalView
          key={`${session}:terminal:${active.terminal}`}
          tab={active}
          controls={
            <>
              <Button
                variant="ghost"
                size="icon"
                aria-label={expanded ? "Back to the conversation" : "Expand"}
                title={
                  expanded
                    ? "Back to the conversation"
                    : "Expand over the conversation"
                }
                onClick={() => onExpand(!expanded)}
              >
                {expanded ? <Minimize2 size={14} /> : <Maximize2 size={14} />}
              </Button>
              <Button
                variant="ghost"
                size="icon"
                aria-label="Close terminal"
                title="Close terminal"
                onClick={() => void closeTab(tabs, state.active, onError)}
              >
                <X size={14} />
              </Button>
            </>
          }
          onEnded={(patch) => tabs.update(state.active, patch)}
          onRestart={() => newTerminal(state.active)}
          onClose={() => void closeTab(tabs, state.active, onError)}
        />
      ) : active ? (
        <TabView
          key={`${session}:${active.kind}:${tabLabel(active)}`}
          session={session}
          cwd={cwd}
          tab={active}
          onUpdate={(patch) => tabs.update(state.active, patch)}
          onClose={() => void closeTab(tabs, state.active, onError)}
          expanded={expanded}
          onExpand={onExpand}
          onError={onError}
        />
      ) : (
        files
      )}
    </>
  );
}

// Closing a tab of a service the workbench started asks whether to stop it.
// Closing a terminal ends it (asked first while its shell runs): that is the
// only way a terminal ends from the page.
async function closeTab(
  tabs: PreviewTabsApi,
  i: number,
  onError: (e: unknown) => void,
) {
  const t = tabs.state.tabs[i];
  if (t?.kind === "terminal") {
    const running = !t.missing && t.code === undefined;
    if (
      running &&
      !confirm(
        `Close ${tabTitle(t)}? Its shell and everything running in it stop.`,
      )
    )
      return;
    if (t.terminal)
      await api(`terminals/${encodeURIComponent(t.terminal)}`, "DELETE").catch(
        // Already gone (the workbench restarted): nothing to end.
        () => {},
      );
    tabs.close(i);
    return;
  }
  if (t?.command && t.preview && t.running) {
    if (confirm(`Stop ${t.command} too? Cancel keeps it running.`))
      await api("previews/" + t.preview, "DELETE").catch(onError);
  }
  tabs.close(i);
}

type View =
  | { kind: "loading" }
  | {
      kind: "page";
      preview: Preview;
      grant: string;
      mode: PreviewMode;
      // The section the frame opens at (page.html#compare).
      anchor?: string;
    }
  | { kind: "stopped" }
  | { kind: "error"; message: string };

function TabView({
  session,
  cwd,
  tab,
  onUpdate,
  onClose,
  expanded,
  onExpand,
  onError,
}: {
  session: string;
  cwd: string;
  tab: PreviewTab;
  onUpdate: (patch: Partial<PreviewTab>) => void;
  onClose: () => void;
  expanded: boolean;
  onExpand: (expanded: boolean) => void;
  onError: (e: unknown) => void;
}) {
  const [view, setView] = useState<View>({ kind: "loading" });
  // Bumped to load the page again.
  const [load, setLoad] = useState(0);
  // The file as it was when shown, to tell when it changed.
  const [shownStamp, setShownStamp] = useState<string | undefined>();
  const [viewport, setViewport] = useState<ViewportId>(storedViewport);
  // The ⋯ menu, open below its button.
  const [more, setMore] = useState<{ x: number; y: number }>();
  const stage = useRef<HTMLDivElement>(null);
  const root = useRef<HTMLDivElement>(null);
  const [size, setSize] = useState({ w: 0, h: 0 });
  const frameName = `preview-frame-${load}`;
  // The frame is loading its page (shown on the reload button and as a
  // bar), and a stopped service is being started.
  const [frameBusy, setFrameBusy] = useState(true);
  const [starting, setStarting] = useState(false);
  // The file is open in the text editor (in place of its page).
  const [editing, setEditing] = useState(false);
  // The pages the frame showed, for Back and Forward (frameHistory.ts);
  // started again with each frame.
  const frame = useRef<HTMLIFrameElement>(null);
  const [nav, setNav] = useState(emptyHistory);
  // The frame's page said where it is since the frame last loaded.
  const reported = useRef(false);
  // The panel moved the frame within its document (to an #anchor): Chrome
  // still fires the frame's load, which is not a new page.
  const sameDocument = useRef(false);
  // The section the latest link to this page named: each (re)load of the
  // frame opens there, and a link while the page is shown moves it (below).
  const anchor = useRef(tab.anchor);
  anchor.current = tab.anchor;
  const jumped = useRef(tab.jump);

  useEffect(() => {
    let live = true;
    setView({ kind: "loading" });
    const page = (r: { preview: Preview; grant: string }) => {
      if (!live) return;
      setShownStamp(tab.stamp);
      setView({
        kind: "page",
        ...r,
        mode: previewMode(r.preview, location.host),
        anchor: anchor.current,
      });
    };
    const fail = (e: unknown) =>
      live &&
      setView({
        kind: "error",
        message: e instanceof Error ? e.message : String(e),
      });
    type Opened = { preview: Preview; grant: string };
    if (tab.kind === "file") {
      api<Opened>("previews", "POST", { session, kind: "file", path: tab.path })
        .then(page)
        .catch(fail);
    } else {
      // A running preview opens; an attached server is attached again; a
      // service the workbench started waits to be started again.
      const attach = () =>
        tab.command
          ? Promise.reject(new Error("stopped"))
          : api<Opened>("previews", "POST", {
              session,
              kind: "service",
              target: tab.target,
            }).then((r) => {
              onUpdate({ preview: r.preview.id, running: true });
              return r;
            });
      (tab.preview
        ? api<Opened>(`previews/${tab.preview}/authorize`, "POST", {}).catch(
            attach,
          )
        : attach()
      )
        .then(page)
        .catch((e) =>
          tab.command && String(e).includes("stopped")
            ? live && setView({ kind: "stopped" })
            : fail(e),
        );
    }
    return () => {
      live = false;
    };
  }, [session, load]);

  // A text file is shown here, from its text, not as a page.
  const asText =
    view.kind === "page" &&
    tab.kind === "file" &&
    !!tab.path &&
    !!view.preview.text &&
    !/\.(html?|svg|xhtml)$/i.test(tab.path);
  // A page on its preview origin is signed in by posting its grant into
  // the frame.
  useEffect(() => {
    if (view.kind !== "page") return;
    setFrameBusy(view.mode !== "unavailable" && !asText);
    // A page that never says it loaded stops showing as loading.
    const t = window.setTimeout(() => setFrameBusy(false), 20000);
    if (view.mode === "origin" && !asText)
      submitGrant(view.preview, view.grant, frameName, view.anchor);
    return () => clearTimeout(t);
  }, [view]);
  useEffect(() => {
    setNav(emptyHistory);
    reported.current = false;
    if (view.kind !== "page" || view.mode === "unavailable") return;
    const base = frameBase(view.preview, view.mode, location.origin);
    const onMessage = (e: MessageEvent) => {
      if (!frame.current || e.source !== frame.current.contentWindow) return;
      const r = navReport(e.data, base);
      if (!r) return;
      // A new document's own report, not a #anchor or the page's
      // history calls.
      if (r.load) {
        reported.current = true;
        sameDocument.current = false;
      }
      setNav((h) => report(h, r.url, r.replace));
    };
    window.addEventListener("message", onMessage);
    return () => window.removeEventListener("message", onMessage);
  }, [view, frameName]);
  const frameLoaded = (e: React.SyntheticEvent<HTMLIFrameElement>) => {
    // The empty page a frame starts with is not the page.
    try {
      if (e.currentTarget.contentWindow?.location.href === "about:blank")
        return;
    } catch {
      // Another origin: the page itself.
    }
    setFrameBusy(false);
    if (sameDocument.current) {
      sameDocument.current = false;
      return;
    }
    // A page says where it is as it is read, before it has loaded; one that
    // said nothing is another site, or too large to mark.
    window.setTimeout(() => {
      if (!reported.current) setNav(unknown);
      reported.current = false;
    }, 100);
  };
  useEffect(() => {
    if (tab.jump === jumped.current) return;
    jumped.current = tab.jump;
    // Still loading: the page opens at the latest section when it comes.
    if (
      !tab.anchor ||
      view.kind !== "page" ||
      view.mode === "unavailable" ||
      asText ||
      !frame.current
    )
      return;
    const to = frameAddress(
      view.preview,
      view.mode,
      load,
      location.origin,
      tab.anchor,
    );
    const here = nav.entries[nav.index];
    sameDocument.current = !!here && sameDoc(here, to);
    if (!sameDocument.current) setFrameBusy(true);
    try {
      frame.current?.contentWindow?.location.replace(to);
    } catch {
      setFrameBusy(false);
    }
  }, [tab.jump]);
  const goFrame = (step: -1 | 1) => {
    const to = go(nav, step);
    if (!to) return;
    const here = nav.entries[nav.index];
    sameDocument.current = !!here && sameDoc(here, to.url);
    setNav(to.history);
    if (!sameDocument.current) setFrameBusy(true);
    try {
      frame.current?.contentWindow?.location.replace(to.url);
    } catch {
      setFrameBusy(false);
    }
  };

  useLayoutEffect(() => {
    const el = stage.current;
    if (!el) return;
    const measure = () => setSize({ w: el.clientWidth, h: el.clientHeight });
    measure();
    const o = new ResizeObserver(measure);
    o.observe(el);
    return () => o.disconnect();
  }, [view.kind]);

  // Esc leaves the expanded view (full screen handles its own).
  useEffect(() => {
    if (!expanded) return;
    const onKey = (e: KeyboardEvent) => {
      if (
        e.key === "Escape" &&
        !e.defaultPrevented &&
        !document.fullscreenElement &&
        !inTerminal(e.target)
      )
        onExpand(false);
    };
    window.addEventListener("keydown", onKey);
    return () => window.removeEventListener("keydown", onKey);
  }, [expanded]);

  const pickViewport = (v: ViewportId) => {
    setViewport(v);
    try {
      localStorage.setItem(storageKey(VIEWPORT_KEY), v);
    } catch {
      // For this view only.
    }
  };
  const width = VIEWPORTS.find((v) => v.id === viewport)!.width;
  const scale = asText ? 1 : scaleFor(size.w, width);
  const changed =
    tab.kind === "file" &&
    !!shownStamp &&
    !!tab.stamp &&
    tab.stamp !== shownStamp;
  const page = view.kind === "page" ? view : null;
  const openTab = () => {
    if (!page) return;
    if (page.preview.fileUrl) {
      window.open(withBase(page.preview.fileUrl), "_blank", "noopener");
      return;
    }
    // A service on its preview origin: a new tab signed in with a grant of
    // its own (opened first, so the browser lets it open).
    const name = `preview-${page.preview.id}-${Date.now()}`;
    const w = window.open("about:blank", name);
    if (!w) return;
    api<{ preview: Preview; grant: string }>(
      `previews/${page.preview.id}/authorize`,
      "POST",
      {},
    )
      .then((r) => submitGrant(r.preview, r.grant, name))
      .catch((e) => {
        w.close();
        onError(e);
      });
  };
  const busy =
    view.kind === "loading" ||
    starting ||
    (view.kind === "page" && view.mode !== "unavailable" && frameBusy);
  const canNewTab =
    !!page &&
    (!!page.preview.fileUrl || page.mode === "origin") &&
    page.mode !== "unavailable";
  const canEdit =
    tab.kind === "file" && !!tab.path && !tab.missing && !!page?.preview.text;
  // Any file tab, whatever it shows, downloads as it is on disk.
  const canDownload = tab.kind === "file" && !!tab.path && !tab.missing;
  const expandButton = (
    <Button
      variant="ghost"
      size="icon"
      aria-label={expanded ? "Back to the conversation" : "Expand"}
      title={
        expanded
          ? "Back to the conversation (Esc)"
          : "Expand over the conversation"
      }
      onClick={() => onExpand(!expanded)}
    >
      {expanded ? <Minimize2 size={14} /> : <Maximize2 size={14} />}
    </Button>
  );
  const closeButton = (
    <Button
      variant="ghost"
      size="icon"
      aria-label="Close tab"
      title="Close tab"
      onClick={onClose}
    >
      <X size={14} />
    </Button>
  );

  // Editing: the editor takes the page's place (the page is unloaded), and
  // closing it loads the page again, as saved.
  if (editing && tab.path)
    return (
      <div className="preview-view" ref={root}>
        <TextEditor
          session={session}
          path={tab.path}
          controls={
            <>
              {expandButton}
              {closeButton}
            </>
          }
          onDone={() => {
            setEditing(false);
            setLoad((n) => n + 1);
          }}
          onSaved={(stamp) => {
            // Not "Updated" for its own save.
            setShownStamp(stamp);
            onUpdate({ stamp });
          }}
          onError={onError}
        />
      </div>
    );

  return (
    <div className="preview-view" ref={root}>
      <div className="preview-toolbar">
        <span title={tabLabel(tab)}>{tabLabel(tab)}</span>
        {changed && (
          <button
            className="preview-updated"
            onClick={() => setLoad((n) => n + 1)}
          >
            Updated · Reload
          </button>
        )}
        {canEdit && (
          <Button
            variant="ghost"
            size="sm"
            className="preview-edit"
            aria-label="Edit"
            title="Edit this file"
            onClick={() => setEditing(true)}
          >
            <SquarePen size={14} />
            <span>Edit</span>
          </Button>
        )}
        {!asText && (
          <select
            aria-label="Page width"
            value={viewport}
            onChange={(e) => pickViewport(e.target.value as ViewportId)}
          >
            {VIEWPORTS.map((v) => (
              <option key={v.id} value={v.id}>
                {v.width
                  ? `${v.label} ${v.width}${v.id === viewport && scale < 1 ? ` · ${Math.round(scale * 100)}%` : ""}`
                  : v.label}
              </option>
            ))}
          </select>
        )}
        {page && page.mode !== "unavailable" && !asText && (
          <>
            <Button
              variant="ghost"
              size="icon"
              aria-label="Back"
              title="Back"
              disabled={!canGo(nav, -1)}
              onClick={() => goFrame(-1)}
            >
              <ArrowLeft size={14} />
            </Button>
            <Button
              variant="ghost"
              size="icon"
              aria-label="Forward"
              title="Forward"
              disabled={!canGo(nav, 1)}
              onClick={() => goFrame(1)}
            >
              <ArrowRight size={14} />
            </Button>
          </>
        )}
        <Button
          variant="ghost"
          size="icon"
          aria-label="Reload"
          title={busy ? "Loading…" : "Reload"}
          aria-busy={busy}
          onClick={() => setLoad((n) => n + 1)}
        >
          <RefreshCw size={14} className={busy ? "spin" : undefined} />
        </Button>
        {expandButton}
        {(canDownload || canNewTab || document.fullscreenEnabled) && (
          <Button
            variant="ghost"
            size="icon"
            aria-label="More actions"
            title="More actions"
            aria-haspopup="menu"
            aria-expanded={!!more}
            // A second press closes the menu; the menu's own click-outside
            // would close it first and this click open it again.
            onPointerDown={(e) => more && e.stopPropagation()}
            onClick={(e) => {
              const r = e.currentTarget.getBoundingClientRect();
              setMore(more ? undefined : { x: r.right - 240, y: r.bottom + 4 });
            }}
          >
            <MoreHorizontal size={14} />
          </Button>
        )}
        {more && (
          <PreviewMenu
            x={more.x}
            y={more.y}
            path={canDownload ? absolutePath(tab.path!, cwd) : undefined}
            canNewTab={canNewTab}
            fullScreen={document.fullscreenEnabled}
            onDownload={() => void download(session, tab.path!).catch(onError)}
            onNewTab={openTab}
            onFullScreen={() =>
              void root.current?.requestFullscreen().catch(() => {})
            }
            onClose={() => setMore(undefined)}
          />
        )}
        {closeButton}
      </div>
      <div className="preview-stage" ref={stage} aria-busy={busy}>
        {busy && <div className="preview-progress" aria-hidden />}
        {view.kind === "loading" && <p className="preview-note">Loading…</p>}
        {view.kind === "error" && (
          <p className="preview-note warn">
            {tab.missing ? "This file is no longer there." : view.message}
          </p>
        )}
        {view.kind === "stopped" && (
          <div className="preview-note">
            <p>
              {tab.command} stopped (the workbench restarted, or it was
              stopped).
            </p>
            <Button
              size="sm"
              disabled={starting}
              onClick={() => {
                setStarting(true);
                api<{ preview: Preview; grant: string }>("previews", "POST", {
                  session,
                  kind: "service",
                  command: tab.command,
                  port: tab.port,
                })
                  .then((r) => {
                    onUpdate({ preview: r.preview.id, running: true });
                    setLoad((n) => n + 1);
                  })
                  .catch(onError)
                  .finally(() => setStarting(false));
              }}
            >
              {starting ? "Starting…" : "Start again"}
            </Button>
          </div>
        )}
        {page && page.mode === "unavailable" && !asText && (
          <p className="preview-note">
            Web services open only in a browser on the workbench computer, at{" "}
            {canonicalAddress(page.preview)}. Files open anywhere.
          </p>
        )}
        {page && asText && tab.path && (
          <TextView
            key={load}
            session={session}
            path={tab.path}
            line={tab.line}
            lineEnd={tab.lineEnd}
            jump={tab.jump}
            onError={(message) => setView({ kind: "error", message })}
          />
        )}
        {page && page.mode !== "unavailable" && !asText && (
          <iframe
            key={`${frameName}`}
            ref={frame}
            title="Preview"
            name={frameName}
            className={"preview-frame" + (width ? " sized" : "")}
            onLoad={frameLoaded}
            style={
              width
                ? {
                    width,
                    height: scale < 1 ? size.h / scale : size.h,
                    transform: scale < 1 ? `scale(${scale})` : undefined,
                    left: scale < 1 ? 0 : Math.max(0, (size.w - width) / 2),
                  }
                : undefined
            }
            {...(page.mode === "file"
              ? {
                  src: fileFrameSrc(page.preview.fileUrl, load, page.anchor),
                  sandbox: fileFrameSandbox(page.preview.entry),
                  referrerPolicy: "no-referrer" as const,
                }
              : {
                  sandbox:
                    "allow-scripts allow-same-origin allow-forms allow-downloads allow-popups",
                  referrerPolicy: "strict-origin" as const,
                })}
          />
        )}
      </div>
    </div>
  );
}

// Signs a preview origin in for one frame or window, by name.
// A section is kept through the server's redirect to the page, which names
// none.
function submitGrant(
  p: Preview,
  grant: string,
  target: string,
  anchor?: string,
) {
  const form = document.createElement("form");
  form.method = "POST";
  form.action = p.url + "/__authorize" + (anchor ? `#${anchor}` : "");
  form.target = target;
  const input = document.createElement("input");
  input.name = "grant";
  input.value = grant;
  form.appendChild(input);
  document.body.appendChild(form);
  form.submit();
  form.remove();
}

// The preview's less used actions. path: a file tab's absolute path, to
// copy and download (a service has none).
export function PreviewMenu({
  x,
  y,
  path,
  canNewTab,
  fullScreen,
  onDownload,
  onNewTab,
  onFullScreen,
  onClose,
}: {
  x: number;
  y: number;
  path?: string;
  canNewTab: boolean;
  fullScreen: boolean;
  onDownload: () => void;
  onNewTab: () => void;
  onFullScreen: () => void;
  onClose: () => void;
}) {
  const run = (action: () => void) => () => {
    onClose();
    action();
  };
  return (
    <PopupMenu x={x} y={y} label="More actions" onClose={onClose}>
      {({ copy, label }) => (
        <>
          {path && (
            <button
              type="button"
              role="menuitem"
              onClick={() => copy("Copy path", path)}
            >
              <Copy size={14} />
              <span>{label("Copy path")}</span>
            </button>
          )}
          {path && (
            <button type="button" role="menuitem" onClick={run(onDownload)}>
              <Download size={14} />
              <span>Download</span>
            </button>
          )}
          {canNewTab && (
            <button type="button" role="menuitem" onClick={run(onNewTab)}>
              <ExternalLink size={14} />
              <span>Open in a new tab</span>
            </button>
          )}
          {fullScreen && (
            <button type="button" role="menuitem" onClick={run(onFullScreen)}>
              <Maximize size={14} />
              <span>Full screen</span>
            </button>
          )}
        </>
      )}
    </PopupMenu>
  );
}
