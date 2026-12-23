// Carries dsh's own web interface over stdin and stdout, one JSON object a
// line, so Magi Dock needs no port. Loaded into dsh as a plugin (dsh.go).
//
//   {id, call, args}   answered by {id, value} or {id, error}
//   {id, open, args}   answered by {id, item}…, then {id, end: true}
//   {cancel: id}       ends a stream
//
// {ready: true} comes first. dsh stops when its stdin closes.

export const name = "magi-dock-bridge";
export const inject = ["connection", "typertGateway", "appReady"];

export function apply(ctx) {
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

  async function call({ id, call: method, args }) {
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

  function receive(line) {
    let frame;
    try {
      frame = JSON.parse(line);
    } catch {
      return;
    }
    if (frame.cancel !== undefined) streams.get(frame.cancel)?.abort();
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
    send({ ready: true });
  });
}
