import { useState } from "react";
import { Eye } from "lucide-react";
import { Markdown } from "../transcript/Markdown";

// Claude's AskUserQuestion options may carry a preview (a mockup, a snippet,
// a draft's full text), which Claude Code shows beside the options for the
// one under its cursor.
export type Previewed = { label: string; preview?: string };

// The option whose preview shows: the one pointed at, else the one with
// focus, else the picked one, else the first with a preview (Claude Code's
// cursor starts on the first option). Only options with a preview count.
export function shownOption(
  options: Previewed[],
  picked: string[],
  pointed?: string,
  focused?: string,
): Previewed | undefined {
  const find = (label?: string) =>
    options.find((o) => o.label === label && o.preview);
  return (
    find(pointed) ??
    find(focused) ??
    picked.map(find).find(Boolean) ??
    options.find((o) => o.preview)
  );
}

// Marks an option that has a preview.
export function PreviewMark() {
  return (
    <span
      className="preview-mark"
      title="Has a preview"
      aria-label="Has a preview"
    >
      <Eye size={12} />
    </span>
  );
}

// Which option an event came from: the buttons carry data-option.
const optionOf = (target: EventTarget | null) =>
  target instanceof Element
    ? (target.closest("[data-option]")?.getAttribute("data-option") ??
      undefined)
    : undefined;

// A question's option buttons (each with data-option={label}), and beside
// them (below, on a narrow card) the preview of the option shown, when any
// option has one. Pointing at or focusing an option shows its preview; the
// pane keeps it while the pointer or focus moves into the pane to read and
// scroll, and an option without a preview leaves it as it is. All previews are
// laid out over each other, so the pane is always as tall as the tallest: were
// it to change height, the card, which sits on the composer,
// would move the option from under the pointer.
export function QuestionChoices({
  options,
  picked,
  children,
}: {
  options: Previewed[];
  picked: string[];
  children: React.ReactNode;
}) {
  const [pointed, setPointed] = useState<string>();
  const [focused, setFocused] = useState<string>();
  if (!options.some((o) => o.preview)) return <>{children}</>;
  const shown = shownOption(options, picked, pointed, focused);
  const has = (label?: string) =>
    options.some((o) => o.label === label && o.preview);
  return (
    <div className="question-choices">
      <div
        className="question-choices-grid"
        onMouseOver={(e) => {
          const label = optionOf(e.target);
          if (has(label)) setPointed(label);
        }}
        onMouseLeave={() => setPointed(undefined)}
        onFocus={(e) => {
          const label = optionOf(e.target);
          if (has(label)) setFocused(label);
        }}
        onBlur={(e) => {
          if (!e.currentTarget.contains(e.relatedTarget as Node | null))
            setFocused(undefined);
        }}
      >
        <div className="question-options">{children}</div>
        {shown && (
          <div className="option-preview" role="region" aria-label="Preview">
            {options
              .filter((o) => o.preview)
              .map((o) => (
                <div
                  key={o.label}
                  className={
                    "option-preview-page" + (o === shown ? " shown" : "")
                  }
                >
                  <div className="option-preview-title">
                    Preview · {o.label}
                  </div>
                  <div className="option-preview-body">
                    <Markdown text={o.preview!} />
                  </div>
                </div>
              ))}
          </div>
        )}
      </div>
    </div>
  );
}
