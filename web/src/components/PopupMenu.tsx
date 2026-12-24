import {
  useEffect,
  useLayoutEffect,
  useRef,
  useState,
  type ReactNode,
} from "react";
import { createPortal } from "react-dom";
import { copyText } from "../lib/copy";
import { useDismiss } from "../lib/dismiss";
import { ManualCopyDialog } from "./ManualCopyDialog";

export type MenuTools = {
  // Copies value; its item (named label) says "Copied", then the menu
  // closes. A browser that refuses gets the text to copy by hand.
  copy: (label: string, value: string) => void;
  // The label an item shows: "Copied" once it copied.
  label: (label: string) => string;
};

// A menu at a point (a right click) or by the button that opens it, kept on
// screen. It closes as every popup does (lib/dismiss.ts), and when the window
// loses focus or changes size, as it would no longer be where it belongs.
export function PopupMenu({
  at,
  width = 240,
  label,
  className,
  onClose,
  children,
}: {
  // The point, or the button: below its right end, above it without room.
  at: { x: number; y: number } | Element;
  width?: number;
  label?: string;
  className?: string;
  onClose: () => void;
  children: (tools: MenuTools) => ReactNode;
}) {
  const ref = useRef<HTMLDivElement>(null);
  const close = useRef(onClose);
  close.current = onClose;
  const opener = "getBoundingClientRect" in at ? at : null;
  // Where the keyboard was, for a menu without a button.
  const before = useRef(document.activeElement);
  const [pos, setPos] = useState({ top: 0, left: 0 });
  const [copied, setCopied] = useState("");
  const [manual, setManual] = useState<string | null>(null);
  // Closes after "Copied"; cancelled with the menu, so it never closes the
  // next one (whose onClose may be the same).
  const closing = useRef(0);
  const live = useRef(true);
  useEffect(() => {
    live.current = true;
    return () => {
      live.current = false;
      clearTimeout(closing.current);
    };
  }, []);
  useLayoutEffect(() => {
    const h = ref.current?.offsetHeight ?? 0;
    let x, y, above;
    if ("getBoundingClientRect" in at) {
      const r = at.getBoundingClientRect();
      [x, y, above] = [r.right - width, r.bottom + 4, r.top - 4];
    } else [x, y, above] = [at.x, at.y, at.y];
    setPos({
      top: y + h > innerHeight - 8 ? Math.max(8, above - h) : y,
      left: Math.max(8, Math.min(x, innerWidth - width - 8)),
    });
  }, [at, width]);
  // The manual copy dialog owns the keys and clicks while it is open.
  const listening = manual === null;
  useDismiss(
    listening,
    () => [ref.current, opener],
    (esc) => {
      if (esc) ((opener ?? before.current) as HTMLElement | null)?.focus?.();
      close.current();
    },
  );
  useEffect(() => {
    if (!listening) return;
    const away = () => close.current();
    document.addEventListener("fullscreenchange", away);
    window.addEventListener("blur", away);
    window.addEventListener("resize", away);
    ref.current?.querySelector("button")?.focus();
    return () => {
      document.removeEventListener("fullscreenchange", away);
      window.removeEventListener("blur", away);
      window.removeEventListener("resize", away);
    };
  }, [listening]);
  const tools: MenuTools = {
    copy: (name, value) =>
      void copyText(value).then((ok) => {
        // Closed while copying: nothing left to say it on.
        if (!live.current) return;
        if (!ok) return setManual(value);
        setCopied(name);
        closing.current = window.setTimeout(() => close.current(), 700);
      }),
    label: (name) => (copied === name ? "Copied" : name),
  };
  // In full screen only the full-screen element is drawn.
  const host = document.fullscreenElement ?? document.body;
  return createPortal(
    <>
      <div
        ref={ref}
        className={"row-menu" + (className ? " " + className : "")}
        role="menu"
        aria-label={label}
        style={{ top: pos.top, left: pos.left, width }}
      >
        {children(tools)}
      </div>
      <ManualCopyDialog text={manual} onClose={onClose} container={host} />
    </>,
    host,
  );
}
