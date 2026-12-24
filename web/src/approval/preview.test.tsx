import { describe, expect, it } from "vitest";
import { renderToStaticMarkup } from "react-dom/server";
import { ApprovalCard, parseRequest } from "./ApprovalCard";
import { claudeAnswers } from "./answers";
import { shownOption } from "./OptionPreview";
import { claudeQuestions } from "../transcript/questions";
import { AskCard } from "../transcript/AskCard";

// Claude's AskUserQuestion options with previews, as Claude Code sends them.
const input = {
  questions: [
    {
      header: "Comment",
      multiSelect: false,
      question: "Which draft should be posted?",
      options: [
        {
          label: "Short",
          description: "Two lines.",
          preview: "## Short draft\n\nShipped in **#58**.",
        },
        { label: "Long", preview: "```\n+-------+\n| table |\n+-------+\n```" },
        { label: "Wait", description: "Post nothing yet." },
      ],
    },
  ],
};
const request = {
  request: { subtype: "can_use_tool", tool_name: "AskUserQuestion", input },
};

describe("option previews", () => {
  it("are kept from Claude's questions, on the card and in the conversation", () => {
    const parsed = parseRequest("claude", request, () => undefined);
    if (parsed.kind !== "questions") throw new Error(parsed.kind);
    expect(parsed.questions[0].options.map((o) => o.preview)).toEqual([
      "## Short draft\n\nShipped in **#58**.",
      "```\n+-------+\n| table |\n+-------+\n```",
      undefined,
    ]);
    expect(
      claudeQuestions(input)?.[0].options?.map((o) => Boolean(o.preview)),
    ).toEqual([true, true, false]);
  });

  it("show the option pointed at, else focused, else picked, else the first", () => {
    const options = input.questions[0].options;
    const label = (picked: string[], pointed?: string, focused?: string) =>
      shownOption(options, picked, pointed, focused)?.label;
    expect(label([])).toBe("Short");
    expect(label(["Long"])).toBe("Long");
    expect(label(["Short"], "Long")).toBe("Long");
    expect(label(["Short"], undefined, "Long")).toBe("Long");
    expect(label([], "Short", "Long")).toBe("Short");
    // An option without a preview leaves the pane as it is.
    expect(label(["Long"], "Wait")).toBe("Long");
    expect(label(["Wait"])).toBe("Short");
    expect(shownOption([{ label: "A" }], ["A"], "A")).toBeUndefined();
  });

  it("are drawn beside the options, with a mark on those that have one", () => {
    const html = renderToStaticMarkup(
      <ApprovalCard
        event={{
          seq: 1,
          session: "s",
          kind: "approval",
          time: "",
          data: { id: "q1", request },
        }}
        agent="claude"
        lookup={() => undefined}
        reply={async () => {}}
        onInterrupt={() => {}}
      />,
    );
    expect(html).toContain("Preview · Short");
    expect(html).toContain("<h2>Short draft</h2>");
    // Every preview is laid out, one shown: the card keeps its height.
    expect(html.match(/option-preview-page/g)).toHaveLength(2);
    expect(html.match(/option-preview-page shown/g)).toHaveLength(1);
    expect(html.match(/class="preview-mark"/g)).toHaveLength(2);
    const ask = renderToStaticMarkup(
      <AskCard
        agent="claude"
        id="t1"
        questions={claudeQuestions(input)!}
        state={{ status: "open", answers: {} }}
      />,
    );
    expect(ask).toContain("Preview · Short");
    expect(ask.match(/class="preview-mark"/g)).toHaveLength(2);
  });

  it("send Claude the picked option's preview with the note", () => {
    expect(
      claudeAnswers(
        { a: ["Short"], b: ["X"] },
        { b: "soon" },
        { a: "## Short draft" },
      ),
    ).toEqual({
      answers: { a: "Short", b: "X" },
      annotations: { a: { preview: "## Short draft" }, b: { notes: "soon" } },
    });
  });
});
