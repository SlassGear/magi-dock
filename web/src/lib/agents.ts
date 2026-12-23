// The Agents settings (internal/workbench/agents_api.go): which program runs
// each agent and where it keeps its data, and signing a CLI in from here.

export type AgentId = "claude" | "codex" | "agy" | "dsh";

export const BASE_AGENT_IDS: AgentId[] = ["claude", "codex", "agy"];

// M1 is an internal experiment. The running backend gates DSH with
// MAGI_DOCK_EXPERIMENTAL_DSH; its auth/status response is the single source
// of truth for the page. The bundle itself always knows how to render DSH.
export function agentIds(experimental: boolean): AgentId[] {
  return experimental ? [...BASE_AGENT_IDS, "dsh"] : [...BASE_AGENT_IDS];
}

let dshExperimental = false;

export function setExperimentalDsh(enabled: boolean) {
  dshExperimental = enabled;
}

export function enabledAgentIds(): AgentId[] {
  return agentIds(dshExperimental);
}

// Features that remain limited to the three generally supported agents
// (assistants, quotas, routines) use AGENT_IDS and never see experimental DSH.
export const AGENT_IDS: AgentId[] = [...BASE_AGENT_IDS];

export function agentLabel(agent: AgentId): string {
  switch (agent) {
    case "claude":
      return "Claude";
    case "codex":
      return "Codex";
    case "agy":
      return "Antigravity";
    case "dsh":
      return "DSH";
  }
}

export type SignIn = {
  checked: boolean;
  signedIn: boolean;
  method?: string;
  account?: string;
  error?: string;
};

export type LoginState = {
  state:
    | "none"
    | "starting"
    | "waiting"
    | "verifying"
    | "done"
    | "failed"
    | "cancelled"
    | "expired";
  url?: string;
  code?: string;
  needsCode?: boolean;
  message?: string;
  started?: string;
};

export type AgentView = {
  program: {
    value?: string;
    source: "setting" | "path";
    path?: string;
    version?: string;
    error?: string;
    candidates: string[];
  };
  home: {
    value?: string;
    source: "setting" | "environment" | "default";
    path: string;
    env?: string;
    default: string;
    exists: boolean;
    error?: string;
    signIn: SignIn;
    loginCommand: string;
    readOnly?: boolean;
  };
  busy: number;
  login?: LoginState;
};

export type AgentsView = Record<AgentId, AgentView>;
export type AgentSetup = { path?: string; home?: string };
export type AgentsSetup = Record<AgentId, AgentSetup>;

// What Settings saved, as the form edits it.
export function setupOf(view: AgentsView): AgentsSetup {
  return Object.fromEntries(
      enabledAgentIds().map((id) => [
      id,
      {
        path: view[id]?.program.value ?? "",
        home: view[id]?.home.value ?? "",
      },
    ]),
  ) as AgentsSetup;
}

const trim = (s?: string) => (s ?? "").trim();

export function sameSetup(a: AgentsSetup, b: AgentsSetup): boolean {
  return enabledAgentIds().every(
    (id) =>
      trim(a[id].path) === trim(b[id].path) &&
      trim(a[id].home) === trim(b[id].home),
  );
}

// The automatic home, in words.
export function automaticHome(home: AgentView["home"]): string {
  return home.env
    ? `From the environment: ${home.env}`
    : `Default: ${home.default}`;
}

// What the CLI says of its login.
export function signInText(s: SignIn | undefined): string {
  if (!s || (!s.checked && !s.error)) return "";
  if (s.error) return s.error;
  if (!s.signedIn) return "Not signed in";
  return ["Signed in", s.method, s.account].filter(Boolean).join(" · ");
}

export const LOGIN_METHODS = [
  { id: "claudeai", label: "Claude subscription" },
  { id: "console", label: "Anthropic Console (API billing)" },
  { id: "sso", label: "Single sign-on" },
];

// Whether a login still needs the page.
export function loginActive(l?: LoginState): boolean {
  return (
    !!l &&
    (l.state === "starting" || l.state === "waiting" || l.state === "verifying")
  );
}

export function loginText(l: LoginState): string {
  switch (l.state) {
    case "starting":
      return "Starting the sign-in…";
    case "waiting":
      return l.needsCode
        ? "Open the sign-in page, sign in, then paste the code it shows."
        : "Open the link on any device and enter the code.";
    case "verifying":
      return "Checking the code…";
    case "done":
      return "Signed in.";
    case "cancelled":
      return "Sign-in cancelled.";
    case "expired":
      return l.message || "The sign-in expired.";
    case "failed":
      return l.message || "The sign-in failed.";
  }
  return "";
}
