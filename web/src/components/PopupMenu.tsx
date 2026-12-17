import {
  useEffect,
  useLayoutEffect,
  useRef,
  useState,
  type ReactNode,
} from "react";
import { createPortal } from "react-dom";
import { copyText } from "../lib/copy";
import { ManualCopyDialog } from "./ManualCopyDialog";

export type MenuTools = {
  // Copies value; its item (named label) says "Copied", then the menu
  // closes. A browser that refuses gets the text to copy by hand.
  copy: (label: string, value: string) => void;
  // The label an item shows: "Copied" once it copied.
  label: (label: string) => string;
};

// A menu at a point (a right click, below a button), kept on screen. A click
// elsewhere, Esc, leaving the window or resizing it closes it.
export function PopupMenu({
  x,
  y,
  width = 240,
  label,
  className,
  onClose,
  children,
}: {
  x: number;
  y: number;
  width?: number;
  label: string;
  className?: string;
  onClose: () => void;
  children: (tools: MenuTools) => ReactNode;
}) {
  const ref = useRef<HTMLDivElement>(null);
  const close = useRef(onClose);
  close.current = onClose;
  const [pos, setPos] = useState({ top: y, left: x });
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
    setPos({
      top: y + h > innerHeight - 8 ? Math.max(8, y - h) : y,
      left: Math.max(8, Math.min(x, innerWidth - width - 8)),
    });
  }, [x, y, width]);
  useEffect(() => {
    // The manual copy dialog owns the keys and clicks while it is open.
    if (manual !== null) return;
    const down = (e: PointerEvent) => {
      if (!ref.current?.contains(e.target as Node)) close.current();
    };
    const key = (e: KeyboardEvent) => {
      if (e.key === "Escape") {
        e.preventDefault();
        close.current();
      }
    };
    const away = () => close.current();
    document.addEventListener("pointerdown", down);
    document.addEventListener("keydown", key);
    document.addEventListener("fullscreenchange", away);
    window.addEventListener("blur", away);
    window.addEventListener("resize", away);
    ref.current?.querySelector("button")?.focus();
    return () => {
      document.removeEventListener("pointerdown", down);
      document.removeEventListener("keydown", key);
      document.removeEventListener("fullscreenchange", away);
      window.removeEventListener("blur", away);
      window.removeEventListener("resize", away);
    };
  }, [manual]);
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
