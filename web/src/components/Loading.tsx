import { useEffect, useState, type ReactNode } from "react";
import { PixelChase } from "./pixel";

// Something that takes seconds, with what it is doing: the pixel ring, a
// line, how long it has run, and why it takes that long. Shown after a
// moment, so what is quick does not flash.
export function Loading({
  children,
  detail,
  wait = 300,
}: {
  children: ReactNode;
  detail?: ReactNode;
  wait?: number;
}) {
  const [since] = useState(() => Date.now());
  const [now, setNow] = useState(since);
  const [shown, setShown] = useState(!wait);
  useEffect(() => {
    const first = setTimeout(() => setShown(true), wait);
    const tick = setInterval(() => setNow(Date.now()), 1000);
    return () => {
      clearTimeout(first);
      clearInterval(tick);
    };
  }, [wait]);
  if (!shown) return null;
  const seconds = Math.floor((now - since) / 1000);
  return (
    <div className="loading-note">
      <PixelChase size={32} />
      <p role="status">{children}</p>
      <small>
        {detail}
        {seconds > 0 && <span aria-hidden> {seconds}s</span>}
      </small>
    </div>
  );
}
