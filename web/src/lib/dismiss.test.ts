import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import {
  addLayer,
  closedPopup,
  onEscape,
  onPress,
  onRepeat,
  type Layer,
} from "./dismiss";

// Stand-in elements: what each holds, itself included.
type El = { contains: (o: unknown) => boolean; closest: () => null };
const el = (...kids: El[]): El => {
  const me: El = {
    contains: (o) => o === me || kids.some((k) => k.contains(o)),
    closest: () => null,
  };
  return me;
};
let dialogs: El[] = [];
let undo: (() => void)[] = [];
const open = (...inside: El[]) => {
  const close = vi.fn();
  const layer = { inside: () => inside, close } as unknown as Layer;
  const remove = addLayer(layer);
  undo.push(remove);
  return { close, remove };
};
const press = (target: El) => {
  const e = { target } as unknown as Event;
  onPress(e);
  return e;
};
const esc = (more: object = {}) => {
  const e = {
    key: "Escape",
    target: el(),
    preventDefault: vi.fn(),
    stopPropagation: vi.fn(),
    ...more,
  };
  onEscape(e as unknown as KeyboardEvent);
  return e;
};

describe("closing popups", () => {
  beforeEach(() => {
    dialogs = [];
    undo = [];
    vi.stubGlobal("window", {
      addEventListener: vi.fn(),
      removeEventListener: vi.fn(),
    });
    vi.stubGlobal("document", { querySelectorAll: () => dialogs });
  });
  afterEach(() => {
    undo.forEach((f) => f());
    vi.unstubAllGlobals();
  });

  it("closes on a press outside, not in the popup or on its button", () => {
    const item = el();
    const button = el();
    const p = open(el(item), button);
    expect(closedPopup(press(item))).toBe(false);
    press(button);
    expect(p.close).not.toHaveBeenCalled();
    expect(closedPopup(press(el()))).toBe(true);
    expect(p.close).toHaveBeenCalledExactlyOnceWith(false);
  });
  it("keeps one open: another one opening closes it", () => {
    const first = open(el());
    const second = open(el());
    expect(first.close).toHaveBeenCalledExactlyOnceWith(false);
    expect(second.close).not.toHaveBeenCalled();
  });
  it("takes Esc for the popup, so the turn is not interrupted", () => {
    const p = open(el());
    const e = esc();
    expect(p.close).toHaveBeenCalledExactlyOnceWith(true);
    expect(e.preventDefault).toHaveBeenCalled();
    expect(e.stopPropagation).toHaveBeenCalled();
  });
  it("leaves Esc alone with nothing open", () => {
    open(el()).remove();
    const e = esc();
    expect(e.preventDefault).not.toHaveBeenCalled();
    expect(e.stopPropagation).not.toHaveBeenCalled();
  });
  it("leaves Esc to an input method and to a terminal", () => {
    const p = open(el());
    esc({ isComposing: true });
    esc({ target: { closest: () => ({}) } });
    expect(p.close).not.toHaveBeenCalled();
  });
  it("waits under a dialog opened from it", () => {
    const p = open(el());
    dialogs = [el()];
    press(dialogs[0]);
    expect(esc().preventDefault).not.toHaveBeenCalled();
    expect(p.close).not.toHaveBeenCalled();
  });
  it("is not covered by a dialog that was open before it", () => {
    const popup = el();
    // Settings, with the routine's dialog and its project list over it.
    dialogs = [el(), el(popup)];
    const p = open(popup);
    esc();
    press(dialogs[1]);
    expect(p.close).toHaveBeenCalledTimes(2);
  });
  it("keeps a held Esc from what is under the popup", () => {
    const p = open(el());
    esc();
    p.remove();
    const held = {
      key: "Escape",
      repeat: true,
      preventDefault: vi.fn(),
      stopPropagation: vi.fn(),
    };
    onRepeat(held as unknown as KeyboardEvent);
    expect(held.stopPropagation).toHaveBeenCalled();
    const again = { ...held, repeat: false, stopPropagation: vi.fn() };
    onRepeat(again as unknown as KeyboardEvent);
    expect(again.stopPropagation).not.toHaveBeenCalled();
  });
  it("closes before the dialog it is in", () => {
    const popup = el();
    dialogs = [el(popup)];
    const p = open(popup);
    expect(esc().stopPropagation).toHaveBeenCalled();
    expect(closedPopup(press(dialogs[0]))).toBe(true);
    expect(p.close).toHaveBeenCalledTimes(2);
  });
  it("is not covered by a dialog inside it (the folder browser)", () => {
    const browser = el();
    dialogs = [browser];
    const p = open(el(browser));
    esc();
    expect(p.close).toHaveBeenCalledOnce();
  });
});
