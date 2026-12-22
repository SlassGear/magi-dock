import { lazy, Suspense, type ComponentProps } from "react";
import type { WikiView as WikiViewT } from "./WikiView";

// The wiki browser loads when first opened, with its graph code and styles,
// as a chunk of its own (docs/architecture.md#wiki-browser).
const View = lazy(() =>
  import("./WikiView").then((m) => ({ default: m.WikiView })),
);

export const WikiView = (p: ComponentProps<typeof WikiViewT>) => (
  <Suspense fallback={<main className="conversation" aria-busy="true" />}>
    <View {...p} />
  </Suspense>
);
