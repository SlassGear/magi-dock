// Carries dsh's own web interface over stdin and stdout, one JSON object a
// line, so Magi Dock needs no port. Loaded into dsh as a plugin (dsh.go).
//
//   {id, call, args}   answered by {id, value} or {id, error}
//   {id, open, args}   answered by {id, item}…, then {id, end: true}
//   {cancel: id}       ends a stream
//
// {ready: true} comes first. dsh stops when its stdin closes.
//
// Scheduled tasks (dsh_schedules.go): this session's are in a table of their
// own, and none is sent before {attached: true}, so that Magi Dock sees it.
//   {tasks: true}      the table changed
//   {run: id}          a task goes to the session id
//
// The call magi-dock/changes {sessionId, seq} is answered here: what a turn
// changed, which dsh's web page would fetch file by file (dsh_changes.go).

import { join } from "node:path";

export const name = "magi-dock-bridge";

const OWN = "magi-dock-schedules";

export function apply(ctx) {
  ctx.inject(["storage", "storage.backend.json"], (c) => {
    const json = c.storage.backend.get("json");
    const own = new json.constructor(
      process.env.MAGI_DOCK_DSH_SCHEDULES || join(json.root, "unowned"),
    );
    c.effect(() => {
      const unregister = c.storage.backend.register(OWN, own);
      return async () => {
        unregister();
        await own.close();
      };
    });
    c.provide("storage.backend." + OWN, own);
  });
  ctx.inject(["connection", "typertGateway", "appReady"], bridge);
}

function bridge(ctx) {
  const write = process.stdout.write.bind(process.stdout);
  // Whatever else prints to stdout must not break the frames.
  process.stdout.write = process.stderr.write.bind(process.stderr);
  const send = (frame) => write(JSON.stringify(frame) + "\n");

  const peer = ctx.connection.createPeer({
    principal: { kind: "owner" },
    interactions: "answer",
  });
  const api = ctx.connection.createSharedFetchHandler("/api");
  const streams = new Map();
  const noUplink = (async function* () {})();

  // dsh keeps the comparisons only while it runs. Magi Dock shows no more
  // than this much of them; the other files are named.
  async function changes({ sessionId, seq }) {
    let summary;
    // Not in every setup of dsh.
    const service = ctx.get("workspaceChanges");
    if (service) summary = service.summary(sessionId, seq);
    if (!summary) return null;
    const until = AbortSignal.timeout(10_000);
    let room = 1 << 20;
    const files = [];
    for (const [index, { path }] of summary.files.entries()) {
      let file = { path, kind: "skipped" };
      if (room > 0 && !until.aborted) {
        try {
          const diff = await service.diff(sessionId, seq, index, until);
          const { kind, before, after, hunks } = diff ?? file;
          const size = JSON.stringify(hunks ?? []).length;
          if (size <= room) {
            room -= size;
            file = { path, kind, before, after, hunks };
          }
        } catch {
          // Named only.
        }
      }
      files.push(file);
    }
    return { files, total: summary.total };
  }

  async function call({ id, call: method, args }) {
    if (method === "magi-dock/changes")
      return send({ id, value: await changes(args) });
    const response = await api.fetch(
      new Request("http://127.0.0.1/api/" + method, {
        method: "POST",
        headers: { "content-type": "application/json" },
        body: JSON.stringify({
          type: "client-request",
          rpcId: String(id),
          method,
          payload: { args: args ?? {} },
        }),
      }),
      peer,
    );
    const text = await response.text();
    let result;
    try {
      result = JSON.parse(text).result;
    } catch {
      // Not the gateway's answer: reported below by its status.
    }
    if (result?.ok) return send({ id, value: result.value ?? null });
    send({
      id,
      error: result?.error ?? {
        code: "http/" + response.status,
        message: text.slice(0, 500) || "no result",
      },
    });
  }

  async function open({ id, open: endpoint, args }) {
    const stop = new AbortController();
    streams.set(id, stop);
    const { wireStream } = ctx.typertGateway;
    try {
      const items = await wireStream.open(
        endpoint,
        { args: args ?? {} },
        noUplink,
        peer,
        stop.signal,
      );
      for await (const item of items) send({ id, item });
      send({ id, end: true });
    } catch (e) {
      send({
        id,
        end: true,
        error: stop.signal.aborted ? undefined : wireStream.failure(e),
      });
    } finally {
      streams.delete(id);
    }
  }

  let attach;
  const attached = new Promise((done) => (attach = done));
  ctx.on("schedule/resolve-agent", async (sessionId, next) => {
    await attached;
    const agent = await next();
    send({ run: sessionId });
    return agent;
  });
  ctx.on("schedule/changed", () => send({ tasks: true }));

  function receive(line) {
    let frame;
    try {
      frame = JSON.parse(line);
    } catch {
      return;
    }
    if (frame.attached) attach();
    else if (frame.cancel !== undefined) streams.get(frame.cancel)?.abort();
    else if (frame.call)
      call(frame).catch((e) =>
        send({ id: frame.id, error: { code: "bridge", message: String(e) } }),
      );
    else if (frame.open) void open(frame);
  }

  ctx.appReady.onReady(() => {
    let rest = "";
    process.stdin.setEncoding("utf8");
    process.stdin.on("data", (chunk) => {
      const lines = (rest + chunk).split("\n");
      rest = lines.pop();
      for (const line of lines) if (line.trim()) receive(line);
    });
    process.stdin.on("end", () => process.kill(process.pid, "SIGTERM"));
    send({ ready: true, schedules: true, changes: true });
  });
}
