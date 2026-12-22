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
const soul = (html: string) =>
  html.match(/<section[^>]*aria-label="Soul".*?<\/section>/s)?.[0] ?? "";
const moss = { dir: "main", name: "Moss", path: "/a/main" } as Assistant;

describe("the sidebar's Soul section", () => {
  it("offers to set up Moss until it is", () => {
    expect(soul(render({}))).toContain("Set up Moss");
  });
  it("lists the wiki, outside Assistants, once Moss is there", () => {
    const html = render({ assistants: [moss], assistantRoot: "/a" });
    expect(soul(html)).toContain("Wiki");
    expect(soul(html)).not.toContain("Set up");
    expect(html.match(/>Wiki</g)).toHaveLength(1);
  });
  it("waits until it is known whether Moss is set up", () => {
    expect(soul(render({ assistantsReady: false }))).toBe("");
  });
});
