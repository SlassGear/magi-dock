// The path prefix the server serves the pages under ("/" or "/aw1/";
// internal/workbench/basepath.go), from the page's meta tag. Every address
// of the workbench's own goes through here; the server also answers its API
// at the root, and its saved events name uploads as "/api/uploads/…".

const meta = () =>
  typeof document === "undefined"
    ? null
    : document.querySelector<HTMLMetaElement>('meta[name="workbench-base"]');

export const BASE = clean(meta()?.content);

function clean(v: string | undefined): string {
  if (!v || !v.startsWith("/")) return "/";
  return v.endsWith("/") ? v : v + "/";
}

// An address the server gave from its root ("/api/…", "/__files/…"), or a
// page's own ("/session/x"), under the prefix.
export const withBase = (path: string, base = BASE) =>
  path.startsWith("/") && !path.startsWith("//") && base !== "/"
    ? base + path.slice(1)
    : path;

// The API at "path" (no leading slash, as api() takes it).
export const apiUrl = (path: string, base = BASE) => base + "api/" + path;

// A page address without the prefix, as the routes know it.
export function stripBase(path: string, base = BASE): string {
  if (base === "/") return path;
  if (path.startsWith(base)) return "/" + path.slice(base.length);
  if (path + "/" === base) return "/";
  return path;
}

// The browser keeps one storage per host name: workbenches under other
// prefixes keep their settings apart. At the root, the keys stay as they
// were.
export const storageKey = (key: string, base = BASE) =>
  base === "/" ? key : base + key;
