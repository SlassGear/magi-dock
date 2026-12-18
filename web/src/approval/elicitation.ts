import { list, record, text } from "../transcript/model";

// MCP elicitation: an MCP server asks the user for input through the agent,
// as a small form, a page to open, or something this page cannot do.
// Codex sends it as mcpServer/elicitation/request, Claude as an
// "elicitation" control request; the fields follow MCP's flat form schema.
// Antigravity asks its own questions the same way, as ACP elicitation/create
// (a choice per question, each with an optional free-form "Other").

export type Field = {
  name: string;
  title: string;
  description?: string;
  type: "text" | "number" | "integer" | "boolean" | "select" | "multi";
  format?: string;
  options?: { value: string; label: string }[];
  required: boolean;
  initial?: string | number | boolean | string[];
  min?: number;
  max?: number;
  // Antigravity's free-form "Other" answer to this question (its field name),
  // drawn with the question. A single choice's Other text replaces the
  // option, since agy sends both joined ("option, text").
  other?: string;
};

export type Elicitation = {
  server: string;
  message: string;
  title?: string;
  mode: "form" | "url" | "unsupported";
  url?: string;
  fields: Field[];
};

function options(schema: Record<string, unknown>) {
  const titled = list(schema.oneOf ?? schema.anyOf).map(record);
  if (titled.length)
    return titled.map((o) => ({
      value: text(o.const),
      label: text(o.title) || text(o.const),
    }));
  const names = list(schema.enumNames).map(text);
  return list(schema.enum)
    .map(text)
    .map((v, i) => ({ value: v, label: names[i] || v }));
}

export function fields(
  schema: Record<string, unknown>,
  order?: string[],
): Field[] {
  const props = record(schema.properties);
  const required = new Set(list(schema.required).map(text));
  const names = order?.length ? order : Object.keys(props);
  return names
    .filter((n) => n in props)
    .map((name) => {
      const p = record(props[name]);
      const base = {
        name,
        title: text(p.title) || name,
        description: text(p.description) || undefined,
        required: required.has(name),
      };
      const type = text(p.type);
      if (type === "boolean")
        return {
          ...base,
          type: "boolean" as const,
          initial: typeof p.default === "boolean" ? p.default : false,
        };
      if (type === "number" || type === "integer")
        return {
          ...base,
          type: type as "number" | "integer",
          initial: typeof p.default === "number" ? p.default : undefined,
          min: typeof p.minimum === "number" ? p.minimum : undefined,
          max: typeof p.maximum === "number" ? p.maximum : undefined,
        };
      if (type === "array")
        return {
          ...base,
          type: "multi" as const,
          options: options(record(p.items)),
          initial: list(p.default).map(text),
        };
      const opts = options(p);
      if (opts.length)
        return {
          ...base,
          type: "select" as const,
          options: opts,
          initial: text(p.default) || undefined,
        };
      return {
        ...base,
        type: "text" as const,
        format: text(p.format) || undefined,
        initial: text(p.default) || undefined,
      };
    });
}

// Antigravity sends each question as qN (its options) and qN_other (free
// text). Fold the Other into its question and make every question need an
// answer: one left out reaches agy as "User Skipped", so a form sent with
// questions still open reads as answers the user never gave.
function agyQuestions(list: Field[]): Field[] {
  const names = new Set(list.map((f) => f.name));
  // Only a choice's Other folds in; beside any other field it stays a field.
  const choices = new Set(
    list
      .filter((f) => f.type === "select" || f.type === "multi")
      .map((f) => f.name),
  );
  return list
    .filter(
      (f) => !(f.name.endsWith("_other") && choices.has(f.name.slice(0, -6))),
    )
    .map((f) =>
      f.type === "select" || f.type === "multi"
        ? {
            ...f,
            required: true,
            other: names.has(f.name + "_other") ? f.name + "_other" : undefined,
          }
        : { ...f, required: true },
    );
}

// The request, from either agent.
export function parseElicitation(
  agent: string,
  request: unknown,
): Elicitation | undefined {
  const v = record(request);
  if (agent === "claude") {
    const r = record(v.request);
    if (r.subtype !== "elicitation") return undefined;
    const mode = text(r.mode) || "form";
    return {
      server: text(r.display_name) || text(r.mcp_server_name),
      message: text(r.message),
      title: text(r.title) || undefined,
      mode: mode === "url" ? "url" : mode === "form" ? "form" : "unsupported",
      url: text(r.url) || undefined,
      fields:
        mode === "form"
          ? fields(record(r.requested_schema), list(r.property_order).map(text))
          : [],
    };
  }
  const method = text(v.method);
  if (agent === "agy") {
    if (method !== "elicitation/create") return undefined;
    const p = record(v.params);
    const schema = record(p.requestedSchema);
    const form =
      text(p.mode) !== "url" && Object.keys(record(schema.properties)).length;
    return {
      server: "Antigravity",
      message: text(p.message),
      mode: text(p.mode) === "url" ? "url" : form ? "form" : "unsupported",
      url: text(p.url) || undefined,
      fields: form ? agyQuestions(fields(schema)) : [],
    };
  }
  if (method !== "mcpServer/elicitation/request") return undefined;
  const p = record(v.params);
  const mode = text(p.mode);
  const form =
    mode === "form" || mode === "openai/form" || mode === "openaiForm";
  const schema = record(p.requestedSchema);
  return {
    server: text(p.serverName),
    message: text(p.message) || text(p.description),
    title: text(p.title) || undefined,
    mode:
      mode === "url"
        ? "url"
        : form && Object.keys(record(schema.properties)).length
          ? "form"
          : "unsupported",
    url: text(p.url) || undefined,
    fields: form ? fields(schema) : [],
  };
}

// What the form sends back, in each field's type; undefined values are left
// out, and each missing required field counts in missing. A single choice
// with Other text sends only the text.
export function content(
  form: Field[],
  values: Record<string, unknown>,
): { content: Record<string, unknown>; complete: boolean; missing: number } {
  const out: Record<string, unknown> = {};
  let missing = 0;
  for (const f of form) {
    const typed = f.other ? String(values[f.other] ?? "").trim() : "";
    if (typed) out[f.other!] = typed;
    if (typed && f.type === "select") continue;
    const v = values[f.name] ?? f.initial;
    let value: unknown;
    if (f.type === "boolean") value = v === true;
    else if (f.type === "number" || f.type === "integer") {
      const n = typeof v === "number" ? v : Number(String(v ?? "").trim());
      if (String(v ?? "").trim() !== "" && Number.isFinite(n))
        value = f.type === "integer" ? Math.trunc(n) : n;
    } else if (f.type === "multi") {
      const picked = Array.isArray(v) ? v.map(String) : [];
      if (picked.length) value = picked;
    } else if (typeof v === "string" && v.trim() !== "") value = v;
    if (value !== undefined) out[f.name] = value;
    else if (f.required && !typed) missing++;
  }
  return { content: out, complete: missing === 0, missing };
}
