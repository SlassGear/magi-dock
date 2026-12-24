import { afterEach, describe, expect, it, vi } from "vitest";
import { differs, mayDiscard } from "./discard";

afterEach(() => vi.unstubAllGlobals());

describe("closing a form", () => {
  it("asks only when something changed", () => {
    const ask = vi.fn(() => false);
    vi.stubGlobal("confirm", ask);
    expect(mayDiscard(false)).toBe(true);
    expect(ask).not.toHaveBeenCalled();
    expect(mayDiscard(true)).toBe(false);
    ask.mockReturnValue(true);
    expect(mayDiscard(true)).toBe(true);
  });
  it("sees a value put back as unchanged", () => {
    const opened = { message: "", days: [1] };
    expect(differs({ ...opened, message: "x" }, opened)).toBe(true);
    expect(differs({ message: "", days: [1] }, opened)).toBe(false);
  });
});
