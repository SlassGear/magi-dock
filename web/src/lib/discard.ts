// Asks before a form with changes not saved closes. Its Cancel button does
// not ask: that is what it says it does.
export const mayDiscard = (changed: boolean) =>
  !changed || confirm("Discard your unsaved changes?");

// Whether a form's values differ from those it opened with.
export const differs = (now: unknown, opened: unknown) =>
  JSON.stringify(now) !== JSON.stringify(opened);
