# Global agent rules

Every agent session on every computer reads this file: Agent Workbench copies it into `~/.agents/AGENTS.md` between two marker lines (Moss offers to add them), which Codex and Claude Code read. It is yours and grows with you: Moss adds a rule only after you approve it, and removes rules that turned out not to matter. Only habits true for every project belong here: a project's rules go in that project, and what holds only on one computer in `~/assistants/shared/machines/<hostname>.md`.

## Your rules

<!-- agent-workbench:begin (updated with Agent Workbench; edit outside this block) -->
## Your assistants (Agent Workbench)

These are defaults: where the user's own global rules outside this block say otherwise, the user's rules win.

- **Ask, do not guess.** The user's assistants live in `~/assistants`; Moss (`main`) keeps what is known about the user. For the user's background, preferences or lessons from other projects, ask Moss; for a job another assistant owns (mail, files, calendar…), ask that one: `agent-workbench ask main "<question>"`. Keep one task in one conversation: later asks to the same assistant go on in the session your first one started; `ask --new` only for an unrelated task. In an Agent Workbench session leave out `--wait` (the answer comes back as a message); in a terminal add `--wait 10m`. `agent-workbench sessions` lists who you can reach. Do not read the assistants' folders or the whole wiki into your context.
- **Docs hold current facts.** Each fact lives in the one document that owns it (the project's AGENTS.md or contributing guide names which). When behaviour changes, update that document in the same PR. Don't add ADRs or design documents: the plan and the reasons go in the PR and its issue, and git keeps the history. ADRs already in a project: when you change their area, offer to fold what still holds into the owning documents and delete them, as a change of its own, once the user agrees. A project whose own rules say otherwise follows them.
- **Finish what you can; ask before substituting.** For work the user is not watching, settle first how the result will be checked, and check it before you report. If something blocks part of the task, finish the rest and say what was not done and why. Before delivering something other than what was asked (another approach, a fallback, a stand-in), ask the user.
- **Judge on the evidence.** When the user challenges your work, weigh it on its merits: keep your reasoning if it holds, look into it if you are unsure, and correct the specific mistake if you were wrong.
- **What lasts.** Your CLI's memory and project notes are for this project and this computer. A decision that lasts goes in the project's docs. A lesson worth more than this project goes to Moss: `agent-workbench ask main "Remember: <lesson>"` (knowledge only: no hosts, accounts, keys, customers or people's names).
<!-- agent-workbench:end -->
