import { createContext, useContext, useState } from "react";
import {
  ExternalLink,
  File as FileIcon,
  Film,
  Globe,
  Image as ImageIcon,
  ImageOff,
  LocateFixed,
} from "lucide-react";
import type { Media } from "./model";
import { stripBase, withBase } from "../lib/base";

// Preview hooks supplied by the workbench shell. Paths are relative to the
// session working directory; loopback URLs open in the preview panel.
// Paths are relative to the session's launch directory, or to base (the
// directory the agent was in) when given.
export type Env = {
  cwd: string;
  openUrl: (url: string) => void;
  // at: the lines a link pointed to (file.go:12, #L12-L20).
  openPath: (path: string, base?: string, at?: LineAt) => void;
  // An image or video's address; thumb: scaled down for the conversation.
  // stamp: the block showing it (see StampContext).
  media: (
    path: string,
    base?: string,
    stamp?: string,
    thumb?: boolean,
  ) => string | null;
  // On the workbench computer, shows the file or folder in its file manager;
  // anywhere else (another device, a tunnel), downloads it.
  reveal: (path: string, base?: string) => void;
  // Shows the file or folder in the preview panel's file list.
  locate: (path: string, base?: string) => void;
  // Whether this page runs on the workbench computer (reveal shows, rather
  // than downloads).
  here?: boolean;
  // Opens images and videos in the zoomable viewer.
  view: (items: ViewItem[], index: number) => void;
  // Sends a message as the composer would: into the running turn if there
  // is one (answers to an agent's questions).
  answer?: (text: string) => Promise<void>;
  // Codex's proposed plan: implement it in this session (leaving plan
  // mode), or in a new session that starts from the plan alone.
  implementPlan?: () => Promise<void>;
  implementPlanFresh?: (plan: string) => Promise<void>;
  // The user decided about the plan here (kept planning, or implemented it
  // in a new session): it no longer needs them.
  dismissPlan?: () => void;
  // Claude refused a session of another account: go on under the one signed
  // in now, or in a fork.
  continueAccount?: () => Promise<void>;
  fork?: () => Promise<void>;
  // Codex: allows once what its auto-review denied (Block.denied).
  allowDenied?: (review: string) => Promise<void>;
  // Forks the session up to and with a reply (Block.cut).
  forkAt?: (cut: string) => Promise<void>;
  // A subagent's own transcript, once the session list has it: Claude's by
  // agent id, Codex's by thread; and opening it.
  subagentSession?: (ref: {
    agentId?: string;
    threadId?: string;
  }) => string | undefined;
  openSession?: (id: string) => void;
  // Whether the session list has this session.
  listed?: (id: string) => boolean;
};

export type ViewItem = {
  kind: "image" | "video";
  src: string;
  title: string;
  path?: string;
  base?: string;
  // Shown in the conversation in place of src: the viewer loads src, the
  // original, only when opened.
  thumb?: string;
  // An image added to the message being written (its attachment key): a
  // marked-up copy takes its place.
  attachment?: string;
};

export const EnvContext = createContext<Env>({
  cwd: "",
  openUrl: (url) => window.open(url, "_blank", "noopener,noreferrer"),
  openPath: () => {},
  media: () => null,
  reveal: () => {},
  locate: () => {},
  view: () => {},
});
export const useEnv = () => useContext(EnvContext);

// The directory the agent was in for the block being rendered.
export const BaseContext = createContext<string | undefined>(undefined);
export const useBase = () => useContext(BaseContext);

// The block being rendered. A workspace image shown by a later block gets an
// address of its own, so the page fetches it again: agents rewrite files
// under the same name, and the browser reuses an image it holds by address.
export const StampContext = createContext<string | undefined>(undefined);
export const useStamp = () => useContext(StampContext);

const LOOPBACK =
  /^https?:\/\/(?:127\.\d+\.\d+\.\d+|localhost|\[::1\]|0\.0\.0\.0)(?::\d+)?(?:[/?#]|$)/i;
export const isLoopback = (url: string) => LOOPBACK.test(url);

export const RASTER = /\.(png|jpe?g|gif|webp|avif|bmp)$/i;
export const VIDEO = /\.(mp4|webm|mov|m4v)$/i;
export const isMedia = (path: string) => RASTER.test(path) || VIDEO.test(path);
export const PREVIEWABLE =
  /\.(png|jpe?g|gif|webp|avif|bmp|svg|ico|mp4|webm|mov|m4v|html?|pdf)$/i;
export const MARKDOWN = /\.(md|markdown|mdx)$/i;
// Text the preview panel shows as it is (Markdown drawn); the panel asks the
// server whether a file really is text before showing it so.
export const TEXT =
  /(?:^|\/)(?:makefile|dockerfile|license|readme|changelog|\.env[\w.-]*|\.gitignore|\.editorconfig)$|\.(?:md|markdown|mdx|txt|log|json|jsonl|ndjson|ipynb|ya?ml|toml|ini|cfg|conf|properties|env|csv|tsv|xml|go|mod|sum|rs|py|js|mjs|cjs|ts|tsx|jsx|vue|svelte|css|scss|less|sh|bash|zsh|fish|ps1|sql|rb|php|pl|java|kt|kts|gradle|swift|dart|c|h|cc|cpp|hpp|cs|lua|r|gd|gdshader|tscn|tres|glsl|wgsl|shader|proto|graphql|diff|patch|lock|dockerfile|makefile)$/i;
// Whether a path opens in the preview panel; anything else is shown in its
// file list.
export const opensInPanel = (path: string) =>
  !path.endsWith("/") && (PREVIEWABLE.test(path) || TEXT.test(path));

// The lines a link points to, written after the path as editors and both
// CLIs do: file.go:12, :12:5, :12-20, :12:5-20:3, or GitHub's #L12, #L12C5,
// #L12-L20. Only a trailing reference counts; anything else stays the path.
// A page's section (page.html#compare) is its anchor, as written (the
// Markdown renderer has already escaped it for a URL).
export type LineAt = { line?: number; end?: number; anchor?: string };
const LINE_REF =
  /(?::(\d+)(?::\d+)?(?:-(\d+)(?::\d+)?)?|#L(\d+)(?:C\d+)?(?:-L(\d+)(?:C\d+)?)?)$/;
// After a name with an extension, so notes#1 stays a name.
const ANCHOR = /\.[a-z0-9]+#([^/\\#]+)$/i;
export function splitLineRef(href: string): { path: string; at?: LineAt } {
  // A web address keeps its port and fragment (host:8080, #L12 on GitHub);
  // only file:// is a path.
  if (/^[a-z][\w+.-]*:\/\//i.test(href) && !/^file:\/\//i.test(href))
    return { path: href };
  const m = LINE_REF.exec(href);
  const a = m ? null : ANCHOR.exec(href);
  if (a) {
    const anchor = a[1];
    return { path: href.slice(0, -anchor.length - 1), at: { anchor } };
  }
  if (!m || m.index === 0) return { path: href };
  const line = Number(m[1] ?? m[3]);
  const end = Number(m[2] ?? m[4]) || undefined;
  if (!line) return { path: href };
  return {
    path: href.slice(0, m.index),
    at: end && end > line ? { line, end } : { line },
  };
}

// Map a path as written to one the server resolves: an absolute path under
// the launch directory is made relative (as the file list names it); any
// other path stays as written: absolute, ~/…, or relative to where the agent
// was. The server opens any file the workbench's user can read
// (docs/architecture.md#security).
export function workspacePath(path: string, cwd: string): string | null {
  let p = path.trim();
  if (/^file:\/\//i.test(p)) {
    // Taken as written, not by URL rules: an agent may put file:// before a
    // path with # or ? in it. With a host it is another computer's file.
    const local = /^file:\/\/(?:localhost)?(?=\/|[a-z]:[\\/])/i.exec(p);
    if (!local) return null;
    p = markdownPath(p.slice(local[0].length));
    // file:///C:/x on Windows
    if (/^\/[a-z]:\//i.test(p)) p = p.slice(1);
  }
  // A web address or other scheme is not a path; a drive letter is.
  if (p.startsWith("//")) return null;
  if (/^[a-z][\w+.-]*:/i.test(p) && !/^[a-z]:[\\/]/i.test(p)) return null;
  const root = cwd.replace(/\/$/, "");
  if (root && p.startsWith(root + "/")) p = p.slice(root.length + 1);
  p = p.replace(/^\.\//, "");
  return p || null;
}

// Why the server did not give an image, from its answer's status.
export const refusalOf = (status: number) =>
  status === 404 ? "not found" : status === 415 ? "not an image" : "";
// Said in full where there is room (the viewer, a tooltip).
export const refusalHint = (status: number) =>
  status === 404
    ? "The file is not there any more."
    : status === 415
      ? "The file is not an image or video the page can show."
      : "";

// Asks the server why an image did not load.
async function refusal(src: string) {
  if (!/^\/api\/(media|thumb)\?/.test(stripBase(src))) return 0;
  try {
    const r = await fetch(src, {
      headers: { Range: "bytes=0-0" },
      cache: "no-store",
    });
    return r.ok ? 0 : r.status;
  } catch {
    return 0;
  }
}

// A viewer item for a workspace image or video path.
export function pathItem(
  env: Env,
  path: string,
  base?: string,
  stamp?: string,
): ViewItem | null {
  const src = isMedia(path) ? env.media(path, base, stamp) : null;
  if (!src) return null;
  const video = VIDEO.test(path);
  return {
    kind: video ? "video" : "image",
    src,
    thumb: (!video && env.media(path, base, stamp, true)) || undefined,
    title: path,
    path,
    base,
  };
}

// Images and videos open in the viewer, pages, documents and text in the
// side panel, anything else is shown in the panel's file list (from there,
// in the file manager).
export function openWorkspacePath(
  env: Env,
  path: string,
  base?: string,
  at?: LineAt,
) {
  const item = pathItem(env, path, base);
  if (item) env.view([item], 0);
  else if (opensInPanel(path))
    at ? env.openPath(path, base, at) : env.openPath(path, base);
  else env.locate(path, base);
}

// What opening a path does, said on it.
export const openLabel = (path: string, at?: LineAt) =>
  isMedia(path)
    ? `View ${path}`
    : opensInPanel(path)
      ? `Preview ${path}` + (at ? ` at ${lineLabel(at)}` : "")
      : `Show ${path} in Files`;
const lineLabel = (at: LineAt) =>
  !at.line
    ? `#${markdownPath(at.anchor ?? "")}`
    : at.end
      ? `lines ${at.line}–${at.end}`
      : `line ${at.line}`;

export function PathChip({ path }: { path: string }) {
  const env = useEnv();
  const base = useBase();
  const rel = workspacePath(path, env.cwd);
  if (!rel) return <code>{path}</code>;
  const Icon = VIDEO.test(rel) ? Film : RASTER.test(rel) ? ImageIcon : FileIcon;
  return (
    <span className="path-chip-group">
      <button
        type="button"
        className="path-chip"
        title={openLabel(rel)}
        onClick={() => openWorkspacePath(env, rel, base)}
      >
        <Icon size={12} />
        {path}
      </button>
      <LocateButton path={rel} base={base} />
    </span>
  );
}

// Shows a path in the preview panel's file list (where its menu shows it in
// the file manager, or downloads it).
export function LocateButton({ path, base }: { path: string; base?: string }) {
  const env = useEnv();
  return (
    <button
      type="button"
      className="path-reveal"
      title="Show in Files"
      aria-label={`Show ${path} in Files`}
      onClick={() => env.locate(path, base)}
    >
      <LocateFixed size={12} />
    </button>
  );
}

// Inline code that names a file or folder: it keeps the terminal look, and
// opens as a link to it would (preview, or the panel's file list).
export const PATHLIKE =
  /^(?:~?\/|\.{1,2}\/)?[\w@.+-]+(?:\/[\w@.+-]+)+\/?$|^[\w@+-][\w@.+-]*\.(?:md|json|jsonl|ya?ml|toml|ini|cfg|conf|txt|log|csv|tsv|go|mod|sum|rs|py|ipynb|js|mjs|cjs|ts|tsx|jsx|css|scss|sh|bash|zsh|fish|sql|rb|java|kt|swift|c|h|cc|cpp|hpp|cs|lua|gd|gdshader|tscn|tres|glsl|wgsl|shader|lock|env|dockerfile|makefile|zip|tar|gz|wav|mp3|ogg|flac|blend|fbx|glb|gltf|obj|psd|kra|aseprite)$/i;

export function PathCode({ path }: { path: string }) {
  const env = useEnv();
  const base = useBase();
  const rel = workspacePath(path, env.cwd);
  if (!rel || /:\/\//.test(path)) return <code>{path}</code>;
  return (
    <code
      className="path-code"
      role="button"
      tabIndex={0}
      title={openLabel(rel)}
      onClick={() => openWorkspacePath(env, rel, base)}
      onKeyDown={(e) => {
        if (e.key === "Enter" || e.key === " ") {
          e.preventDefault();
          openWorkspacePath(env, rel, base);
        }
      }}
    >
      {path}
    </code>
  );
}

// A Markdown link's or image's path as the file is named: the renderer
// percent-encodes it (分镜.md → %E5%88%86….md, a space → %20). Addresses
// with a scheme are left as they are (workspacePath decodes file://).
export function markdownPath(path: string): string {
  if (!path.includes("%") || /^[a-z][\w+.-]*:/i.test(path)) return path;
  try {
    return decodeURIComponent(path);
  } catch {
    return path;
  }
}

export function UrlLink({
  href,
  children,
}: {
  href: string;
  children: React.ReactNode;
}) {
  const env = useEnv();
  const base = useBase();
  if (isLoopback(href))
    return (
      <span className="url-link">
        <a
          href={href}
          onClick={(e) => {
            e.preventDefault();
            env.openUrl(href);
          }}
        >
          {children}
        </a>
        <button
          type="button"
          className="url-preview"
          title="Open in preview panel"
          onClick={() => env.openUrl(href)}
        >
          <Globe size={11} /> Preview
        </button>
      </span>
    );
  if (/^https?:/i.test(href))
    return (
      <a href={href} target="_blank" rel="noopener noreferrer">
        {children}
        <ExternalLink size={11} className="inline-icon" />
      </a>
    );
  // A file link may name lines after the path (file.go:12).
  const { path, at } = splitLineRef(href);
  const rel = workspacePath(markdownPath(path), env.cwd);
  if (rel)
    return (
      <a
        href={"#" + rel}
        title={openLabel(rel, at)}
        onClick={(e) => {
          e.preventDefault();
          openWorkspacePath(env, rel, base, at);
        }}
      >
        {children}
      </a>
    );
  return <span>{children}</span>;
}

export function Thumb({
  src,
  title,
  onOpen,
  quiet,
  missing,
}: {
  src: string;
  title: string;
  onOpen: () => void;
  // Guessed from plain text: hide instead of showing a broken image.
  quiet?: boolean;
  // What a missing image says instead of its title.
  missing?: string;
}) {
  const [failed, setFailed] = useState(false);
  // The server's refusal status, once asked.
  const [status, setStatus] = useState(0);
  if (failed && quiet) return null;
  if (failed)
    return (
      <span className="media-missing" title={refusalHint(status) || undefined}>
        <ImageOff size={13} /> {missing ?? title}
        {refusalOf(status) && ` — ${refusalOf(status)}`}
      </span>
    );
  return (
    <button
      type="button"
      className="media-thumb"
      title={`View ${title}`}
      onClick={onOpen}
    >
      <img
        src={src}
        alt={title}
        loading="lazy"
        decoding="async"
        onError={() => {
          setFailed(true);
          if (!quiet) void refusal(src).then(setStatus);
        }}
      />
    </button>
  );
}

// Images added in the page, kept by the workbench (composer/attachments.ts).
const UPLOAD = /^\/api\/uploads\/[0-9a-f]{64}\.(png|jpg|webp)$/;
const omittedText = (bytes?: number) =>
  "Image omitted" + (bytes ? ` (${Math.round(bytes / 1024)} KB)` : "");

export function MediaList({
  media,
  quiet,
}: {
  media?: Media[];
  quiet?: boolean;
}) {
  const env = useEnv();
  const base = useBase();
  const stamp = useStamp();
  if (!media?.length) return null;
  // Everything viewable in this list forms one gallery in the viewer.
  const items: ViewItem[] = [];
  const slot = media.map((m) => {
    let item: ViewItem | null = null;
    if (m.kind === "data") item = { kind: "image", src: m.src, title: "Image" };
    else if (m.kind === "url" && UPLOAD.test(m.url))
      // Saved by the server from its root (uploads.go).
      item = { kind: "image", src: withBase(m.url), title: "Image" };
    else if (m.kind === "url" && /^(https?:|data:image\/)/i.test(m.url))
      // An inline image is named "Image", not by its data.
      item = {
        kind: "image",
        src: m.url,
        title: /^data:/i.test(m.url) ? "Image" : m.url,
      };
    else if (m.kind === "omitted" && UPLOAD.test("/api/uploads/" + m.upload))
      // Too large for the record sent here: the copy kept when it was added
      // in the page, if it is still kept.
      item = {
        kind: "image",
        src: withBase("/api/uploads/" + m.upload),
        title: "Image",
      };
    else if (m.kind === "path") {
      const rel = workspacePath(m.path, env.cwd);
      item = rel ? pathItem(env, rel, base, stamp) : null;
    }
    if (!item) return -1;
    items.push(item);
    return items.length - 1;
  });
  return (
    <div className="media-list">
      {media.map((m, i) => {
        const at = slot[i];
        const open = () => env.view(items, at);
        if (at >= 0 && items[at].kind === "video")
          return (
            <button
              key={i}
              type="button"
              className="media-video"
              title={`Play ${items[at].title}`}
              onClick={open}
            >
              <Film size={14} /> {items[at].title.split("/").pop()}
            </button>
          );
        if (at >= 0)
          return (
            <Thumb
              key={i}
              src={items[at].thumb ?? items[at].src}
              title={items[at].title}
              quiet={quiet && m.kind === "path"}
              missing={m.kind === "omitted" ? omittedText(m.bytes) : undefined}
              onOpen={open}
            />
          );
        switch (m.kind) {
          case "path":
            return <PathChip key={i} path={m.path} />;
          case "omitted":
            if (m.later)
              return (
                <span key={i} className="media-missing">
                  <ImageIcon size={13} /> Image not loaded yet
                </span>
              );
            return (
              <span key={i} className="media-missing">
                <ImageOff size={13} /> {omittedText(m.bytes)}
              </span>
            );
        }
        return null;
      })}
    </div>
  );
}

// Workspace media paths and URLs mentioned in plain output. A file:// address
// is taken whole: its escapes are not part of a path as written.
const MENTION =
  /(https?:\/\/[^\s'"<>)\]]+)|(file:\/\/[^\s\x00-\x1f'"`<>|｜\\)\],*，。、；：）」]+)|((?:\/|\.\/)?[\w.@~-]+(?:\/[\w.@~-]+)*\.(?:png|jpe?g|gif|webp|avif|bmp|svg|mp4|webm|mov|html?|pdf))\b/gi;
// A Markdown link or image: its target names the file. A label that is a
// file name ([a.png](file:///w/out/a.png)) would count as a second, relative
// path that is not there, and use up the list.
const MD_LINK = /!?\[[^\]\n]*\]\((<[^>\n]+>|[^)\s]+)(?:\s+"[^"\n]*")?\)/g;
const LINK_OR_MENTION = new RegExp(
  `${MD_LINK.source}|${MENTION.source}`,
  MENTION.flags,
);
// Up to the extension: a query or a section may follow it.
const TO_EXTENSION =
  /^.*\.(?:png|jpe?g|gif|webp|avif|bmp|svg|mp4|webm|mov|m4v|html?|pdf)(?![\w./-])/i;

// A reply shows up to 100 of the images it names (as thumbnails); a tool's
// output, where a listing can name hundreds, shows the first few.
export function mentions(text: string, cwd: string, max = 100) {
  const urls = new Set<string>();
  const paths = new Set<string>();
  for (const [, link, web, file, path] of text.matchAll(LINK_OR_MENTION)) {
    const target = link?.replace(/^<(.*)>$/, "$1");
    const url = web ?? target;
    if (url && isLoopback(url)) urls.add(url.replace(/[.,;:]+$/, ""));
    else if (path) {
      const rel = workspacePath(path, cwd);
      if (rel) paths.add(rel);
    } else if (target ?? file) {
      const named = target ?? file.replace(/[.;:]+$/, "");
      const rel = workspacePath(markdownPath(named), cwd);
      const shown = rel && TO_EXTENSION.exec(rel);
      if (shown) paths.add(shown[0]);
    }
    if (urls.size + paths.size >= max) break;
  }
  return { urls: [...urls], paths: [...paths] };
}

export function Mentions({ text, max }: { text?: string; max?: number }) {
  const env = useEnv();
  if (!text) return null;
  const { urls, paths } = mentions(text, env.cwd, max);
  if (!urls.length && !paths.length) return null;
  const images = paths.filter(isMedia);
  const others = paths.filter((p) => !isMedia(p));
  return (
    <div className="mentions">
      {images.length > 0 && (
        <MediaList
          quiet
          media={images.map((path) => ({ kind: "path", path }))}
        />
      )}
      {(urls.length > 0 || others.length > 0) && (
        <div className="chip-row">
          {urls.map((u) => (
            <button
              key={u}
              type="button"
              className="path-chip"
              onClick={() => env.openUrl(u)}
            >
              <Globe size={12} /> {u.replace(/^https?:\/\//, "")}
            </button>
          ))}
          {others.map((p) => (
            <PathChip key={p} path={p} />
          ))}
        </div>
      )}
    </div>
  );
}
