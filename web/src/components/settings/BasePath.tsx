import { useEffect, useState } from "react";
import { api } from "../../lib/api";
import { BASE, stripBase } from "../../lib/base";
import { Button } from "../ui/button";
import { Input } from "../ui/input";

// The path prefix the pages are served under, for a reverse proxy that puts
// this workbench at https://example.com/aw1/ (internal/workbench/basepath.go).
// Saved, it applies at once; the page moves to the new address.

// The address of this page under another prefix.
export const movedTo = (
  next: string,
  loc: Pick<Location, "pathname" | "search">,
  base = BASE,
) => next + stripBase(loc.pathname, base).slice(1) + loc.search;

export function BasePath({ saved }: { saved?: string }) {
  const [value, setValue] = useState("");
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  useEffect(() => setValue(saved || "/"), [saved]);
  const dirty = saved !== undefined && value.trim() !== (saved || "/");
  const save = async () => {
    setBusy(true);
    setError("");
    try {
      const out = await api<{ basePath: string }>("settings/base-path", "PUT", {
        basePath: value,
      });
      location.assign(movedTo(out.basePath || "/", location));
    } catch (e) {
      setError(e instanceof Error ? e.message : String(e));
      setBusy(false);
    }
  };
  return (
    <section className="settings-section">
      <h3>Path prefix</h3>
      <form
        className="access-secret"
        onSubmit={(e) => {
          e.preventDefault();
          void save();
        }}
      >
        <label htmlFor="settings-base-path">Serve the pages under</label>
        <div className="secret-row">
          <Input
            id="settings-base-path"
            value={value}
            spellCheck={false}
            autoCapitalize="off"
            placeholder="/"
            onChange={(e) => setValue(e.target.value)}
          />
          <Button type="submit" disabled={busy || !dirty}>
            {busy ? "Saving…" : "Save"}
          </Button>
        </div>
        <p className="subtle">
          For a reverse proxy that puts this workbench under a path, such as
          /aw1/, with other services or workbenches on the same address. The
          proxy forwards the path as it is. Other addresses of the workbench
          (this computer's, a tunnel to its root) move to the prefix, so they
          keep working. Browser settings such as the theme are kept per prefix.
        </p>
        {error && (
          <p role="alert" className="error-text">
            {error}
          </p>
        )}
      </form>
    </section>
  );
}
