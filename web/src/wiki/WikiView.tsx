import {
  useCallback,
  useEffect,
  useLayoutEffect,
  useMemo,
  useRef,
  useState,
} from "react";
import {
  BookOpen,
  ChevronRight,
  Copy,
  Menu,
  MessageSquare,
  Network,
  PanelRight,
  Search,
  X,
} from "lucide-react";
import { Button } from "../components/ui/button";
import { Markdown } from "../transcript/Markdown";
import {
  BaseContext,
  EnvContext,
  isMedia,
  type Env,
  type LineAt,
  type ViewItem,
} from "../transcript/media";
import { apiUrl } from "../lib/base";
import { checkAccess } from "../lib/api";
import { copyText } from "../lib/copy";
import { readStored, writeStored } from "../lib/stored";
import { LIST_SHOWN, ShowMoreLess, limited } from "../sidebar/limit";
import { ResizeHandle } from "../layout/ResizeHandle";
import {
  chooseColumn,
  DEFAULTS,
  fitColumns,
  LIMITS,
  loadColumns,
  saveColumns,
  type Column,
  type Fitted,
} from "./columns";
import { Graph } from "./Graph";
import {
  backlinkLine,
  buildModel,
  headings,
  INDEX,
  neighbourhood,
  resolveLink,
  search,
  slug,
  type Model,
  type Page,
  type Wiki,
} from "./model";
import { groupColor } from "./layout";
import "./wiki.css";

export const WIKI_DIR = "shared/wiki";
// The page list's groups the user closed.
const GROUPS_KEY = "workbench-wiki-groups";

export type WikiRoute = { path?: string; graph?: boolean };

// The phone layout (wiki.css): the page list is a drawer, the rest follows
// the page.
const PHONE = "(max-width: 850px)";

type Columns = {
  fitted: Fitted;
  phone: boolean;
  handle: (column: Column, label: string) => React.ReactNode;
};

const columnVars = (f: Fitted) => ({
  "--wiki-tree-w": f.tree + "px",
  "--wiki-rail-w": f.rail + "px",
  "--wiki-graph-w": f.graph + "px",
});

// The side columns' widths in the room `main` has. While a handle is dragged
// only the CSS variables change; the page is drawn again when it is let go.
function useColumns(main: React.RefObject<HTMLElement | null>): Columns {
  const [chosen, setChosen] = useState(loadColumns);
  const [room, setRoom] = useState({ width: 1200, phone: false });
  const widths = useRef(chosen);
  widths.current = chosen;
  const width = useRef(room.width);
  useLayoutEffect(() => {
    const el = main.current;
    if (!el) return;
    const measure = () => {
      width.current = el.clientWidth;
      const phone = matchMedia(PHONE).matches;
      setRoom((was) => {
        const same =
          was.phone === phone &&
          JSON.stringify(fitColumns(widths.current, was.width)) ===
            JSON.stringify(fitColumns(widths.current, width.current));
        return same ? was : { width: width.current, phone };
      });
    };
    measure();
    const ro = new ResizeObserver(measure);
    ro.observe(el);
    return () => ro.disconnect();
  }, [main]);
  const fitted = useMemo(
    () => fitColumns(chosen, room.width),
    [chosen, room.width],
  );
  const handle = (column: Column, label: string) => (
    <ResizeHandle
      side={column === "tree" ? "left" : "right"}
      width={fitted[column]}
      limits={LIMITS[column]}
      reset={DEFAULTS[column]}
      label={label}
      onResize={(v) => {
        const f = fitColumns({ ...chosen, [column]: v }, width.current);
        for (const [name, value] of Object.entries(columnVars(f)))
          main.current?.style.setProperty(name, value);
      }}
      onCommit={(v, reset) => {
        const next = reset
          ? { ...chosen, [column]: v }
          : chooseColumn(chosen, column, v, width.current);
        setChosen(next);
        setRoom((was) => ({ ...was, width: width.current }));
        saveColumns(next);
      }}
    />
  );
  return { fitted, phone: room.phone, handle };
}

type Load =
  | { state: "loading" }
  | { state: "error"; message: string }
  | { state: "ready"; model: Model };

// The wiki browser (docs/architecture.md#wiki-browser): the shared wiki,
// read only. Everything it holds (the pages, the model, the graph's layout)
// belongs to this view and goes when it closes; it asks the server again
// only when shown, when the window comes back into focus and when a
// background run ends, and an unchanged wiki answers 304.
export function WikiView({
  route,
  onRoute,
  onAsk,
  view,
  heading,
}: {
  route: WikiRoute;
  // push: a new history entry (another page); else replaced.
  onRoute: (to: WikiRoute, push?: boolean) => void;
  // Opens Moss with this message started (not sent).
  onAsk: (text: string) => void;
  view: (items: ViewItem[], index: number) => void;
  // The heading's first controls (the sessions toggle), as the
  // conversation has them.
  heading: React.ReactNode;
}) {
  // The shell's callbacks change with each of its renders; the pages' links
  // and the graph keep the same ones.
  const shell = useRef({ onRoute, view });
  shell.current = { onRoute, view };
  const go = useCallback(
    (to: WikiRoute, push?: boolean) => shell.current.onRoute(to, push),
    [],
  );
  const show = useCallback<Env["view"]>(
    (items, index) => shell.current.view(items, index),
    [],
  );
  const [load, setLoad] = useState<Load>({ state: "loading" });
  const tag = useRef("");
  useEffect(() => {
    let abort: AbortController | undefined;
    const fetchWiki = async () => {
      abort?.abort();
      const ctl = (abort = new AbortController());
      try {
        // The browser revalidates with the ETag it kept: an unchanged wiki
        // is a 304 it answers from its cache, and the model stays.
        const r = await fetch(apiUrl("wiki"), {
          signal: ctl.signal,
          cache: "no-cache",
        });
        checkAccess(r, "wiki");
        if (!r.ok) throw new Error((await r.text()).trim() || r.statusText);
        const etag = r.headers.get("ETag") ?? "";
        if (etag && etag === tag.current) return;
        const wiki = (await r.json()) as Wiki;
        tag.current = etag;
        setLoad({ state: "ready", model: buildModel(wiki) });
      } catch (e) {
        if (ctl.signal.aborted) return;
        setLoad((l) =>
          l.state === "ready"
            ? l
            : {
                state: "error",
                message: e instanceof Error ? e.message : String(e),
              },
        );
      }
    };
    void fetchWiki();
    const visible = () =>
      document.visibilityState === "visible" && void fetchWiki();
    window.addEventListener("focus", fetchWiki);
    document.addEventListener("visibilitychange", visible);
    // A background run (Moss updating its memory) may have changed it.
    window.addEventListener("workbench:changes", fetchWiki);
    return () => {
      abort?.abort();
      window.removeEventListener("focus", fetchWiki);
      document.removeEventListener("visibilitychange", visible);
      window.removeEventListener("workbench:changes", fetchWiki);
    };
  }, []);

  const model = load.state === "ready" ? load.model : undefined;
  const path = route.path ?? INDEX;
  const [query, setQuery] = useState("");
  const [drawer, setDrawer] = useState(false);
  const main = useRef<HTMLElement>(null);
  const columns = useColumns(main);
  // What is about the page has no column: a button shows it over the page.
  const railOver = columns.fitted.over && !columns.phone && !route.graph;
  const [railOpen, setRailOpen] = useState(false);
  // Neither outlasts its layout, nor the page it was opened on, however that
  // page was left.
  useEffect(() => setDrawer(false), [columns.phone]);
  useEffect(() => setRailOpen(false), [railOver, path]);
  useEffect(() => {
    if (!railOpen) return;
    const key = (e: KeyboardEvent) => {
      const t = e.target as HTMLElement | null;
      if (e.key !== "Escape" || t?.closest("input, [role=dialog], [role=menu]"))
        return;
      e.preventDefault();
      e.stopPropagation();
      setRailOpen(false);
    };
    window.addEventListener("keydown", key, true);
    return () => window.removeEventListener("keydown", key, true);
  }, [railOpen]);
  const searchRef = useRef<HTMLInputElement>(null);

  // "/" searches the wiki here, not the sidebar's sessions: taken before
  // the sidebar's own listener sees it.
  useEffect(() => {
    const key = (e: KeyboardEvent) => {
      const t = e.target as HTMLElement | null;
      if (e.key !== "/" || e.metaKey || e.ctrlKey || e.altKey) return;
      if (t?.closest("input, textarea, [contenteditable=true], [role=dialog]"))
        return;
      e.preventDefault();
      e.stopPropagation();
      searchRef.current?.focus();
    };
    window.addEventListener("keydown", key, true);
    return () => window.removeEventListener("keydown", key, true);
  }, []);

  const open = useCallback(
    (p: string) => {
      setDrawer(false);
      setRailOpen(false);
      go({ path: p === INDEX ? undefined : p }, true);
    },
    [go],
  );

  const page = model?.byPath.get(path);
  const title = route.graph ? "Graph" : (page?.title ?? path);

  return (
    <main
      ref={main}
      className="conversation wiki"
      aria-label="Wiki"
      style={columnVars(columns.fitted) as React.CSSProperties}
    >
      <header className="conversation-heading">
        {heading}
        {!route.graph && (
          <Button
            variant="ghost"
            size="icon"
            className="wiki-drawer-toggle"
            aria-label="Pages"
            aria-expanded={drawer}
            onClick={() => setDrawer(!drawer)}
          >
            <Menu size={17} />
          </Button>
        )}
        <div className="conversation-title">
          <BookOpen size={16} aria-hidden className="wiki-heading-icon" />
          <h2 title={route.graph ? undefined : `${WIKI_DIR}/${path}`}>
            <span className="wiki-crumb">Wiki</span>
            {(route.graph || path !== INDEX) && (
              <span className="wiki-crumb-sep">/</span>
            )}
            {(route.graph || path !== INDEX) && title}
          </h2>
        </div>
        <label className="wiki-search">
          <Search size={14} aria-hidden />
          <input
            ref={searchRef}
            type="search"
            placeholder={route.graph ? "Highlight pages" : "Search the wiki"}
            aria-label={route.graph ? "Highlight pages" : "Search the wiki"}
            value={query}
            onChange={(e) => setQuery(e.target.value)}
            onKeyDown={(e) => {
              if (e.key === "Escape") {
                setQuery("");
                e.currentTarget.blur();
              }
            }}
          />
        </label>
        {!route.graph && page && (
          <Button
            variant="ghost"
            size="sm"
            className="wiki-action wiki-ask"
            title="Ask Moss about this page: Moss keeps the wiki"
            onClick={() => onAsk(`About the wiki page ${WIKI_DIR}/${path}: `)}
          >
            <MessageSquare size={15} />
            <span>Ask Moss</span>
          </Button>
        )}
        {railOver && page && (
          <Button
            variant="ghost"
            size="icon"
            aria-label="About this page"
            title="About this page: links, outline and neighbours"
            aria-expanded={railOpen}
            onClick={() => setRailOpen(!railOpen)}
          >
            <PanelRight size={16} />
          </Button>
        )}
        <Button
          variant="ghost"
          size="sm"
          className="wiki-action"
          aria-pressed={!!route.graph}
          title={route.graph ? "Back to the pages" : "Graph of the wiki"}
          onClick={() =>
            go(
              route.graph
                ? { path: route.path }
                : { path: route.path, graph: true },
              true,
            )
          }
        >
          {route.graph ? <BookOpen size={15} /> : <Network size={15} />}
          <span className="wiki-toggle-label">
            {route.graph ? "Pages" : "Graph"}
          </span>
        </Button>
      </header>
      {load.state === "loading" ? (
        <div className="wiki-empty">Loading the wiki…</div>
      ) : load.state === "error" ? (
        <div className="wiki-empty" role="alert">
          {load.message}
        </div>
      ) : !load.model.pages.length ? (
        <div className="wiki-empty">
          The wiki is empty. Moss writes it in <code>{WIKI_DIR}</code> as you
          work together.
        </div>
      ) : route.graph ? (
        <GraphMode
          model={load.model}
          query={query}
          selected={route.path}
          columns={columns}
          onRoute={go}
          view={show}
        />
      ) : (
        <Reader
          model={load.model}
          path={path}
          query={query}
          drawer={drawer}
          columns={columns}
          railOver={railOver}
          railOpen={railOpen}
          onClose={() => {
            setDrawer(false);
            setRailOpen(false);
          }}
          onOpen={open}
          onClearQuery={() => setQuery("")}
          view={show}
        />
      )}
    </main>
  );
}

// The Env Markdown links and images go through: a wiki page opens here, an
// image or video in the viewer, and anything else is named, since the wiki
// browser shows only the wiki.
function useWikiEnv(
  model: Model,
  from: string,
  onPage: (path: string, anchor?: string) => void,
  onOutside: (path: string) => void,
  view: Env["view"],
): Env {
  return useMemo(() => {
    const has = (p: string) => model.byPath.has(p);
    // Paths reach the Env as written (cwd is empty: nothing is cut off).
    const target = (path: string, anchor?: string) =>
      resolveLink(from, path + (anchor ? "#" + anchor : ""), model.root, has);
    const media = (path: string) => {
      const t = target(path);
      if ((t.kind === "file" || t.kind === "page") && isMedia(t.path))
        return apiUrl("wiki/media?path=" + encodeURIComponent(t.path));
      return null;
    };
    const openPath = (path: string, _base?: string, at?: LineAt) => {
      const t = target(path, at?.anchor);
      if (t.kind === "page") onPage(t.path, t.anchor);
      else if (t.kind === "web")
        window.open(t.href, "_blank", "noopener,noreferrer");
      else onOutside(t.kind === "outside" ? t.path : model.root + "/" + t.path);
    };
    return {
      cwd: "",
      openUrl: (url: string) =>
        window.open(url, "_blank", "noopener,noreferrer"),
      openPath,
      media: (path, _base, _stamp, thumb) => (thumb ? null : media(path)),
      reveal: (path) => openPath(path),
      locate: (path) => openPath(path),
      view,
    };
  }, [model, from, onPage, onOutside, view]);
}

// One group of the page list: its first pages, the rest under Show more as
// in the sidebar (the open page stays listed), and closed or open as the
// user left it.
export function PageGroup({
  name,
  color,
  pages,
  path,
  onOpen,
}: {
  name: string;
  color: string;
  pages: Page[];
  path: string;
  onOpen: (path: string) => void;
}) {
  const [open, setOpen] = useState(() => readStored(GROUPS_KEY)[name] ?? true);
  const [limit, setLimit] = useState(LIST_SHOWN);
  const shown = limited(pages, limit, (p) => p.path === path);
  return (
    <div className="wiki-tree-group">
      <button
        type="button"
        className="wiki-group"
        aria-expanded={open}
        onClick={() => {
          setOpen(!open);
          writeStored(GROUPS_KEY, name, !open);
        }}
      >
        <i style={{ background: color }} aria-hidden />
        <span>{name}</span>
        {!open && <small>{pages.length}</small>}
        <ChevronRight size={12} className={open ? "chev open" : "chev"} />
      </button>
      {open && (
        <>
          {shown.map((p) => (
            <button
              key={p.path}
              type="button"
              className={"wiki-tree-item" + (p.path === path ? " current" : "")}
              aria-current={p.path === path ? "page" : undefined}
              title={p.path}
              onClick={() => onOpen(p.path)}
            >
              <span>{p.title}</span>
              {p.backlinks.length > 0 && (
                <small title={`${p.backlinks.length} pages link here`}>
                  {p.backlinks.length}
                </small>
              )}
            </button>
          ))}
          <ShowMoreLess
            total={pages.length}
            shown={shown.length}
            limit={limit}
            setLimit={setLimit}
            depth={0}
          />
        </>
      )}
    </div>
  );
}

function Reader({
  model,
  path,
  query,
  drawer,
  columns,
  railOver,
  railOpen,
  onClose,
  onOpen,
  onClearQuery,
  view,
}: {
  model: Model;
  path: string;
  query: string;
  drawer: boolean;
  columns: Columns;
  // What is about the page has no column of its own, and is shown over it.
  railOver: boolean;
  railOpen: boolean;
  // Closes the drawer and what is shown over the page.
  onClose: () => void;
  onOpen: (path: string) => void;
  onClearQuery: () => void;
  view: Env["view"];
}) {
  const page = model.byPath.get(path);
  const article = useRef<HTMLElement>(null);
  const body = useRef<HTMLDivElement>(null);
  const [outside, setOutside] = useState<string>();
  const [copied, setCopied] = useState(false);
  // A section to show once the page is drawn (a link's #anchor).
  const pendingAnchor = useRef<string | undefined>(undefined);

  const scrollTo = useCallback((anchor: string) => {
    const want = slug(anchor);
    const el = [
      ...(article.current?.querySelectorAll("h1, h2, h3, h4, h5, h6") ?? []),
    ].find((h) => slug(h.textContent ?? "") === want);
    el?.scrollIntoView({ block: "start" });
  }, []);
  const onPage = useCallback(
    (p: string, anchor?: string) => {
      if (p === path) {
        if (anchor) scrollTo(anchor);
        return;
      }
      pendingAnchor.current = anchor;
      onOpen(p);
    },
    [path, onOpen, scrollTo],
  );
  const onOutside = useCallback((p: string) => {
    setCopied(false);
    setOutside(p);
  }, []);
  const env = useWikiEnv(model, path, onPage, onOutside, view);

  useLayoutEffect(() => {
    setOutside(undefined);
    const a = pendingAnchor.current;
    pendingAnchor.current = undefined;
    if (a) scrollTo(a);
    else {
      article.current?.scrollTo({ top: 0 });
      body.current?.scrollTo({ top: 0 });
    }
  }, [path, scrollTo]);

  const hits = useMemo(
    () => (query.trim() ? search(model, query) : null),
    [model, query],
  );
  const outline = useMemo(
    () =>
      page ? headings(page.text).filter((h) => h.level > 1 && h.level < 4) : [],
    [page],
  );
  const near = useMemo(() => neighbourhood(model, path), [model, path]);
  const groupIndex = (g: string) => model.groups.indexOf(g);

  const tree = (
    <nav
      className={"wiki-tree" + (drawer ? " open" : "")}
      aria-label="Wiki pages"
    >
      {hits ? (
        <>
          <div className="wiki-group">
            {hits.length} {hits.length === 1 ? "page" : "pages"}
            <button type="button" className="wiki-clear" onClick={onClearQuery}>
              Clear
            </button>
          </div>
          {hits.map((h) => (
            <button
              key={h.path}
              type="button"
              className={"wiki-hit" + (h.path === path ? " current" : "")}
              onClick={() => onOpen(h.path)}
            >
              <span className="wiki-hit-title">{h.title}</span>
              <small>
                {h.snippet ? (
                  <>
                    {h.snippet[0]}
                    <mark>{h.snippet[1]}</mark>
                    {h.snippet[2]}
                  </>
                ) : (
                  h.path
                )}
              </small>
            </button>
          ))}
        </>
      ) : (
        model.groups.map((g) => (
          <PageGroup
            key={g}
            name={g}
            color={groupColor(groupIndex(g))}
            pages={model.pages.filter((p) => p.group === g)}
            path={path}
            onOpen={onOpen}
          />
        ))
      )}
      {model.truncated && (
        <p className="wiki-note">The wiki is larger than shown here.</p>
      )}
    </nav>
  );

  const rail = page && (!railOver || railOpen) && (
    <aside className="wiki-rail" aria-label="About this page">
      <section>
        <h3>Linked from ({page.backlinks.length})</h3>
        {page.backlinks.length ? (
          page.backlinks.map((b) => (
            <button
              key={b}
              type="button"
              className="wiki-link-row"
              onClick={() => onOpen(b)}
            >
              <span>{model.byPath.get(b)?.title ?? b}</span>
              <small>{backlinkLine(model, b, path)}</small>
            </button>
          ))
        ) : (
          <p className="wiki-note">No page links here.</p>
        )}
      </section>
      {outline.length > 0 && (
        <section className="wiki-outline">
          <h3>Outline</h3>
          {outline.map((h, i) => (
            <button
              key={i}
              type="button"
              className={"wiki-link-row level-" + h.level}
              onClick={() => {
                onClose();
                scrollTo(h.text);
              }}
            >
              <span>{h.text}</span>
            </button>
          ))}
        </section>
      )}
      {near.size > 1 && (
        <section>
          <h3>Neighbours</h3>
          <Graph
            model={model}
            ids={near}
            selected={path}
            compact
            onSelect={(p) => p !== path && onOpen(p)}
            onOpen={onOpen}
          />
        </section>
      )}
      {page.links.length > 0 && (
        <section>
          <h3>Links to ({page.links.length})</h3>
          {page.links.map((l) => (
            <button
              key={l}
              type="button"
              className="wiki-link-row"
              onClick={() => onOpen(l)}
            >
              <span>{model.byPath.get(l)?.title ?? l}</span>
            </button>
          ))}
        </section>
      )}
    </aside>
  );

  // On a narrow screen the body scrolls, the rail under the page.
  return (
    <div className={"wiki-body" + (railOver ? " rail-over" : "")} ref={body}>
      {(railOver ? railOpen : drawer) && (
        <div className="wiki-scrim" onClick={onClose} aria-hidden />
      )}
      {tree}
      <article className="wiki-page" ref={article}>
        {outside && (
          <div className="wiki-outside" role="status">
            <span>
              Outside the wiki: <code>{outside}</code>
            </span>
            <button
              type="button"
              title="Copy the path"
              onClick={() => void copyText(outside).then(setCopied)}
            >
              <Copy size={13} /> {copied ? "Copied" : "Copy"}
            </button>
            <button
              type="button"
              aria-label="Dismiss"
              onClick={() => setOutside(undefined)}
            >
              <X size={13} />
            </button>
          </div>
        )}
        {page ? (
          <>
            <div className="wiki-meta">
              <span>{`${WIKI_DIR}/${page.path}`}</span>
              <span>{page.group}</span>
              <span>{new Date(page.mtime).toLocaleDateString()}</span>
            </div>
            <EnvContext.Provider value={env}>
              <BaseContext.Provider value={undefined}>
                <Markdown text={page.text} />
              </BaseContext.Provider>
            </EnvContext.Provider>
          </>
        ) : (
          <div className="wiki-empty">
            <p>
              <code>{path}</code> is not a page of the wiki.
            </p>
            <Button variant="outline" size="sm" onClick={() => onOpen(INDEX)}>
              Open the index
            </Button>
          </div>
        )}
      </article>
      {rail}
      {!columns.phone && columns.handle("tree", "Resize the page list")}
      {!columns.phone &&
        !railOver &&
        page &&
        columns.handle("rail", "Resize what is about the page")}
    </div>
  );
}

function GraphMode({
  model,
  query,
  selected,
  columns,
  onRoute,
  view,
}: {
  model: Model;
  query: string;
  selected?: string;
  columns: Columns;
  onRoute: (to: WikiRoute, push?: boolean) => void;
  view: Env["view"];
}) {
  const [hideIndex, setHideIndex] = useState(true);
  const [labels, setLabels] = useState(true);
  const [hidden, setHidden] = useState<Set<string>>(() => new Set());
  const ids = useMemo(
    () =>
      model.pages
        .filter((p) => !(hideIndex && p.path === INDEX) && !hidden.has(p.group))
        .map((p) => p.path),
    [model, hideIndex, hidden],
  );
  const matches = useMemo(() => {
    if (!query.trim()) return undefined;
    return new Set(search(model, query, Infinity).map((h) => h.path));
  }, [model, query]);
  const page = selected ? model.byPath.get(selected) : undefined;
  const select = useCallback(
    (p?: string) => onRoute({ path: p, graph: true }),
    [onRoute],
  );
  const openPage = (p: string) =>
    onRoute({ path: p === INDEX ? undefined : p }, true);
  // A link in the page read here picks that page; one leading out of the
  // wiki does nothing here (the reader names it).
  const ignore = useCallback(() => {}, []);
  const env = useWikiEnv(model, page?.path ?? INDEX, select, ignore, view);
  const hubs = useMemo(
    () =>
      [...model.pages]
        .filter((p) => p.path !== INDEX)
        .sort((a, b) => b.backlinks.length - a.backlinks.length)
        .slice(0, 6),
    [model],
  );
  const edges = useMemo(
    () => model.pages.reduce((n, p) => n + p.links.length, 0),
    [model],
  );

  const stacked = columns.phone || columns.fitted.stacked;
  const [touch] = useState(() => matchMedia("(pointer: coarse)").matches);

  return (
    <div className={"wiki-body graph" + (stacked ? " stacked" : "")}>
      <div
        className="wiki-graph-stage"
        onClick={(e) => e.target === e.currentTarget && select(undefined)}
      >
        <Graph
          model={model}
          ids={ids}
          selected={page?.path}
          matches={matches}
          labels={labels}
          onSelect={(p) => select(p)}
          onOpen={openPage}
        />
        <div className="wiki-graph-options">
          <label>
            <input
              type="checkbox"
              checked={hideIndex}
              onChange={(e) => setHideIndex(e.target.checked)}
            />
            Hide the index
          </label>
          <label>
            <input
              type="checkbox"
              checked={labels}
              onChange={(e) => setLabels(e.target.checked)}
            />
            Titles
          </label>
        </div>
        <div className="wiki-graph-legend" role="group" aria-label="Groups">
          {model.groups.map((g, i) => (
            <button
              key={g}
              type="button"
              aria-pressed={!hidden.has(g)}
              title={hidden.has(g) ? `Show ${g}` : `Hide ${g}`}
              onClick={() => {
                const next = new Set(hidden);
                if (next.has(g)) next.delete(g);
                else next.add(g);
                setHidden(next);
              }}
            >
              <i style={{ background: groupColor(i) }} aria-hidden />
              {g}
            </button>
          ))}
        </div>
      </div>
      <aside
        className="wiki-rail"
        aria-label={page ? page.title : "About the wiki"}
      >
        {page ? (
          <>
            <div className="wiki-peek-actions">
              <Button size="sm" onClick={() => openPage(page.path)}>
                Open page
              </Button>
              <Button
                variant="ghost"
                size="sm"
                aria-label="Close"
                onClick={() => select(undefined)}
              >
                <X size={14} />
              </Button>
            </div>
            <div className="wiki-meta">
              <span>{page.path}</span>
              <span>
                {page.links.length} out · {page.backlinks.length} in
              </span>
            </div>
            <div className="wiki-peek">
              <EnvContext.Provider value={env}>
                <Markdown text={page.text} />
              </EnvContext.Provider>
            </div>
          </>
        ) : (
          <>
            <section>
              <h3>The wiki</h3>
              <div className="wiki-stats">
                <div>
                  <b>{model.pages.length}</b> pages
                </div>
                <div>
                  <b>{edges}</b> links
                </div>
                <div>
                  <b>{model.pages.filter((p) => !p.backlinks.length).length}</b>{" "}
                  not linked to
                </div>
                <div>
                  <b>{model.groups.length}</b> groups
                </div>
              </div>
            </section>
            <section>
              <h3>Most linked</h3>
              {hubs.map((p) => (
                <button
                  key={p.path}
                  type="button"
                  className="wiki-link-row"
                  onClick={() => select(p.path)}
                >
                  <span>{p.title}</span>
                  <small>{p.backlinks.length} pages link here</small>
                </button>
              ))}
            </section>
            <p className="wiki-note">
              {touch
                ? "Tap a page to read it here. Drag to move, pinch to zoom."
                : "Click a page to read it here, double-click to open it. Drag to move, scroll to zoom."}
            </p>
          </>
        )}
      </aside>
      {!stacked && columns.handle("graph", "Resize the page beside the graph")}
    </div>
  );
}
