// The preview panel's Back and Forward: its own list of the pages a frame
// showed. A framed page is on another origin, so the panel can neither read
// where it is nor drive its history (which the browser shares with the
// workbench's routes); a script the workbench adds to framed HTML reports
// each address (internal/workbench/preview_nav.go), and the panel moves the
// frame with location.replace, which adds no history entry.
import { BASE, withBase } from "../lib/base";

export type FrameHistory = {
  // null: a page that said nothing (another site, a page too large to mark).
  entries: (string | null)[];
  index: number;
  // Where Back or Forward sent the frame, until it says it is there.
  going?: { url: string; index: number };
};

export const emptyHistory: FrameHistory = { entries: [], index: -1 };

// The frame says it shows url; replace: the page replaced its own entry
// (history.replaceState).
export function report(
  h: FrameHistory,
  url: string,
  replace = false,
): FrameHistory {
  if (h.going?.url === url) return { entries: h.entries, index: h.going.index };
  if (h.entries[h.index] === url) return { entries: h.entries, index: h.index };
  if (replace && h.index >= 0) {
    const entries = h.entries.slice();
    entries[h.index] = url;
    return { entries, index: h.index };
  }
  return {
    entries: [...h.entries.slice(0, h.index + 1), url],
    index: h.index + 1,
  };
}

// The frame loaded a page that said nothing.
export function unknown(h: FrameHistory): FrameHistory {
  if (h.going) return { entries: h.entries, index: h.going.index };
  return {
    entries: [...h.entries.slice(0, h.index + 1), null],
    index: h.index + 1,
  };
}

// The page Back (-1) or Forward (1) goes to, past pages that said nothing.
export function go(
  h: FrameHistory,
  step: -1 | 1,
): { history: FrameHistory; url: string } | null {
  for (let i = h.index + step; i >= 0 && i < h.entries.length; i += step) {
    const url = h.entries[i];
    if (url) return { history: { ...h, going: { url, index: i } }, url };
  }
  return null;
}

// Whether going from one address to another stays in the same document
// (only the #anchor differs), so no new page loads.
export const sameDoc = (from: string, to: string) =>
  from.split("#")[0] === to.split("#")[0] && to.includes("#");

export const canGo = (h: FrameHistory, step: -1 | 1) => go(h, step) !== null;

// Where a preview's own pages are: the file grant's folder on the
// workbench's address, or the preview's origin. Reports from anywhere else
// are ignored.
export function frameBase(
  p: { url: string; fileUrl?: string },
  mode: "file" | "origin",
  pageOrigin: string,
  base = BASE,
): string {
  if (mode === "file" && p.fileUrl) {
    // "/__files/<grant>/", under the workbench's path prefix.
    const url = withBase(p.fileUrl, base);
    const grant = url.indexOf("/__files/");
    const end = url.indexOf("/", grant + "/__files/".length);
    return pageOrigin + url.slice(0, end + 1);
  }
  return new URL(p.url).origin + "/";
}

// A report from a frame's script, if it is one.
export function navReport(
  data: unknown,
  base: string,
): { url: string; replace: boolean; load: boolean } | null {
  if (!data || typeof data !== "object") return null;
  const d = data as {
    type?: unknown;
    url?: unknown;
    replace?: unknown;
    load?: unknown;
  };
  if (d.type !== "aw-preview-nav" || typeof d.url !== "string") return null;
  if (!d.url.startsWith(base)) return null;
  return { url: d.url, replace: d.replace === true, load: d.load === true };
}

// A file preview's address: a reload asks again (?r=), and a link to a
// section opens the page there; another section only moves the page.
export function fileFrameSrc(
  url: string | undefined,
  load: number,
  anchor?: string,
  base = BASE,
) {
  // The server names the grant from its root (files.go).
  return (
    withBase(url ?? "", base) +
    (load ? `?r=${load}` : "") +
    (anchor ? `#${anchor}` : "")
  );
}

// Where a preview's page is, as the frame reports it, at a section: on the
// workbench's address (file mode) or on the preview's origin.
export function frameAddress(
  p: { url: string; entry: string; fileUrl?: string },
  mode: "file" | "origin",
  load: number,
  pageOrigin: string,
  anchor: string,
): string {
  const page =
    mode === "file"
      ? new URL(fileFrameSrc(p.fileUrl, load), pageOrigin)
      : new URL(p.entry, p.url);
  return page.href.split("#")[0] + "#" + anchor;
}
