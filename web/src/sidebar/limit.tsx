// How the sidebar folds a long list of sessions: a project's, an
// assistant's, a session's subsessions, a project's related sessions and the
// Other groups, Pinned and the assistants themselves all show their first LIST_SHOWN, Show more adds
// LIST_STEP at a time and Show less folds them back. The open session and
// every session that needs the user stay listed past the limit, in Pinned and
// at an assistant those at work too, and a search shows every match. Active
// is not folded: what is there runs or waits for the user.
export const LIST_SHOWN = 5;
export const LIST_STEP = 15;

// The items a folded list shows: the first limit, and those it keeps (the
// open session, the ones that need the user) even past it, in their order;
// all of them while searching.
export function limited<T>(
  items: T[],
  limit: number,
  keeps?: (item: T) => boolean,
  all = false,
): T[] {
  if (all) return items;
  const shown = items.slice(0, limit);
  return keeps ? [...shown, ...items.slice(limit).filter(keeps)] : shown;
}

// The limit Show more goes to: past LIST_STEP items not shown yet. Those
// kept are passed over: they often lead the list, and it would show fewer
// more than it says, or none.
export function moreLimit<T>(items: T[], shown: T[], limit: number): number {
  const there = new Set(shown);
  let more = 0;
  for (let i = 0; i < items.length; i++)
    if (!there.has(items[i]) && ++more === LIST_STEP) return i + 1;
  return Math.max(items.length, limit + LIST_STEP);
}

// The Show more and Show less buttons under a folded list whose rows sit at
// depth (indented to line up with them).
export function ShowMoreLess<T>({
  items,
  shown,
  limit,
  setLimit,
  depth = 1,
  first = LIST_SHOWN,
  all = false,
}: {
  // The whole list, and what it shows of it now (limited's).
  items: T[];
  shown: T[];
  limit: number;
  setLimit: (n: number) => void;
  depth?: number;
  // How many the folded list starts with, if fewer than LIST_SHOWN though
  // there are more (assistants turned off).
  first?: number;
  // Searching: every item is shown, nothing to fold.
  all?: boolean;
}) {
  if (all) return null;
  const left = items.length - shown.length;
  const style = { paddingLeft: 36 + (depth - 1) * 12 };
  return (
    <>
      {left > 0 && (
        <button
          type="button"
          className="show-more"
          style={style}
          onClick={() => setLimit(moreLimit(items, shown, limit))}
        >
          Show {Math.min(LIST_STEP, left)} more
        </button>
      )}
      {limit > LIST_SHOWN && items.length > first && (
        <button
          type="button"
          className="show-more"
          style={style}
          onClick={() => setLimit(LIST_SHOWN)}
        >
          Show less
        </button>
      )}
    </>
  );
}
