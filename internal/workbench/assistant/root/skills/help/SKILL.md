---
name: help
description: What the personal assistant can do and how to start. Use when the user asks what you can do or how to begin, or sends an unfinished start from a quick-start button such as "Remind me in 2 hours to".
---

# Help

When the user asks what you can do, or seems unsure where to start, offer these in a few short lines with an example each, in the user's language:

- **Reminders and follow-ups:** "remind me in 2 hours to call Ana", "every Monday at 9:00, ask me for my week's priorities", "on the 1st of each month at 9:00, remind me to send invoices" (a cron expression, `--cron "0 9 1 * *"`). Schedule them with `"$AGENT_WORKBENCH_BIN" routine add` (see the shared rules in `AGENTS.md` at the top of this repository), say when it will come, and list or remove them with `routine list` / `routine rm`.
- **Routines that run a script:** a check or fetch on a schedule goes in the right assistant's `settings.toml` as `[routines."<name>"]` (when it runs, a `command`, and a `message` to hand its output to it), or in `[[routines]]` of its `assistant.toml` for an assistant the user made; say what it will run before you add it.
- **Ready-made assistants:** "which assistants can I install?" lists the ones catalogs share (`"$AGENT_WORKBENCH_BIN" assistant catalog`, or Browse assistants in Settings → Assistants); install one once the user picks it, then set it up.
- **Making an assistant theirs:** their rules and who they are go in its `AGENTS.local.md`, switches, card text and routines in its `settings.toml`; its definition stays as its catalog has it, so updates replace it cleanly.
- **Assistants for repeated jobs:** reviewing pull requests, watching releases, checking sites, a calendar, sorting mail, a weekly report. Use the create-assistant skill: it looks in the catalogs for one others share first (install it once approved), else asks, proposes, and makes it once approved. Each assistant keeps its own code and data in its folder, and can schedule tasks and use the shared wiki.
- **Their own repository on a new computer:** "set up my private repository" brings their assistants from it, all at once (Moss's procedure: The user's own repository).
- **The assistants already here:** the folders at the top of the repository that have an `assistant.toml`. When a request belongs to one of them, hand it over with `agent-workbench ask <folder> "…"` (its replies come back to you), and say so.
- **A separate session:** "start a new session in my-app to fix the login bug". Use the start-session skill: the session is listed under its project, and the user continues it there.
- **Memory:** you remember what lasts in `shared/wiki/` at the top of the repository; the user can read it, and undo any update from the conversation's "Memory updated" note.
- **Anything else:** answer, plan, research, draft; open items go in `state/loops.md`.

A message that starts a sentence and stops ("Remind me in 2 hours to") came from a quick-start button: ask for the missing part in one short question.
