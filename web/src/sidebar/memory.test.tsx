import { describe, expect, it } from "vitest";
import { renderToStaticMarkup } from "react-dom/server";
import type { ComponentProps } from "react";
import type { Assistant } from "../lib/assistants";
import { Sidebar } from "./Sidebar";
import { emptyPrefs } from "./tree";

const none = () => {};
const render = (over: Partial<ComponentProps<typeof Sidebar>>) =>
  renderToStaticMarkup(
    <Sidebar
      sessions={[]}
      workspaces={[]}
      prefs={emptyPrefs()}
      activeId=""
      onSelect={none}
      onNew={none}
      onPrefs={none}
      onRename={none}
      onArchive={none}
      onDelete={none}
      onFolder={none}
      onSchedule={none}
      assistants={[]}
      assistantRoot=""
      assistantsReady
      openAssistantDir=""
      onOpenAssistant={none}
      onOpenWiki={none}
      connection={{ label: "Local", tone: "ok", title: "" }}
      onReconnect={none}
      {...over}
    />,
  );
const memory = (html: string) =>
  html.match(/<section[^>]*aria-label="Memory".*?<\/section>/s)?.[0] ?? "";
const moss = { dir: "main", name: "Moss", path: "/a/main" } as Assistant;

describe("the sidebar's Memory section", () => {
  it("offers to set up Moss until it is", () => {
    expect(memory(render({}))).toContain("Set up Moss");
  });
  it("lists the wiki, outside Assistants, once Moss is there", () => {
    const html = render({ assistants: [moss], assistantRoot: "/a" });
    expect(memory(html)).toContain("Wiki");
    expect(memory(html)).not.toContain("Set up");
    expect(html.match(/>Wiki</g)).toHaveLength(1);
  });
  it("waits until it is known whether Moss is set up", () => {
    expect(memory(render({ assistantsReady: false }))).toBe("");
  });
});
