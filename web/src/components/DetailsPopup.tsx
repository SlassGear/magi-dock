import { useRef, useState, type ReactNode } from "react";
import { useDismiss } from "../lib/dismiss";

// A popup under (or over) its own button, as a <details>: summary is the
// <summary>, children the popup, told whether it is open and how to close it.
export function DetailsPopup({
  className,
  summary,
  children,
}: {
  className: string;
  summary: ReactNode;
  children: (close: () => void, open: boolean) => ReactNode;
}) {
  const ref = useRef<HTMLDetailsElement>(null);
  const [open, setOpen] = useState(false);
  const close = () => ref.current?.removeAttribute("open");
  useDismiss(
    open,
    () => [ref.current],
    (esc) => {
      if (esc) ref.current?.querySelector("summary")?.focus();
      close();
    },
  );
  return (
    <details
      ref={ref}
      className={className}
      onToggle={(e) => {
        // A disclosure inside it reports its own toggle only.
        if (e.target === e.currentTarget) setOpen(e.currentTarget.open);
      }}
    >
      {summary}
      {children(close, open)}
    </details>
  );
}
