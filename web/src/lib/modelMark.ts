// Why a session's model is in doubt (server model_check.go): the server
// reported another model, or Astra did not name itself when asked.
export type ModelMark = { reported?: string; answered?: string };

export function markLabel(mark: ModelMark): string {
  return `Suspected: ${mark.reported ?? mark.answered ?? ""}`;
}

export function markText(mark: ModelMark): string {
  return mark.reported
    ? `Codex's server reported ${mark.reported} for a request to gpt-6.3-astra.`
    : `Asked after a compaction, the model answered “${mark.answered ?? ""}”, not gpt-6.3-astra.`;
}
