import { describe, expect, it } from "vitest";
import { agentLabel } from "./agentMessage";

describe("agent messages", () => {
  it("reads who sent a message, without the workbench's note", () => {
    expect(
      agentLabel(
        '[From another session: Moss: Today · message m-7f3a01]\n\nWhat is due?\n\n(Workbench: the sender is waiting for your reply. Send it with magi-dock reply m-7f3a01 "…": the text of your turn does not reach the sender.)',
      ),
    ).toEqual({
      kind: "from",
      who: "Moss: Today",
      message: "m-7f3a01",
      now: false,
      auto: false,
      rest: "What is due?",
    });
  });
  it("reads a message sent now, and the older header", () => {
    expect(
      agentLabel(
        "[From another session: Mail · message m-2 · now]\n\nStop the upload.",
      ),
    ).toMatchObject({ who: "Mail", now: true, rest: "Stop the upload." });
    expect(
      agentLabel(
        "[From another session: Mail · message m-3 · reply expected · now]\n\nOld.",
      ),
    ).toMatchObject({ who: "Mail", message: "m-3", now: true, rest: "Old." });
  });
  it("reads a reply", () => {
    expect(
      agentLabel(
        "[Reply from Mail: Inbox · session codex:ab · to your message m-1]\n\nTwo mails.",
      ),
    ).toEqual({
      kind: "reply",
      who: "Mail: Inbox",
      message: "m-1",
      now: false,
      auto: false,
      rest: "Two mails.",
    });
  });
  it("reads an automatic reply, without the workbench's note", () => {
    expect(
      agentLabel(
        "[Reply from Quark · session ab12cd34 · to your message m-9 · automatic]\n\nUpload running.\n\n(Workbench: Quark went idle without replying with reply, so this is its last reply.)",
      ),
    ).toMatchObject({
      kind: "reply",
      who: "Quark",
      auto: true,
      rest: "Upload running.",
    });
  });
  it("leaves other text", () => {
    expect(agentLabel("[From another session: Old style]\n\nhi")).toBeNull();
    expect(agentLabel("hello")).toBeNull();
  });
});
