import { useEffect, useRef } from "react";
import { inTerminal } from "../preview/terminal";

// How every light popup (a menu, the usage panel, a picker, the command
// list) closes: a press outside it, Esc, its button again, or another one
// opening. The open ones are kept in order, so Esc closes only the top one
// and never also the dialog under it or the running turn.

export type Layer = {
  // The popup, and the button that opens it (whose click closes it).
  inside: () => (Element | null | undefined)[];
  close: (esc: boolean) => void;
};

// under: the dialogs that were there before it, so not over it.
const layers: (Layer & { under: Element[] })[] = [];
// The presses that closed a popup: a dialog under it stays (ui/dialog.tsx).
const spent = new WeakSet<Event>();

export const closedPopup = (e: Event) => spent.has(e);

const holds = (layer: Layer, target: EventTarget | null) =>
  layer.inside().some((el) => !!el?.contains(target as Node | null));

const dialogs = () => [...document.querySelectorAll<Element>("[role=dialog]")];

// Whether a dialog opened from the popup lies over it and has the keys and
// presses. One the popup is in, or that is in the popup, does not.
const covered = (layer: (typeof layers)[number]) => {
  const own = layer.inside().filter((el): el is Element => !!el);
  return dialogs().some(
    (d) =>
      !layer.under.includes(d) &&
      !own.some((el) => d.contains(el) || el.contains(d)),
  );
};

export function onPress(e: Event) {
  for (const layer of [...layers].reverse()) {
    if (holds(layer, e.target)) return;
    if (covered(layer)) continue;
    spent.add(e);
    layer.close(false);
  }
}

export function onEscape(e: KeyboardEvent) {
  // Esc that ends an input method's composition, or goes to a shell.
  if (e.key !== "Escape" || e.isComposing || inTerminal(e.target)) return;
  if (e.repeat) return;
  const top = layers[layers.length - 1];
  if (!top || covered(top)) return;
  take(e);
  // Held down, the key repeats: those are not for what is under the popup.
  window.addEventListener("keydown", onRepeat, true);
  top.close(true);
}

const take = (e: Event) => {
  e.preventDefault();
  e.stopPropagation();
};
export function onRepeat(e: KeyboardEvent) {
  if (e.key === "Escape" && e.repeat) take(e);
  else window.removeEventListener("keydown", onRepeat, true);
}

// A press in a preview's frame reaches this page only as lost focus.
function onBlur() {
  setTimeout(() => {
    const frame = document.activeElement;
    if (frame?.tagName !== "IFRAME") return;
    for (const layer of [...layers])
      if (!holds(layer, frame) && !covered(layer)) layer.close(false);
  });
}

// Adds an open popup, closing the others; returns what takes it away.
export function addLayer(layer: Layer) {
  for (const other of [...layers]) other.close(false);
  if (!layers.length) {
    // Capturing on the window: before Radix's dialogs and the page's keys.
    window.addEventListener("pointerdown", onPress, true);
    window.addEventListener("keydown", onEscape, true);
    window.addEventListener("blur", onBlur);
  }
  const open = { ...layer, under: dialogs() };
  layers.push(open);
  return () => {
    const i = layers.indexOf(open);
    if (i < 0) return;
    layers.splice(i, 1);
    if (layers.length) return;
    window.removeEventListener("pointerdown", onPress, true);
    window.removeEventListener("keydown", onEscape, true);
    window.removeEventListener("blur", onBlur);
  };
}

// While open, closes the popup as above. onClose learns whether Esc did it,
// to put the focus back.
export function useDismiss(
  open: boolean,
  inside: Layer["inside"],
  onClose: Layer["close"],
) {
  const now = useRef({ inside, onClose });
  now.current = { inside, onClose };
  useEffect(() => {
    if (!open) return;
    return addLayer({
      inside: () => now.current.inside(),
      close: (esc) => now.current.onClose(esc),
    });
  }, [open]);
}
