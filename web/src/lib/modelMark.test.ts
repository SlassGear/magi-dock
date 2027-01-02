import { expect, it } from "vitest";
import { markLabel, markText } from "./modelMark";

it("names the model the server reported", () => {
  const mark = { reported: "gpt-6-luna" };
  expect(markLabel(mark)).toBe("Suspected: gpt-6-luna");
  expect(markText(mark)).toContain("server reported gpt-6-luna");
});

it("names what the model answered instead of Astra", () => {
  const mark = { answered: "GPT-6" };
  expect(markLabel(mark)).toBe("Suspected: GPT-6");
  expect(markText(mark)).toContain("answered “GPT-6”");
});
