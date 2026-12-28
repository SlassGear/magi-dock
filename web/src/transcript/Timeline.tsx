import {
  memo,
  useCallback,
  useEffect,
  useLayoutEffect,
  useMemo,
  useRef,
  useState,
} from "react";
import { elementScroll, useVirtualizer } from "@tanstack/react-virtual";
import {
  AlarmClock,
  MessagesSquare,
  ArrowDown,
  ArrowUp,
  ArrowUpRight,
  ChevronRight,
  FileText,
  GitFork,
  RotateCw,
} from "lucide-react";
import { splitFiles } from "./files";
import { routineLabel } from "../routines/when";
import { agentLabel, type AgentLabel } from "./agentMessage";
import { api } from "../lib/api";
import { openSessionLater } from "../lib/assistants";
import { PixelChase } from "../components/pixel";
import { Button } from "../components/ui/button";
import {
  formatDuration,
  record,
  type Block,
  type Step,
  type Tool,
} from "./model";
import type { State } from "./reducer";
import { CopyButton, Markdown } from "./Markdown";
import { DiagramCache, DiagramCacheContext } from "./mermaid";
import {
  BaseContext,
  MediaList,
  Mentions,
  StampContext,
  useEnv,
} from "./media";
import { toolDiff, toolSummary, toolTitle, unwrapShell } from "./summarize";
import { withContext, type DiffLine } from "./diff";
import { hasAnsi, parseAnsi } from "./ansi";
import { AskCard } from "./AskCard";
import { PlanPrompt } from "./PlanPrompt";
import { pendingPlan } from "./plans";
import { agyPendingPlan } from "./agy";
import { Following } from "./following";
import { forkPoints } from "./forks";
import { attentionSource, rowOf } from "./locate";
import {
  itemOf,
  progress,
  marksOf,
  withoutDetails,
  type Detail,
  type Item,
  type Work,
} from "./details";
import { ATTENTION_SHORT } from "../attention";
import type { Agent } from "./model";
import {
  askStates,
  claudeQuestions,
  parseAnswers,
  type AskState,
} from "./questions";

const ESTIMATE: Record<string, number> = {
  user: 64,
  assistant: 90,
  tool: 46,
  thinking: 30,
  plan: 90,
  notice: 28,
  error: 40,
  turn: 34,
  work: 34,
};

export { formatDuration };

function layout(state: State) {
  const rows: Block[] = [];
  const kids = new Map<string, Block[]>();
  for (const k of state.keys) {
    const b = state.blocks.get(k)!;
    if (b.parent && state.blocks.has(b.parent)) {
      const list = kids.get(b.parent) ?? [];
      list.push(b);
      kids.set(b.parent, list);
      continue;
    }
    if (b.kind === "turn" && (b.durationMs ?? 0) < 1000) continue;
    rows.push(b);
  }
  return { rows, kids };
}

type RowProps = {
  block: Block;
  kids?: Block[];
  open: boolean;
  onToggle: (key: string) => void;
  // Codex questions: answered, skipped or still open (questions.ts).
  ask?: AskState;
  // Codex's plan still waiting for a decision (plans.ts).
  planPrompt?: boolean;
  // The last reply of a turn: a session can be forked here (forks.ts).
  forkable?: boolean;
};

function Fold({
  open,
  label,
  onClick,
}: {
  open: boolean;
  label: React.ReactNode;
  onClick: () => void;
}) {
  return (
    <button
      type="button"
      className="fold"
      aria-expanded={open}
      onClick={onClick}
    >
      {label}
      <ChevronRight
        size={12}
        className={open ? "fold-chevron open" : "fold-chevron"}
      />
    </button>
  );
}

// Tool output with its ANSI colors; plain text skips parsing.
export function AnsiText({ text }: { text: string }) {
  const segments = useMemo(() => parseAnsi(text), [text]);
  if (!hasAnsi(text)) return <>{text}</>;
  return (
    <>
      {segments.map((s, i) => (
        <span
          key={i}
          style={{
            color: s.style.fg,
            background: s.style.bg,
            fontWeight: s.style.bold ? 650 : undefined,
            fontStyle: s.style.italic ? "italic" : undefined,
            textDecoration: s.style.underline ? "underline" : undefined,
            opacity: s.style.dim ? 0.6 : undefined,
          }}
        >
          {s.text}
        </span>
      ))}
    </>
  );
}

function Lines({ text, limit = 200 }: { text: string; limit?: number }) {
  const [all, setAll] = useState(false);
  const lines = text.replace(/\n$/, "").split("\n");
  const shown = all ? lines : lines.slice(0, limit);
  return (
    <>
      <pre className="tool-output">
        <AnsiText text={shown.join("\n")} />
      </pre>
      {lines.length > limit && (
        <button type="button" className="more" onClick={() => setAll(!all)}>
          {all ? "Show less" : `Show all ${lines.length} lines`}
        </button>
      )}
    </>
  );
}

export function DiffView({
  lines,
  limit = 400,
}: {
  lines: DiffLine[];
  limit?: number;
}) {
  const [all, setAll] = useState(false);
  const trimmed = useMemo(() => withContext(lines), [lines]);
  const shown = all ? trimmed : trimmed.slice(0, limit);
  return (
    <>
      <div className="diff" role="table" aria-label="Changes">
        {shown.map((l, i) => (
          <div
            key={i}
            className={
              "diff-line op-" +
              (l.op === " "
                ? "ctx"
                : l.op === "+"
                  ? "add"
                  : l.op === "-"
                    ? "del"
                    : "hunk")
            }
          >
            <span className="diff-op">{l.op === "@" ? "" : l.op}</span>
            <span className="diff-text">{l.text}</span>
          </div>
        ))}
      </div>
      {trimmed.length > limit && (
        <button type="button" className="more" onClick={() => setAll(!all)}>
          {all ? "Show less" : `Show all ${trimmed.length} lines`}
        </button>
      )}
    </>
  );
}

function InputView({ input }: { input: unknown }) {
  if (input === undefined || input === null) return null;
  const entries: [string, unknown][] =
    typeof input === "object" && !Array.isArray(input)
      ? Object.entries(record(input))
      : [["input", input]];
  const visible = entries.filter(
    ([, v]) => v !== undefined && v !== null && v !== "",
  );
  if (!visible.length) return null;
  return (
    <dl className="tool-input">
      {visible.map(([k, v]) => {
        const value = typeof v === "string" ? v : JSON.stringify(v, null, 2);
        const block = value.includes("\n") || value.length > 120;
        return (
          <div key={k} className={block ? "kv block" : "kv"}>
            <dt>{k}</dt>
            <dd>
              {block ? (
                <pre>
                  {value.length > 20000 ? value.slice(0, 20000) + "\n…" : value}
                </pre>
              ) : (
                value
              )}
            </dd>
          </div>
        );
      })}
    </dl>
  );
}

function Steps({ steps }: { steps: Step[] }) {
  return (
    <ul className="steps">
      {steps.map((s, i) => (
        <li key={i} className={"step " + s.status}>
          <span className="step-box" aria-label={s.status}>
            {s.status === "completed"
              ? "☒"
              : s.status === "in_progress"
                ? "◐"
                : "☐"}
          </span>
          <span className="step-text">{s.text}</span>
        </li>
      ))}
    </ul>
  );
}

function ToolDetails({ tool, diff }: { tool: Tool; diff?: DiffLine[] }) {
  const input = record(tool.input);
  const command =
    typeof input.command === "string" ? unwrapShell(input.command) : undefined;
  return (
    <div className="tool-details">
      {command !== undefined && <pre className="tool-cmd">$ {command}</pre>}
      {diff ? (
        <DiffView lines={diff} />
      ) : (
        command === undefined && <InputView input={tool.input} />
      )}
      {tool.output && <Lines text={tool.output} />}
      <Mentions text={tool.output} max={6} />
      <details className="raw">
        <summary>Native record</summary>
        <pre>{JSON.stringify(tool.raw ?? tool, null, 2).slice(0, 50000)}</pre>
      </details>
    </div>
  );
}

function ChildLine({ block }: { block: Block }) {
  const env = useEnv();
  if (!block.tool) return null;
  const { name, arg } = toolTitle(block.tool, env.cwd);
  return (
    <div className={"child-line status-" + block.tool.status}>
      <span className="tool-dot">●</span>
      <span className="tool-name">{name}</span>
      {arg && <span className="tool-arg">({arg})</span>}
    </div>
  );
}

// Exported for tests.
export function ToolRow(props: RowProps) {
  const { block, ask } = props;
  // Claude's AskUserQuestion once its approval card is gone: answered, or
  // still answerable.
  const questions = useMemo(
    () =>
      block.tool?.name === "AskUserQuestion"
        ? claudeQuestions(block.tool.input)
        : undefined,
    [block.tool],
  );
  if (questions && ask && ask.status !== "pending")
    return (
      <div className="row assistant">
        <span className="mark">●</span>
        <div className="body">
          <AskCard
            agent="claude"
            id={block.key}
            questions={questions}
            state={ask}
          />
        </div>
      </div>
    );
  return <ToolRowBody {...props} />;
}

function ToolRowBody({ block, kids, open, onToggle }: RowProps) {
  const env = useEnv();
  const t = block.tool!;
  const { name, arg } = toolTitle(t, env.cwd);
  const diff = useMemo(() => toolDiff(t), [t]);
  const summary = toolSummary(t, diff);
  const tools = (kids ?? []).filter((k) => k.kind === "tool");
  const shownKids = open ? tools : tools.slice(-3);
  // Lines not shown: older ones while folded, and those not kept at all.
  const earlier = block.earlier ?? 0;
  const hidden = (open ? 0 : Math.max(0, tools.length - 3)) + earlier;
  // The subagent this call started, when its transcript is listed.
  const child =
    t.agentId || t.threadId
      ? env.subagentSession?.({ agentId: t.agentId, threadId: t.threadId })
      : undefined;
  const head = (
    <button
      type="button"
      className="tool-head"
      aria-expanded={open}
      onClick={() => onToggle(block.key)}
    >
      <span className="tool-name">{name}</span>
      {arg && <span className="tool-arg">({arg})</span>}
      {t.durationMs !== undefined && t.durationMs >= 1000 && (
        <span className="tool-time">{formatDuration(t.durationMs)}</span>
      )}
    </button>
  );
  return (
    <div className={"row tool status-" + t.status}>
      <span className="mark tool-dot" aria-label={t.status}>
        {t.status === "running" ? <PixelChase size={8} /> : "●"}
      </span>
      <div className="body">
        {child && env.openSession ? (
          <div className="tool-head-row">
            {head}
            <button
              type="button"
              className="subagent-link"
              title="Open the subagent's transcript"
              onClick={() => env.openSession!(child)}
            >
              Transcript
              <ArrowUpRight size={11} aria-hidden />
            </button>
          </div>
        ) : (
          head
        )}
        {block.steps ? (
          <Steps steps={block.steps} />
        ) : (
          <div className={"tool-summary " + (summary.tone ?? "")}>
            <span className="elbow">⎿</span>
            <div>
              {summary.lines.map((l, i) => (
                <div key={i} className="summary-line">
                  {l}
                </div>
              ))}
              {!open && summary.more ? (
                <button
                  type="button"
                  className="more"
                  onClick={() => onToggle(block.key)}
                >
                  … +{summary.more} lines
                </button>
              ) : null}
            </div>
          </div>
        )}
        {(tools.length > 0 || earlier > 0) && (
          <div className="tool-children">
            {hidden > 0 && (
              <div className="child-more">
                +{hidden}
                {block.earlierMore ? "+" : ""}{" "}
                {open ? "earlier tool uses not kept" : "more tool uses"}
              </div>
            )}
            {shownKids.map((k) => (
              <ChildLine key={k.key} block={k} />
            ))}
          </div>
        )}
        <MediaList media={t.media} />
        {open && <ToolDetails tool={t} diff={diff} />}
      </div>
    </div>
  );
}

function UserRow({ block, open, onToggle }: RowProps) {
  // Files added to it are lines that say where they are: shown as the files.
  // A routine's message is labeled with its name, not its first line.
  const routine = useMemo(() => routineLabel(block.text ?? ""), [block.text]);
  // Another agent's message: who sent it, and a link to its session.
  const agent = useMemo(
    () => (routine ? null : agentLabel(block.text ?? "")),
    [routine, block.text],
  );
  const { text: said, files } = useMemo(
    () =>
      splitFiles(
        routine ? routine.rest : agent ? agent.rest : (block.text ?? ""),
      ),
    [routine, agent, block.text],
  );
  const lines = said.split("\n");
  const long = lines.length > 12;
  // Answers to Codex's questions read as question and answer.
  const replies = useMemo(() => parseAnswers(block.text), [block.text]);
  return (
    <div className={"row user" + (block.sending ? " sending" : "")}>
      <span className="mark">›</span>
      <div className="body">
        {routine && (
          <span className="user-routine" title="Sent by a routine">
            <AlarmClock size={12} aria-hidden />
            {routine.kind} · {routine.name}
          </span>
        )}
        {agent && <AgentHead label={agent} />}
        {replies ? (
          <div className="user-replies">
            {replies.map((r, i) => (
              <div key={i} className="ask-answered">
                <span className="ask-question">{r.question}</span>
                <span className="ask-answer">{r.answer}</span>
              </div>
            ))}
          </div>
        ) : said || (!block.media?.length && !files.length) ? (
          <div className="user-text">
            {long && !open ? lines.slice(0, 12).join("\n") : said}
          </div>
        ) : null}
        {files.length > 0 && (
          <div className="user-files">
            {files.map((f, i) => (
              <span key={i} className="user-file" title={f.path}>
                <FileText size={13} />
                <span className="user-file-name">{f.name}</span>
                <small>{f.size}</small>
              </span>
            ))}
          </div>
        )}
        {block.sending && <div className="user-sending">Sending…</div>}
        {block.steered && (
          <div className="user-steered-line">
            <span className="user-steered" title="Sent into the running turn">
              Steered
            </span>
            {block.waiting && (
              <span className="user-waiting">
                Claude reads it at its next step
                {block.canSendNow && (
                  <button
                    type="button"
                    title="Take it in now, as Ctrl+X Ctrl+S in Claude Code: a running tool moves to the background, or the reply in progress stops"
                    onClick={() =>
                      window.dispatchEvent(
                        new CustomEvent("workbench:send-now", {
                          detail: block.steerId,
                        }),
                      )
                    }
                  >
                    Send now
                  </button>
                )}
              </span>
            )}
          </div>
        )}
        {long && !replies && (
          <button
            type="button"
            className="more"
            onClick={() => onToggle(block.key)}
          >
            {open ? "Show less" : `Show ${lines.length - 12} more lines`}
          </button>
        )}
        <MediaList media={block.media} />
      </div>
    </div>
  );
}

function ForkHere({ cut }: { cut: string }) {
  const { forkAt } = useEnv();
  const [busy, setBusy] = useState(false);
  if (!forkAt) return null;
  return (
    <button
      type="button"
      className="copy-button fork-here"
      aria-label="Fork from here"
      title="Fork from here: a new session with the conversation up to this reply. Files stay as they are now."
      disabled={busy}
      onClick={() => {
        setBusy(true);
        void forkAt(cut)
          .catch(() => {})
          .finally(() => setBusy(false));
      }}
    >
      <GitFork size={12} />
    </button>
  );
}

function AssistantRow({ block, ask, forkable }: RowProps) {
  if (block.questions?.length && ask)
    return (
      <div className="row assistant">
        <span className="mark">●</span>
        <div className="body">
          <AskCard
            agent="codex"
            id={block.key}
            questions={block.questions}
            state={ask}
          />
        </div>
      </div>
    );
  return (
    <div
      className={
        "row assistant" +
        (block.streaming ? " streaming" : "") +
        (block.cutOff ? " cut-off" : "")
      }
    >
      <span className="mark">●</span>
      <div className="body">
        <Markdown text={block.text ?? ""} streaming={block.streaming} />
        {block.streaming && <span className="caret" aria-hidden />}
        {/* Codex dropped it half written: its paths may be cut too. */}
        {block.cutOff && (
          <p className="cut-off-note">
            Cut off: a new message came in and Codex dropped this reply.
          </p>
        )}
        {!block.streaming && !block.cutOff && <Mentions text={block.text} />}
        {!block.streaming && block.text && (
          <div className="row-actions">
            <CopyButton text={block.text} label="Copy message" />
            {forkable && block.cut && <ForkHere cut={block.cut} />}
          </div>
        )}
      </div>
    </div>
  );
}

function ThinkingRow({ block, open, onToggle }: RowProps) {
  return (
    <div className={"row thinking" + (block.streaming ? " streaming" : "")}>
      <span className="mark">✻</span>
      <div className="body">
        <Fold
          open={open}
          label={block.streaming ? "Thinking…" : "Thought"}
          onClick={() => onToggle(block.key)}
        />
        {open && <div className="thinking-text">{block.text}</div>}
      </div>
    </div>
  );
}

function PlanRow({ block, planPrompt }: RowProps) {
  return (
    <div className="row plan">
      <span className="mark">●</span>
      <div className="body">
        <div className="tool-head static">
          <span className="tool-name">
            {block.steps ? "Update Plan" : "Plan"}
          </span>
        </div>
        {block.steps && block.text && (
          <div className="plan-note">{block.text}</div>
        )}
        {block.steps ? (
          <Steps steps={block.steps} />
        ) : (
          <Markdown text={block.text ?? ""} />
        )}
        {planPrompt && <PlanPrompt plan={block.text ?? ""} />}
      </div>
    </div>
  );
}

// Codex's auto-review denied this; the user may allow just this, once.
function AllowDenied({ review }: { review: string }) {
  const { allowDenied } = useEnv();
  const [busy, setBusy] = useState(false);
  if (!allowDenied) return null;
  return (
    <button
      type="button"
      className="goal-action allow-denied"
      disabled={busy}
      onClick={() => {
        setBusy(true);
        void allowDenied(review)
          .catch(() => {})
          .finally(() => setBusy(false));
      }}
    >
      Allow once
    </button>
  );
}

function NoticeRow({ block, open, onToggle }: RowProps) {
  const lines = (block.text ?? "").split("\n");
  // What can be allowed is shown whole.
  const long = lines.length > 6 && !block.denied;
  if (block.detail !== undefined)
    return (
      <div
        className={"row notice event" + (block.tone === "warn" ? " warn" : "")}
      >
        <span className="mark">◇</span>
        <div className="body">
          <button
            type="button"
            className="event-head"
            aria-expanded={open}
            onClick={() => onToggle(block.key)}
          >
            {block.label && <span className="event-label">{block.label}</span>}
            <span className="event-text">{block.text}</span>
            <ChevronRight
              size={12}
              className={open ? "fold-chevron open" : "fold-chevron"}
            />
          </button>
          {open && (
            <pre className="tool-output">
              <AnsiText text={block.detail ?? ""} />
            </pre>
          )}
        </div>
      </div>
    );
  if (block.markdown && block.from)
    // A message from another session or a subagent's report: read in full.
    return (
      <div className="row notice peer-message">
        <span className="mark">◇</span>
        <div className="body">
          <div className="peer-message-head">
            {block.label && <span className="event-label">{block.label}</span>}
            <span>{block.from}</span>
          </div>
          <Markdown text={block.text ?? ""} />
        </div>
      </div>
    );
  if (block.markdown)
    // Output of a local command (/context): tables and headings.
    return (
      <div className="row notice local-output">
        <span className="mark">⎿</span>
        <div className="body">
          <Markdown text={block.text ?? ""} />
        </div>
      </div>
    );
  return (
    <div className={"row notice" + (block.tone === "warn" ? " warn" : "")}>
      <span className="mark">⎿</span>
      <div className="body">
        <div className="notice-text">
          {long && !open ? lines.slice(0, 6).join("\n") : block.text}
        </div>
        {long && (
          <button
            type="button"
            className="more"
            onClick={() => onToggle(block.key)}
          >
            {open ? "Show less" : `… +${lines.length - 6} lines`}
          </button>
        )}
        {block.denied && <AllowDenied review={block.denied} />}
      </div>
    </div>
  );
}

// Paths in a block are relative to the directory its record was written in.
const Row = memo(function Row(props: RowProps) {
  return (
    <BaseContext.Provider value={props.block.cwd}>
      <StampContext.Provider value={props.block.key}>
        <RowBody {...props} />
      </StampContext.Provider>
    </BaseContext.Provider>
  );
});

function RowBody(props: RowProps) {
  switch (props.block.kind) {
    case "user":
      return <UserRow {...props} />;
    case "assistant":
      return <AssistantRow {...props} />;
    case "thinking":
      return <ThinkingRow {...props} />;
    case "tool":
      return <ToolRow {...props} />;
    case "plan":
      return <PlanRow {...props} />;
    case "error":
      return (
        <div className="row error" role="alert">
          <span className="mark">✗</span>
          <div className="body error-text-block">
            {props.block.text}
            {props.block.accountRefused && <AccountActions />}
          </div>
        </div>
      );
    case "turn":
      return (
        <div className="turn-divider">
          <span>Worked for {formatDuration(props.block.durationMs ?? 0)}</span>
        </div>
      );
    default:
      return <NoticeRow {...props} />;
  }
}

// What can be done when Claude does not continue a session of another
// account: never by itself.
function AccountActions() {
  const env = useEnv();
  const [busy, setBusy] = useState(false);
  const run = (act: () => Promise<void>) => {
    setBusy(true);
    act()
      .catch(() => {})
      .finally(() => setBusy(false));
  };
  if (!env.continueAccount) return null;
  return (
    <div className="error-actions">
      <Button
        size="sm"
        variant="outline"
        disabled={busy}
        onClick={() => run(env.continueAccount!)}
      >
        Continue with this account
      </Button>
      {env.fork && (
        <Button
          size="sm"
          variant="outline"
          disabled={busy}
          onClick={() => run(env.fork!)}
        >
          Fork
        </Button>
      )}
    </div>
  );
}

// The work behind a reply, folded (details.ts): how far it is while it
// runs, what it took afterwards.
export function WorkRow({
  work,
  open,
  waiting,
  startedAt,
  onToggle,
}: {
  work: Work;
  open: boolean;
  // It waits for the user (an approval, a question).
  waiting?: boolean;
  startedAt?: number | null;
  onToggle: (work: Work, open: boolean) => void;
}) {
  const env = useEnv();
  const [now, setNow] = useState(() => Date.now());
  useEffect(() => {
    if (!work.live || !startedAt) return;
    setNow(Date.now());
    const t = setInterval(() => setNow(Date.now()), 1000);
    return () => clearInterval(t);
  }, [work.live, startedAt]);
  const ms = work.live
    ? startedAt
      ? now - startedAt
      : undefined
    : work.durationMs;
  const time = ms !== undefined && ms >= 1000 ? formatDuration(ms) : "";
  const steps = work.steps
    ? `${work.steps} step${work.steps === 1 ? "" : "s"}`
    : "";
  const thought = work.members.some((b) => b.kind === "thinking");
  const head = work.live
    ? [waiting ? "Waiting for you" : "Working", time, steps]
    : work.interrupted
      ? ["Interrupted", time, steps]
      : [
          time
            ? // A stretch between two texts can be thinking alone.
              work.since !== undefined && thought && !work.steps
              ? `Thought for ${time}`
              : `Worked for ${time}`
            : work.steps
              ? "Worked"
              : thought
                ? "Thought"
                : "Details",
          steps,
        ];
  const { said, step } = work.live
    ? progress(work, env.cwd)
    : { said: "", step: "" };
  return (
    <div className={"row work" + (work.live ? " live" : "")}>
      <span className="mark">
        {work.live && !waiting ? <PixelChase size={8} /> : "✻"}
      </span>
      <div className="body">
        <button
          type="button"
          className="work-head"
          aria-expanded={open}
          title={open ? "Hide the details" : "Show the details"}
          onClick={() => onToggle(work, !open)}
        >
          <span className="work-line">
            {head.filter(Boolean).join(" · ")}
            <ChevronRight
              size={12}
              className={open ? "fold-chevron open" : "fold-chevron"}
            />
          </span>
          {!open && (said || step) && (
            <span className="work-now">
              {said && <span className="work-said">{said}</span>}
              {step && <span className="work-step">{step}</span>}
            </span>
          )}
        </button>
      </div>
    </div>
  );
}

// Pages loaded unasked while the folded conversation does not fill the view.
const MAX_FILL = 5;

// How many earlier pages to load looking for a question asked before them.
const MAX_HUNT = 20;

export function Timeline({
  state,
  agent,
  attention,
  verbose,
  details = "everything",
  running = false,
  waiting,
  startedAt,
  updating,
  onRetry,
  sent = 0,
  hasMore,
  loadingEarlier,
  empty,
  onLoadEarlier,
}: {
  state: State;
  agent?: Agent;
  // What the server says the session waits for (attention.go); a question
  // pending in the cards under the timeline is left out by the caller.
  attention?: string;
  verbose: boolean;
  // How much shows; the rest is folded (details.ts).
  details?: Detail;
  // The session's turn goes on, waits for the user, and since when.
  running?: boolean;
  waiting?: boolean;
  startedAt?: number | null;
  // What shows is the page kept from the last time: the record is being
  // read behind it, or could not be. Nothing in it can be answered.
  updating?: "reading" | "failed";
  onRetry?: () => void;
  // Goes up with each message the user sends: back to the end, to see it
  // and the answer.
  sent?: number;
  hasMore: boolean;
  loadingEarlier: boolean;
  // Over the timeline while it has nothing to show yet.
  empty?: React.ReactNode;
  onLoadEarlier: () => void;
}) {
  const ref = useRef<HTMLDivElement>(null);
  // Diagrams this session's view drew; dropped with it (Timeline is keyed
  // by session).
  const diagrams = useRef<DiagramCache | null>(null);
  diagrams.current ??= new DiagramCache();
  const { rows: blocks, kids } = useMemo(() => layout(state), [state]);
  const asks = useMemo(
    () =>
      askStates(updating ? [] : state.keys.map((k) => state.blocks.get(k)!)),
    [state, updating],
  );
  const forks = useMemo(
    () =>
      forkPoints(
        updating ? [] : state.keys.map((k) => state.blocks.get(k)!),
        running,
      ),
    [state, running, updating],
  );
  // Each agent shows a plan that waits for a decision its own way.
  const planKey = useMemo(() => {
    if (updating) return undefined;
    const blocks = state.keys.map((k) => state.blocks.get(k)!);
    return agent === "agy"
      ? agyPendingPlan(blocks, attention === "plan")
      : pendingPlan(blocks);
  }, [state, agent, attention, updating]);
  const source = useMemo(
    () =>
      attentionSource(
        state.keys.map((k) => state.blocks.get(k)!),
        asks,
        planKey,
        attention,
      ),
    [state, asks, planKey, attention],
  );
  const [open, setOpen] = useState<Set<string>>(() => new Set());
  const toggle = useCallback(
    (key: string) =>
      setOpen((s) => {
        const next = new Set(s);
        if (next.has(key)) next.delete(key);
        else next.add(key);
        return next;
      }),
    [],
  );
  const [follow] = useState(() => new Following());
  // Every scroll of the page's own goes through here, or elementScroll below.
  const scrollTo = (el: HTMLElement, top: number) => {
    el.scrollTop = top;
    follow.placed(el.scrollTop);
  };
  // Folded work the user opened, by the blocks it had then: it stays open as
  // it grows at either end.
  const [openWork, setOpenWork] = useState<Set<string>>(() => new Set());
  const isOpen = useCallback(
    (w: Work) => verbose || marksOf(w).some((k) => openWork.has(k)),
    [verbose, openWork],
  );
  const rows = useMemo<Item[]>(
    () =>
      details === "everything"
        ? blocks.map((b) => ({ key: b.key, kind: b.kind, block: b }))
        : withoutDetails(blocks, {
            level: details,
            running,
            asks,
            planKey,
            isOpen,
          }),
    [details, blocks, running, asks, planKey, isOpen],
  );
  const toggleWork = useCallback((w: Work, on: boolean) => {
    // Opened to be read from its start; work still going on is followed.
    if (on && !w.live) follow.on = false;
    setOpenWork((s) => {
      const next = new Set(s);
      const marks = marksOf(w);
      for (const k of marks) next.delete(k);
      if (on) for (const k of marks) next.add(k);
      return next;
    });
  }, []);
  const virtual = useVirtualizer({
    count: rows.length,
    getScrollElement: () => ref.current,
    estimateSize: (i) => ESTIMATE[rows[i]?.kind] ?? 60,
    overscan: 8,
    getItemKey: (i) => rows[i].key,
    scrollToFn: (offset, options, instance) => {
      elementScroll(offset, options, instance);
      if (instance.scrollElement)
        follow.placed(instance.scrollElement.scrollTop);
    },
  });
  const [behind, setBehind] = useState(false);
  const [nearTop, setNearTop] = useState(true);
  const earlier = useRef({ hasMore, loadingEarlier, onLoadEarlier });
  earlier.current = { hasMore, loadingEarlier, onLoadEarlier };
  const total = virtual.getTotalSize();
  const last = blocks[blocks.length - 1];
  const first = blocks[0]?.key;

  // The row of what the session waits for, and where it is from the view.
  const sourceRow = source ? rowOf(source, state.blocks, rows) : -1;
  const where = (() => {
    const el = ref.current;
    if (sourceRow < 0 || !el) return "";
    const m = virtual.measurementsCache[sourceRow];
    const height = virtual.scrollRect?.height ?? 0;
    if (!m || !height) return "";
    // Rows are placed below the timeline's own top padding.
    const top =
      (virtual.scrollOffset ?? 0) -
      parseFloat(getComputedStyle(el).paddingTop || "0");
    // Some of the card in sight is enough to see it.
    if (m.end < top + 40) return "above";
    if (m.start > top + height - 40) return "below";
    return "";
  })();
  const [located, setLocated] = useState("");
  const [hunt, setHunt] = useState(0);
  const [missed, setMissed] = useState(false);
  useEffect(() => setHunt(0), [attention]);
  useEffect(() => setMissed(false), [attention, source]);
  const timers = useRef<number[]>([]);
  const clearTimers = () => {
    timers.current.forEach((t) => window.clearTimeout(t));
    timers.current = [];
  };
  useEffect(() => clearTimers, []);

  // Take the reader to the row, mark it for a moment and put the keyboard
  // on its card (unless they went on elsewhere while it was looked for).
  const goTo = (index: number, focus = true) => {
    const el = ref.current;
    const key = rows[index]?.key;
    if (!el || !key) return;
    clearTimers();
    follow.on = false;
    const m = virtual.measurementsCache[index];
    virtual.scrollToIndex(index, {
      align: m && m.size > el.clientHeight * 0.8 ? "start" : "center",
    });
    setLocated(key);
    if (focus)
      timers.current.push(
        window.setTimeout(() => {
          const row = el.querySelector<HTMLElement>(
            `.vrow[data-key="${CSS.escape(key)}"]`,
          );
          const card = row?.querySelector<HTMLElement>(".approval");
          // A card that takes its own keys (the plan prompt) gets the focus
          // itself, so Space does not press an option it did not choose.
          const target =
            card && !card.hasAttribute("tabindex")
              ? (card.querySelector<HTMLElement>(
                  "button:not([disabled]), input:not([disabled]), textarea",
                ) ?? card)
              : card;
          target?.focus({ preventScroll: true });
        }, 350),
      );
    timers.current.push(
      window.setTimeout(() => setLocated((k) => (k === key ? "" : k)), 1600),
    );
  };

  // A question asked in an older page: load earlier pages, one at a time,
  // until it shows, history ends, a page fails or MAX_HUNT pages came.
  const asked = useRef<string | undefined>(undefined);
  useEffect(() => {
    if (!hunt || loadingEarlier) return;
    const before = asked.current;
    asked.current = undefined;
    const back = before !== undefined;
    if (sourceRow >= 0) {
      setHunt(0);
      const active = document.activeElement;
      goTo(
        sourceRow,
        !active ||
          active === document.body ||
          !!ref.current?.parentElement?.contains(active),
      );
    } else if (!hasMore || (back && hunt <= 1)) {
      setHunt(0);
      setMissed(true);
    } else if (back && before === (first ?? "")) {
      // Nothing came: the page failed (its error is shown).
      setHunt(0);
    } else {
      asked.current = first ?? "";
      if (back) setHunt(hunt - 1);
      onLoadEarlier();
    }
  }, [hunt, loadingEarlier, sourceRow, hasMore, first]);
  const unloaded =
    attention === "question" && !source && (hasMore || hunt > 0 || missed);

  // Keep the reading position when an older page is prepended, or the first
  // rows go.
  const reading = useRef<{ key: string; into: number } | null>(null);
  const previousFirst = useRef(first);
  useLayoutEffect(() => {
    const before = previousFirst.current;
    previousFirst.current = first;
    const el = ref.current;
    if (!el || !before || before === first) return;
    const index = itemOf(rows, before);
    if (index > 0)
      scrollTo(
        el,
        el.scrollTop + (virtual.getOffsetForIndex(index, "start")?.[0] ?? 0),
      );
    else if (index < 0 && !follow.on && reading.current) {
      // The page read took the place of the kept one and starts later.
      const { key, into } = reading.current;
      const at = rows.findIndex((r) => r.key === key);
      if (at >= 0)
        scrollTo(el, (virtual.getOffsetForIndex(at, "start")?.[0] ?? 0) + into);
    }
  }, [first]);

  // Folded, a page of history may be a few lines: load until the view is
  // full (there is nothing to scroll up for more otherwise).
  const filled = useRef(0);
  useEffect(() => {
    const el = ref.current;
    if (details === "everything" || !el || !hasMore || loadingEarlier) return;
    if (!el.clientHeight || total >= el.clientHeight) return;
    if (filled.current >= MAX_FILL) return;
    filled.current++;
    onLoadEarlier();
  }, [details, total, first, hasMore, loadingEarlier]);

  // Follow new output only while the reader is at the bottom.
  const toEnd = () => {
    const el = ref.current;
    if (el) scrollTo(el, el.scrollHeight);
  };
  useLayoutEffect(() => {
    if (follow.on) toEnd();
  }, [total, rows.length, last]);
  useLayoutEffect(() => {
    if (!follow.on) setBehind(true);
  }, [last]);
  // An approval card, a taller composer or a phone's keyboard takes room
  // from the timeline: the end stays in sight.
  useEffect(() => {
    const el = ref.current;
    if (!el) return;
    const watch = new ResizeObserver(() => {
      if (follow.on) toEnd();
    });
    watch.observe(el);
    return () => watch.disconnect();
  }, []);
  const back = () => {
    follow.on = true;
    setBehind(false);
    toEnd();
  };
  const seenSent = useRef(sent);
  useLayoutEffect(() => {
    if (seenSent.current === sent) return;
    seenSent.current = sent;
    back();
  }, [sent]);

  const onScroll = () => {
    const el = ref.current;
    if (!el) return;
    follow.scrolled(el);
    setNearTop(el.scrollTop < 400);
    const seen = virtual.getVirtualItems().find((v) => v.end > el.scrollTop);
    reading.current = seen
      ? { key: rows[seen.index].key, into: el.scrollTop - seen.start }
      : null;
    if (follow.on) setBehind(false);
    const e = earlier.current;
    if (el.scrollTop < 150 && e.hasMore && !e.loadingEarlier) e.onLoadEarlier();
  };

  return (
    <DiagramCacheContext.Provider value={diagrams.current}>
      <div className="timeline-wrap">
        {empty}
        <div ref={ref} className="timeline" onScroll={onScroll}>
          {((hasMore && nearTop) || loadingEarlier) && (
            <div className="load-earlier">
              <button
                type="button"
                disabled={loadingEarlier}
                onClick={onLoadEarlier}
              >
                {loadingEarlier
                  ? "Loading earlier messages…"
                  : "Load earlier messages"}
              </button>
            </div>
          )}
          <div className="timeline-inner" style={{ height: total }}>
            {virtual.getVirtualItems().map((v) => {
              const item = rows[v.index];
              const b = item.block;
              return (
                <div
                  key={v.key}
                  data-index={v.index}
                  data-key={item.key}
                  ref={virtual.measureElement}
                  className={
                    "vrow after-" +
                    (rows[v.index - 1]?.kind ?? "none") +
                    (item.key === located ? " located" : "")
                  }
                  style={{ transform: `translateY(${v.start}px)` }}
                >
                  {item.work && (
                    <WorkRow
                      work={item.work}
                      open={isOpen(item.work)}
                      waiting={waiting}
                      startedAt={
                        item.work.since ??
                        (item.work.later ? undefined : startedAt)
                      }
                      onToggle={toggleWork}
                    />
                  )}
                  {b && (
                    <Row
                      block={b}
                      kids={kids.get(b.key)}
                      open={verbose || open.has(b.key)}
                      onToggle={toggle}
                      ask={asks.get(b.key)}
                      planPrompt={b.key === planKey}
                      forkable={forks.has(b.key)}
                    />
                  )}
                </div>
              );
            })}
          </div>
        </div>
        {(where || unloaded) && attention && (
          <button
            type="button"
            className={
              "locate-attention" +
              ((hasMore && nearTop) || loadingEarlier ? " below-earlier" : "")
            }
            disabled={hunt > 0 || (missed && !source)}
            onClick={() =>
              sourceRow >= 0 ? goTo(sourceRow) : setHunt(MAX_HUNT)
            }
          >
            {where === "below" ? (
              <ArrowDown size={13} />
            ) : (
              <ArrowUp size={13} />
            )}
            {ATTENTION_SHORT[attention]}
            <span className="locate-action">
              {hunt > 0
                ? "Looking in earlier messages…"
                : missed && !source
                  ? "Not found in this session's history"
                  : "Show"}
            </span>
          </button>
        )}
        {updating === "reading" && !behind && (
          <div className="timeline-updating" role="status">
            Updating…
          </div>
        )}
        {updating === "failed" && (
          <button type="button" className="new-output" onClick={onRetry}>
            <RotateCw size={13} /> Shown as last seen · Try again
          </button>
        )}
        {behind && updating !== "failed" && (
          <button type="button" className="new-output" onClick={back}>
            <ArrowDown size={13} /> New output
          </button>
        )}
      </div>
    </DiagramCacheContext.Provider>
  );
}

// Who sent another agent's message, and its session (GET /api/messages).
function AgentHead({ label }: { label: AgentLabel }) {
  const [gone, setGone] = useState("");
  const open = () =>
    api<{ from?: string; toSession?: string }>(`messages/${label.message}`)
      .then((v) => {
        const id = label.kind === "from" ? v.from : v.toSession;
        if (id) openSessionLater(id);
        else
          setGone("it came from no session (a terminal or a background run)");
      })
      .catch((e) => setGone(e instanceof Error ? e.message : String(e)));
  return (
    <span className="user-routine user-agent">
      <MessagesSquare size={12} aria-hidden />
      {label.kind === "from"
        ? `From ${label.who}${label.now ? " · now" : ""}`
        : label.auto
          ? `From ${label.who} · automatic: it did not reply`
          : `Reply from ${label.who}`}
      {gone ? (
        <span className="subtle"> · {gone}</span>
      ) : (
        <button
          type="button"
          className="user-agent-open"
          aria-label={`Open the session of ${label.who}`}
          onClick={() => void open()}
        >
          Open
        </button>
      )}
    </span>
  );
}
