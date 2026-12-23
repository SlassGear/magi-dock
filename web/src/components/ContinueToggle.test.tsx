import { renderToStaticMarkup } from "react-dom/server";
import { expect, it } from "vitest";
import { ContinueToggle } from "./ContinueToggle";

it("is a switch, off until the preferences say otherwise", () => {
  const html = renderToStaticMarkup(<ContinueToggle />);
  expect(html).toContain('role="switch"');
  expect(html).toContain('aria-checked="false"');
  expect(html).toContain("Continue sessions after an update");
});
