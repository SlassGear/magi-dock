// Generated from slassgear-vi-motion-lab by tools/export-app.mjs. Do not edit by hand.
import { useEffect, useMemo, useRef } from "react";
import { UNIT, UNITS, loading, logo, word, type UnitId } from "./mark.js";
import "./motion.css";

export { UNIT, UNITS, type Unit, type UnitId } from "./mark.js";

const unit = UNITS.find((u) => u.id === UNIT)!;

// React writes innerHTML again whenever the {__html} object changes, and that
// restarts every animation, so the object is kept for as long as the markup is.

/** A unit's cartridge. `still` stops the loop and leaves the hover kick, for lists. */
export function UnitLogo({
  id = UNIT,
  size,
  still = false,
}: {
  id?: UnitId;
  size: number;
  still?: boolean;
}) {
  const html = useMemo(
    () => ({ __html: logo(id, { size, compact: size < 48 }) }),
    [id, size],
  );
  return (
    <span
      className={still ? "sg-mark sg-still" : "sg-mark"}
      aria-hidden="true"
      dangerouslySetInnerHTML={html}
    />
  );
}

/** Cartridge and pixel wordmark for the top bar; the wordmark takes the text colour.
 *  Pass `still` while the app is working: without a GPU the loop takes CPU time from the work. */
export function UnitLockup({
  size = 36,
  scale = 2,
  still = false,
}: {
  size?: number;
  scale?: number;
  still?: boolean;
}) {
  const html = useMemo(
    () => ({ __html: logo(UNIT, { size, compact: true }) + word(UNIT, scale) }),
    [size, scale],
  );
  return (
    <span
      className={still ? "sg-lockup sg-still" : "sg-lockup"}
      role="img"
      aria-label={unit.name}
      dangerouslySetInnerHTML={html}
    />
  );
}

/** The cartridge going into its slot; `error` half ejects it and blinks red.
 *  `once` plays the insertion and then rests, for work that needs the CPU itself. */
export function UnitLoading({
  size = 120,
  error = false,
  once = false,
  label,
}: {
  size?: number;
  error?: boolean;
  once?: boolean;
  label?: string;
}) {
  const html = useMemo(
    () => ({ __html: loading({ size, error }) }),
    [size, error],
  );
  const name = label
    ? { role: "img", "aria-label": label }
    : { "aria-hidden": true };
  return (
    <span
      className={once ? "sg-mark sg-once" : "sg-mark"}
      {...name}
      dangerouslySetInnerHTML={html}
    />
  );
}

/** Nameplate with the 3D machine, loaded when it is first shown. */
export function UnitPlate({ lang }: { lang: "zh" | "en" }) {
  const host = useRef<HTMLDivElement>(null);
  useEffect(() => {
    let plate: { destroy(): void } | undefined;
    let gone = false;
    import("./plate.js").then(
      (module) => {
        if (!gone && host.current)
          plate = module.mountPlate(host.current, { lang });
      },
      // Without the picture the text around it still says everything.
      () => {},
    );
    return () => {
      gone = true;
      plate?.destroy();
    };
  }, [lang]);
  return <div ref={host} className="sg-plate" data-testid="about-unit-plate" />;
}
