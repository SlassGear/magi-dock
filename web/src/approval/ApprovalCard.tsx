import { useEffect, useMemo, useRef, useState } from "react";
import {
  ShieldCheck,
  MessageCircleQuestion,
  ClipboardList,
  ArrowUpRight,
  Bot,
} from "lucide-react";
import { Button } from "../components/ui/button";
import { Textarea } from "../components/ui/textarea";
import { newlineKey } from "../lib/newline";
import {
  list,
  record,
  text,
  type Agent,
  type Block,
  type Tool,
  type WorkbenchEvent,
} from "../transcript/model";
import { toolDiff, toolTitle, unwrapShell } from "../transcript/summarize";
import { DiffView } from "../transcript/Timeline";
import { Markdown } from "../transcript/Markdown";
import { useEnv } from "../transcript/media";
import { Choices } from "./Choices";
import { ElicitationForm } from "./ElicitationForm";
import { parseElicitation, type Elicitation } from "./elicitation";
import { PreviewMark, QuestionChoices } from "./OptionPreview";
import { claudeAnswers, codexAnswers } from "./answers";

// allowStanding: approve, and add the exact rule to the standing approvals
// (docs/architecture.md#standing-approvals).
export type Decision =
  "allow" | "allowAlways" | "allowStanding" | "deny" | "cancel";
// The permission mode an approved Claude plan continues in.
export type PlanMode = "auto" | "acceptEdits" | "default";

// Claude Code's own plan choices: each "Yes" also sets how approvals go from
// then on, and says so (auto-accepting edits still asks before commands). A
// session that ran in auto mode before planning is offered auto mode again,
// first, as Claude Code does (docs/architecture.md#engines).
export function planChoices(resumeAuto: boolean): {
  modes: PlanMode[];
  options: { label: string; hint?: string }[];
} {
  return {
    modes: resumeAuto
      ? ["auto", "acceptEdits", "default"]
      : ["acceptEdits", "default"],
    options: [
      ...(resumeAuto
        ? [
            {
              label: "Yes, and use auto mode",
              hint: "Claude decides what is safe to run",
            },
          ]
        : []),
      {
        label: "Yes, auto-accept edits",
        hint: "edits apply; commands still ask",
      },
      { label: "Yes, manually approve edits", hint: "every edit asks" },
      { label: "No, keep planning", hint: "tell Claude what to change" },
    ],
  };
}
export type Reply = (
  id: string,
  decision: Decision,
  message?: string,
  answers?: Record<string, unknown>,
  mode?: PlanMode,
  // Notes on answers to Claude's questions (AskUserQuestion annotations).
  annotations?: Record<string, unknown>,
) => Promise<void>;

type Question = {
  id: string;
  header?: string;
  question: string;
  options: { label: string; description?: string; preview?: string }[];
  multi: boolean;
  other: boolean;
  secret?: boolean;
};

type Parsed =
  | { kind: "tool"; tool: Tool; reason?: string; always: boolean }
  | { kind: "questions"; questions: Question[]; format: "claude" | "codex" }
  // choices: dsh's, which has no modes to continue in.
  | { kind: "plan"; plan: string; choices?: { label: string; hint?: string }[] }
  // Codex asks for access beyond its sandbox (network, paths).
  | { kind: "permissions"; items: string[]; reason?: string }
  // An MCP server asks for input.
  | { kind: "elicitation"; elicitation: Elicitation }
  | { kind: "unknown" };

// What a Codex permission request asks for, one line each.
export function permissionItems(permissions: unknown): string[] {
  const p = record(permissions);
  const out: string[] = [];
  if (record(p.network).enabled === true) out.push("Network access");
  const fs = record(p.fileSystem);
  const where = (path: unknown) => {
    const x = record(path);
    if (x.type === "path") return text(x.path);
    if (x.type === "glob_pattern") return text(x.pattern);
    if (x.type === "special") {
      const v = record(x.value);
      const kind = text(v.kind);
      const names: Record<string, string> = {
        root: "the whole file system",
        minimal: "system files",
        project_roots: "the project",
        tmpdir: "the temporary directory",
      };
      return (names[kind] ?? kind) + (v.subpath ? ` (${text(v.subpath)})` : "");
    }
    return text(path);
  };
  for (const e of list(fs.entries).map(record)) {
    const access = text(e.access);
    out.push(
      `${access === "write" ? "Write" : access === "read" ? "Read" : "No access to"} ${where(e.path)}`,
    );
  }
  for (const r of list(fs.read)) out.push(`Read ${text(r)}`);
  for (const w of list(fs.write)) out.push(`Write ${text(w)}`);
  return out;
}

// Native request → card model. Unknown request types fall back to raw JSON.
export function parseRequest(
  agent: Agent,
  request: unknown,
  lookup: (id: string) => Block | undefined,
): Parsed {
  const v = record(request);
  const elicitation = parseElicitation(agent, request);
  if (elicitation) return { kind: "elicitation", elicitation };
  if (agent === "claude") {
    const req = record(v.request);
    if (req.subtype !== "can_use_tool") return { kind: "unknown" };
    const name = text(req.tool_name);
    const input = record(req.input);
    if (name === "AskUserQuestion" && Array.isArray(input.questions))
      return {
        kind: "questions",
        format: "claude",
        questions: input.questions.map(record).map((q) => ({
          id: text(q.question),
          header: text(q.header) || undefined,
          question: text(q.question),
          options: list(q.options)
            .map(record)
            .map((o) => ({
              label: text(o.label),
              description: text(o.description) || undefined,
              preview: text(o.preview).trim() ? text(o.preview) : undefined,
            })),
          multi: q.multiSelect === true,
          other: true,
        })),
      };
    if (name === "ExitPlanMode" && typeof input.plan === "string")
      return { kind: "plan", plan: input.plan };
    return {
      kind: "tool",
      tool: { name, input: req.input, status: "running", raw: req },
      reason: text(req.decision_reason || req.blocked_path) || undefined,
      always: list(req.permission_suggestions).length > 0,
    };
  }
  if (agent === "dsh") {
    const p = record(v.params);
    if (v.method === "dsh/plan")
      return {
        kind: "plan",
        plan: text(p.plan),
        choices: [
          { label: "Yes, carry it out" },
          { label: "No, keep planning", hint: "tell DSH what to change" },
        ],
      };
    if (v.method === "dsh/questions")
      return {
        kind: "questions",
        format: "codex",
        questions: list(p.questions)
          .map(record)
          .map((q) => ({
            id: text(q.id),
            header: text(q.header) || undefined,
            question: text(q.question),
            options: list(q.options)
              .map(record)
              .map((o) => ({
                label: text(o.label),
                description: text(o.description) || undefined,
              })),
            multi: q.multiSelect === true,
            other: true,
          })),
      };
    if (v.method !== "session/request_permission") return { kind: "unknown" };
    const tc = record(p.toolCall);
    return {
      kind: "tool",
      tool: {
        name: text(tc.name) || "Tool",
        input: tc.rawInput,
        status: "running",
        raw: tc,
      },
      reason: text(p.reason) || undefined,
      always: false,
    };
  }
  if (agent === "agy") {
    const method = text(v.method);
    const p = record(v.params);
    if (method !== "session/request_permission") return { kind: "unknown" };
    const tc = record(p.toolCall);
    const opts = list(p.options).map(record);
    const always = opts.some((o) => text(o.kind) === "allow_always");
    const rawInput = record(tc.rawInput ?? tc.args);
    const input: Record<string, unknown> = { ...rawInput };
    if (
      typeof rawInput.CommandLine === "string" &&
      input.command === undefined
    ) {
      input.command = rawInput.CommandLine;
    }
    if (typeof rawInput.Path === "string" && input.file_path === undefined) {
      input.file_path = rawInput.Path;
    }
    const kind = text(tc.kind);
    const title = text(tc.title);
    const name =
      kind === "execute"
        ? "Shell"
        : kind === "edit"
          ? "Edit"
          : kind === "read"
            ? "Read"
            : title || kind || "Tool";
    if (kind === "execute" && title && input.command === undefined) {
      input.command = title;
    }
    return {
      kind: "tool",
      tool: {
        name,
        input: Object.keys(input).length ? input : tc.rawInput,
        status: "running",
        nativeType: kind || undefined,
        raw: tc,
      },
      always,
    };
  }
  const method = text(v.method);
  const p = record(v.params);
  if (method === "item/permissions/requestApproval")
    return {
      kind: "permissions",
      items: permissionItems(p.permissions),
      reason: text(p.reason) || undefined,
    };
  if (method === "item/commandExecution/requestApproval")
    return {
      kind: "tool",
      tool: {
        name: "Shell",
        nativeType: "commandExecution",
        input: { command: p.command, cwd: p.cwd, actions: p.commandActions },
        status: "running",
      },
      reason: text(p.reason) || undefined,
      always: true,
    };
  if (method === "item/fileChange/requestApproval") {
    const item = lookup(text(p.itemId))?.tool;
    return {
      kind: "tool",
      tool: item ?? {
        name: "Edit",
        input: { grantRoot: p.grantRoot },
        status: "running",
      },
      reason: text(p.reason) || undefined,
      always: true,
    };
  }
  if (method.includes("requestUserInput") && Array.isArray(p.questions))
    return {
      kind: "questions",
      format: "codex",
      questions: p.questions.map(record).map((q) => ({
        id: text(q.id),
        header: text(q.header) || undefined,
        question: text(q.question),
        options: list(q.options)
          .map(record)
          .map((o) => ({
            label: text(o.label),
            description: text(o.description) || undefined,
          })),
        multi: false,
        other: q.isOther === true || !list(q.options).length,
        secret: q.isSecret === true,
      })),
    };
  return { kind: "unknown" };
}

function ToolPreview({ tool }: { tool: Tool }) {
  const env = useEnv();
  const { name, arg } = toolTitle(tool, env.cwd);
  const diff = useMemo(() => toolDiff(tool), [tool]);
  const input = record(tool.input);
  const command =
    typeof input.command === "string" ? unwrapShell(input.command) : undefined;
  return (
    <div className="approval-tool">
      <div className="tool-head static">
        <span className="tool-name">{name}</span>
        {arg && !command && <span className="tool-arg">({arg})</span>}
      </div>
      {command !== undefined && <pre className="tool-cmd">$ {command}</pre>}
      {diff && <DiffView lines={diff} limit={120} />}
    </div>
  );
}

function QuestionForm({
  questions,
  busy,
  onSubmit,
  onDecline,
  declineLabel,
}: {
  questions: Question[];
  busy: boolean;
  onSubmit: (
    answers: Record<string, string[]>,
    notes: Record<string, string>,
    previews: Record<string, string>,
  ) => void;
  onDecline: () => void;
  declineLabel: string;
}) {
  const [picked, setPicked] = useState<Record<string, string[]>>({});
  const [other, setOther] = useState<Record<string, string>>({});
  // A note on the picked option(s), as the CLIs' own clients allow.
  const [notes, setNotes] = useState<Record<string, string>>({});
  const typed = (q: Question) => other[q.id]?.trim() ?? "";
  // One choice: a typed answer takes the place of the picked option.
  const chosen = (q: Question) =>
    q.multi || !typed(q) ? (picked[q.id] ?? []) : [];
  const answer = (q: Question) => [
    ...chosen(q),
    ...(typed(q) ? [typed(q)] : []),
  ];
  const complete = questions.every((q) => answer(q).length > 0);
  const toggle = (q: Question, label: string) => {
    if (!q.multi) setOther((o) => ({ ...o, [q.id]: "" }));
    setPicked((p) => {
      const cur = p[q.id] ?? [];
      if (!q.multi) return { ...p, [q.id]: cur[0] === label ? [] : [label] };
      return {
        ...p,
        [q.id]: cur.includes(label)
          ? cur.filter((x) => x !== label)
          : [...cur, label],
      };
    });
  };
  return (
    <form
      onSubmit={(e) => {
        e.preventDefault();
        if (complete)
          onSubmit(
            Object.fromEntries(questions.map((q) => [q.id, answer(q)])),
            Object.fromEntries(
              questions
                .filter((q) => chosen(q).length && notes[q.id]?.trim())
                .map((q) => [q.id, notes[q.id].trim()]),
            ),
            // The preview of a single picked option, as Claude Code reports
            // what the user saw.
            Object.fromEntries(
              questions.flatMap((q) => {
                const c = chosen(q);
                const preview =
                  !q.multi && c.length === 1
                    ? q.options.find((o) => o.label === c[0])?.preview
                    : undefined;
                return preview ? [[q.id, preview]] : [];
              }),
            ),
          );
      }}
    >
      {questions.map((q) => (
        <fieldset key={q.id} className="question">
          {q.header && <span className="question-header">{q.header}</span>}
          <legend>{q.question}</legend>
          <QuestionChoices options={q.options} picked={chosen(q)}>
            {q.options.map((o, i) => {
              const on = chosen(q).includes(o.label);
              return (
                <button
                  key={o.label}
                  type="button"
                  className={"approval-option" + (on ? " selected" : "")}
                  aria-pressed={on}
                  onClick={() => toggle(q, o.label)}
                  data-option={o.label}
                >
                  <span className="pointer">
                    {q.multi ? (on ? "☒" : "☐") : on ? "◉" : "○"}
                  </span>
                  <span className="num">{i + 1}.</span>
                  <span>{o.label}</span>
                  {o.preview && <PreviewMark />}
                  {o.description && (
                    <span className="hint">{o.description}</span>
                  )}
                </button>
              );
            })}
          </QuestionChoices>
          {q.other && (
            <input
              aria-label={`Other answer for ${q.question}`}
              type={q.secret ? "password" : "text"}
              placeholder={q.options.length ? "Other…" : "Your answer"}
              value={other[q.id] ?? ""}
              onChange={(e) =>
                setOther((o) => ({ ...o, [q.id]: e.target.value }))
              }
            />
          )}
          {q.options.length > 0 && !q.secret && (
            <input
              className="question-note"
              aria-label={`Note for your answer to ${q.question}`}
              placeholder={
                chosen(q).length
                  ? "Add a note (optional)"
                  : "Pick an option to add a note"
              }
              disabled={!chosen(q).length}
              value={chosen(q).length ? (notes[q.id] ?? "") : ""}
              onChange={(e) =>
                setNotes((n) => ({ ...n, [q.id]: e.target.value }))
              }
            />
          )}
        </fieldset>
      ))}
      <div className="approval-actions">
        <Button type="submit" size="sm" disabled={busy || !complete}>
          Submit answers
        </Button>
        <Button
          type="button"
          size="sm"
          variant="outline"
          disabled={busy}
          onClick={onDecline}
        >
          {declineLabel}
        </Button>
      </div>
    </form>
  );
}

// Which subagent asks, when it is not the session itself (the server names
// it: Claude's agent_id, a Codex request from the subagent's thread).
function SubagentSource({ subagent }: { subagent: unknown }) {
  const env = useEnv();
  const sub = record(subagent);
  const session = text(sub.session);
  if (!session) return null;
  const description = text(sub.description);
  return (
    <p className="approval-source">
      <Bot size={13} aria-hidden />
      <span>
        From subagent
        {description && (
          <>
            {" · "}
            <strong>{description}</strong>
          </>
        )}
      </span>
      {env.openSession && env.listed?.(session) && (
        <button
          type="button"
          className="subagent-link"
          title="Open the subagent's transcript"
          onClick={() => env.openSession!(session)}
        >
          Transcript
          <ArrowUpRight size={11} aria-hidden />
        </button>
      )}
    </p>
  );
}

export function ApprovalCard({
  event,
  agent,
  lookup,
  reply,
  onInterrupt,
  canStand = false,
}: {
  event: WorkbenchEvent;
  agent: Agent;
  lookup: (id: string) => Block | undefined;
  reply: Reply;
  onInterrupt: () => void;
  // The workbench may add a standing approval from this card.
  canStand?: boolean;
}) {
  const id = text(event.data.id);
  const parsed = useMemo(
    () => parseRequest(agent, event.data.request, lookup),
    [agent, event, lookup],
  );
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const [selected, setSelected] = useState(0);
  const [feedback, setFeedback] = useState("");
  const ref = useRef<HTMLDivElement>(null);
  const feedbackRef = useRef<HTMLTextAreaElement>(null);

  useEffect(() => {
    const active = document.activeElement as HTMLElement | null;
    const typing =
      active &&
      (active.tagName === "TEXTAREA" || active.tagName === "INPUT") &&
      (active as HTMLTextAreaElement).value;
    if (!typing) ref.current?.focus({ preventScroll: true });
  }, []);

  const send = async (
    decision: Decision,
    message?: string,
    answers?: Record<string, unknown>,
    mode?: PlanMode,
    annotations?: Record<string, unknown>,
  ) => {
    setBusy(true);
    setError("");
    try {
      await reply(id, decision, message, answers, mode, annotations);
    } catch (e) {
      setError(e instanceof Error ? e.message : String(e));
    } finally {
      setBusy(false);
    }
  };

  const standing =
    canStand && parsed.kind === "tool" && event.data.standing === true;
  const plan = planChoices(event.data.planResume === "auto");
  const planModes = plan.modes;
  const toolOptions =
    parsed.kind === "plan"
      ? (parsed.choices ?? plan.options)
      : parsed.kind === "permissions"
        ? [
            { label: "Yes, for this turn" },
            { label: "Yes, for this session" },
            { label: "No", hint: "Codex continues without it" },
          ]
        : [
            { label: "Yes" },
            ...(parsed.kind === "tool" && parsed.always
              ? [{ label: "Yes, and don't ask again this session" }]
              : []),
            ...(standing
              ? [
                  {
                    label: "Yes, and always allow this",
                    hint: "adds this exact request to your standing approvals",
                  },
                ]
              : []),
            { label: "No", hint: "tell the agent what to do instead" },
          ];
  const denyIndex = toolOptions.length - 1;
  const choose = (i: number) => {
    const was = selected;
    setSelected(i);
    if (i === denyIndex) {
      // First choice reveals the optional feedback box; the second sends.
      // A permission request takes no feedback.
      if (was !== denyIndex && parsed.kind !== "permissions") return;
      return void send("deny", feedback.trim() || undefined);
    }
    if (parsed.kind === "plan")
      return void send(
        "allow",
        undefined,
        undefined,
        parsed.choices ? undefined : planModes[i],
      );
    if (standing && i === denyIndex - 1) return void send("allowStanding");
    void send(i === 0 ? "allow" : "allowAlways");
  };

  const onKey = (e: React.KeyboardEvent) => {
    if (
      parsed.kind === "questions" ||
      parsed.kind === "elicitation" ||
      parsed.kind === "unknown" ||
      busy
    )
      return;
    const inFeedback = e.target === feedbackRef.current;
    if (e.key === "Escape") {
      e.preventDefault();
      void send("deny", feedback.trim() || undefined);
    } else if (inFeedback) {
      if (newlineKey(e)) return;
      if (e.key === "Enter" && !e.nativeEvent.isComposing) {
        e.preventDefault();
        void send("deny", feedback.trim() || undefined);
      }
    } else if (e.key === "ArrowDown" || e.key === "ArrowUp") {
      e.preventDefault();
      setSelected(
        (s) =>
          (s + (e.key === "ArrowDown" ? 1 : toolOptions.length - 1)) %
          toolOptions.length,
      );
    } else if (/^[1-9]$/.test(e.key) && Number(e.key) <= toolOptions.length) {
      e.preventDefault();
      choose(Number(e.key) - 1);
    } else if (e.key === "Enter") {
      e.preventDefault();
      choose(selected);
    }
  };

  useEffect(() => {
    if (
      selected === denyIndex &&
      parsed.kind !== "questions" &&
      parsed.kind !== "permissions"
    )
      feedbackRef.current?.focus();
  }, [selected, denyIndex, parsed.kind]);

  const title =
    parsed.kind === "questions"
      ? "The agent has questions"
      : parsed.kind === "plan"
        ? "Ready to code?"
        : parsed.kind === "tool"
          ? `Allow ${toolTitle(parsed.tool).name}?`
          : parsed.kind === "permissions"
            ? "Allow more access?"
            : parsed.kind === "elicitation"
              ? `${parsed.elicitation.server || "An MCP server"} needs input`
              : "The agent needs a response";
  const Icon =
    parsed.kind === "questions" || parsed.kind === "elicitation"
      ? MessageCircleQuestion
      : parsed.kind === "plan"
        ? ClipboardList
        : ShieldCheck;

  return (
    <div
      ref={ref}
      className="approval"
      tabIndex={-1}
      onKeyDown={onKey}
      role="group"
      aria-label={title}
    >
      <div className="approval-title">
        <Icon size={15} />
        <strong>{title}</strong>
      </div>
      <SubagentSource subagent={event.data.subagent} />
      {parsed.kind === "tool" && <ToolPreview tool={parsed.tool} />}
      {parsed.kind === "tool" && parsed.reason && (
        <p className="approval-reason">{parsed.reason}</p>
      )}
      {parsed.kind === "permissions" && (
        <>
          <ul className="approval-permissions">
            {(parsed.items.length ? parsed.items : ["More access"]).map(
              (item) => (
                <li key={item}>{item}</li>
              ),
            )}
          </ul>
          {parsed.reason && <p className="approval-reason">{parsed.reason}</p>}
        </>
      )}
      {parsed.kind === "plan" && (
        <div className="approval-plan">
          <Markdown text={parsed.plan} />
        </div>
      )}
      {parsed.kind === "elicitation" ? (
        <ElicitationForm
          elicitation={parsed.elicitation}
          busy={busy}
          onAccept={(content) =>
            void send("allow", undefined, content ?? undefined)
          }
          onDecline={() => void send("deny")}
          onCancel={() => void send("cancel")}
        />
      ) : parsed.kind === "questions" ? (
        <QuestionForm
          questions={parsed.questions}
          busy={busy}
          declineLabel={
            parsed.format === "codex" ? "Interrupt turn" : "Decline"
          }
          onDecline={() =>
            parsed.format === "codex"
              ? onInterrupt()
              : void send("deny", "User declined to answer")
          }
          onSubmit={(answers, notes, previews) => {
            if (parsed.format === "codex")
              return void send(
                "allow",
                undefined,
                codexAnswers(answers, notes),
              );
            const claude = claudeAnswers(answers, notes, previews);
            void send(
              "allow",
              undefined,
              claude.answers,
              undefined,
              claude.annotations,
            );
          }}
        />
      ) : parsed.kind === "unknown" ? (
        <>
          <pre className="approval-raw">
            {JSON.stringify(event.data.request, null, 2)}
          </pre>
          <div className="approval-actions">
            <Button
              size="sm"
              variant="outline"
              disabled={busy}
              onClick={() => void send("deny")}
            >
              Deny
            </Button>
            <Button
              size="sm"
              variant="ghost"
              disabled={busy}
              onClick={onInterrupt}
            >
              Interrupt turn
            </Button>
          </div>
        </>
      ) : (
        <>
          <Choices
            options={toolOptions}
            selected={selected}
            onChoose={choose}
          />
          {selected === denyIndex && parsed.kind !== "permissions" && (
            <Textarea
              ref={feedbackRef}
              className="approval-feedback"
              aria-label="Feedback for the agent"
              placeholder={
                parsed.kind === "plan"
                  ? "Optional: what should change in the plan? Enter to send"
                  : "Optional: what should the agent do instead? Enter to send"
              }
              value={feedback}
              onChange={(e) => setFeedback(e.target.value)}
            />
          )}
          <p className="approval-keys">
            ↑↓ select · 1–{toolOptions.length} choose · Enter confirm · Esc deny
          </p>
        </>
      )}
      {parsed.kind !== "unknown" && (
        <details className="raw">
          <summary>Native request</summary>
          <pre>{JSON.stringify(event.data.request, null, 2)}</pre>
        </details>
      )}
      {error && (
        <p role="alert" className="error-text">
          {error}
        </p>
      )}
    </div>
  );
}
