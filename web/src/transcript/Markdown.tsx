import { memo, useMemo } from "react";
import ReactMarkdown, {
  defaultUrlTransform,
  type Components,
  type Options,
} from "react-markdown";
import remarkGfm from "remark-gfm";
import { CopyButton } from "./CopyButton";
import { MermaidBlock } from "./MermaidBlock";
import { isMermaid, StreamingContext } from "./mermaid";
import {
  PATHLIKE,
  PREVIEWABLE,
  PathChip,
  PathCode,
  RASTER,
  Thumb,
  UrlLink,
  pathItem,
  useBase,
  useStamp,
  useEnv,
  workspacePath,
  markdownPath,
} from "./media";
import { rehypeLines, useHighlighter, type LineTarget } from "./highlight";
import { rehypeBlockWhitespace } from "./whitespace";

export { CopyButton };

type Plugins = NonNullable<Options["rehypePlugins"]>;

// The renderer drops addresses of schemes it does not know. A file:// one
// names a path on the workbench computer, and opens as that path would
// (UrlLink, MarkdownImage): never by the browser itself.
const urlTransform = (url: string) =>
  /^file:\/\//i.test(url) ? url : defaultUrlTransform(url);

const nodeText = (children: React.ReactNode): string =>
  Array.isArray(children)
    ? children.map(nodeText).join("")
    : typeof children === "string" || typeof children === "number"
      ? String(children)
      : children && typeof children === "object" && "props" in children
        ? nodeText(
            (children as { props: { children?: React.ReactNode } }).props
              .children,
          )
        : "";

function MarkdownImage({ src, alt }: { src?: string; alt?: string }) {
  const env = useEnv();
  const base = useBase();
  const stamp = useStamp();
  if (!src) return null;
  if (/^(https?:|data:image\/)/i.test(src))
    return (
      <button
        type="button"
        className="media-thumb"
        title="View image"
        onClick={() =>
          env.view([{ kind: "image", src, title: alt || "Image" }], 0)
        }
      >
        <img className="md-image" src={src} alt={alt ?? ""} loading="lazy" />
      </button>
    );
  const rel = workspacePath(markdownPath(src), env.cwd);
  const item = rel && RASTER.test(rel) ? pathItem(env, rel, base, stamp) : null;
  // Outside the working directory: says why when the server cannot show it
  // (missing, not an image).
  if (item && rel && /^(?:\/|~\/|[a-z]:[\\/])/i.test(rel))
    return (
      <Thumb
        src={item.thumb ?? item.src}
        title={rel}
        onOpen={() => env.view([item], 0)}
      />
    );
  if (item)
    return (
      <button
        type="button"
        className="media-thumb"
        title={`View ${rel}`}
        onClick={() => env.view([item], 0)}
      >
        <img
          src={item.thumb ?? item.src}
          alt={alt ?? rel ?? ""}
          loading="lazy"
          decoding="async"
        />
      </button>
    );
  return <PathChip path={markdownPath(src)} />;
}

const components: Components = {
  a: ({ href, children }) => <UrlLink href={href ?? ""}>{children}</UrlLink>,
  img: ({ src, alt }) => (
    <MarkdownImage src={typeof src === "string" ? src : undefined} alt={alt} />
  ),
  pre: ({ node, children }) => {
    // Fences that name a language are highlighted; Claude draws the others in
    // its inline-code color, Codex leaves them plain.
    const code = node?.children[0];
    const names =
      code?.type === "element" && Array.isArray(code.properties.className)
        ? (code.properties.className as string[])
        : [];
    const lang = names.find((c) => c.startsWith("language-"))?.slice(9);
    if (isMermaid(lang))
      return <MermaidBlock code={nodeText(children).replace(/\n$/, "")} />;
    return (
      <div
        className={"md-code" + (lang ? "" : " unlabeled")}
        data-lang={lang || undefined}
      >
        <CopyButton
          text={nodeText(children).replace(/\n$/, "")}
          label="Copy code"
        />
        <pre>{children}</pre>
      </div>
    );
  },
  code: ({ node, className, children }) => {
    const inline =
      node?.position && node.position.start.line === node.position.end.line;
    const value = nodeText(children);
    if (inline && !className && !/\s/.test(value)) {
      if (PREVIEWABLE.test(value)) return <PathChip path={value} />;
      if (PATHLIKE.test(value)) return <PathCode path={value} />;
    }
    return <code className={className}>{children}</code>;
  },
  table: ({ children }) => (
    <div className="md-table">
      <table>{children}</table>
    </div>
  ),
};

export const Markdown = memo(function Markdown({
  text,
  streaming = false,
  lines,
}: {
  text: string;
  // Still being written: diagrams are drawn once it is complete.
  streaming?: boolean;
  // Number the lines of code blocks, marking the target ones (a file in the
  // preview panel).
  lines?: LineTarget;
}) {
  const highlight = useHighlighter(text);
  const line = lines?.line;
  const end = lines?.end;
  const numbered = !!lines;
  const rehypePlugins = useMemo<Plugins>(
    () => [
      rehypeBlockWhitespace,
      ...(highlight ?? []),
      ...(numbered ? [[rehypeLines, { line, end }] as Plugins[number]] : []),
    ],
    [highlight, numbered, line, end],
  );
  return (
    <div className="markdown">
      <StreamingContext.Provider value={streaming}>
        <ReactMarkdown
          remarkPlugins={[remarkGfm]}
          rehypePlugins={rehypePlugins}
          components={components}
          urlTransform={urlTransform}
          skipHtml
        >
          {text}
        </ReactMarkdown>
      </StreamingContext.Provider>
    </div>
  );
});
