import { renderToStaticMarkup } from "react-dom/server";
import { expect, it } from "vitest";
import { ModelCheckToggle } from "./ModelCheckToggle";

it("is a switch, off until the preferences say otherwise", () => {
  const html = renderToStaticMarkup(<ModelCheckToggle />);
  expect(html).toContain('role="switch"');
  expect(html).toContain('aria-checked="false"');
  expect(html).toContain("Check GPT-6.3 Astra after compaction");
});
