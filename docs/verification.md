# Verification notes

These are maintainer notes on how each feature of Magi Dock (Agent Workbench before the rename) was verified, combining automated tests (Go and Vitest) with manual checks on a real local instance. Sections follow the order in which the work was done, with the newest sections last.

## Passed checks

- Environment for the initial round: Linux with systemd 258.11, Go 1.24.4, Node 24.16.0, Claude Code 2.1.319, Codex 0.167.0.
- Full Go test suite with `-race` and `go vet`; TypeScript check, Vite production build and Prettier check.
- Simulated engine: 100 session cycles, native ID preservation, sleep refused while an approval is pending, expired approvals rejected, regression test for delayed MCP startup.
- Real Codex and Claude each completed a text reply, a manual sleep, a resume with the same native ID, and a stop. Both engines were also initialized concurrently in the same directory.
- 300 systemd cycles (create engine, sleep, resume, stop); the FD count stayed at 9.
- Sleep is refused once a new tool subprocess appears; stopping a session terminates its whole process group. After SIGKILL of the parent service no session or managed preview units remained, and a restart recovered the native ID.
- The final build with the preview readiness check ran 3 more cycles and the same parent-crash test, with the preview served by a real listening Python HTTP server.
- Preview authorization: one-time POST, Host/Origin validation, control cookie isolated from the preview cookie, path traversal and symlinks rejected.
- HTTP Range requests return 206; WebSocket upgrade and bidirectional traffic work through the preview proxy.
- Playwright in a real browser opened a managed Vite page; after a JavaScript edit the iframe showed `HMR verified live` without a manual reload.
- A PNG decoded as 1×1; an MP4 reached readyState 4 with a 1 s duration at 320×180.
- Layout checked at 1280×720 and 390×844; the composer stays inside the viewport.

## Memory observations

| Scope | Observation |
| --- | --- |
| Fresh main service | about 12 MiB RSS (`artifacts/idle.json`) |
| Same main service after 300 cycles | 23,144 KiB RSS (about 22.6 MiB), 9 FDs |
| Main service after a restart | 12,420 KiB RSS |
| Codex cgroup, concurrent initialization | 123,281,408 bytes (about 117.6 MiB) |
| Claude cgroup, concurrent initialization | 138,293,248 bytes (about 131.9 MiB) |
| Isolated Chromium after stress test | about 414 MiB PSS, plus about 86 MiB for the Playwright controller |

- Agent figures are the instantaneous cgroup usage at initialization (processes plus kernel-accounted memory), not the peak while a model is running. The browser figure is the whole isolated Chrome process tree after repeatedly switching previews, not a per-tab increment.
- The main service meets the idle target of 50 MiB or less; this does not mean the full stack including engines and a browser fits in 50 MiB.
- RSS grew gradually from cold start during the cycles without exceeding the target. This is not proof that there are no leaks under arbitrary long-running load. FD, RSS and failure-cleanup evidence was kept.

## Limitations

- Real models were used to verify text streaming and resume. Permission prompts and interactive-question branches are covered mainly by protocol fixtures and were not exercised against every native tool. Interactive questions were later verified with real models (see "Questions from Claude and Codex"). Other unsupported control requests are never auto-approved.
- Not yet done: a cross-version compatibility matrix, long heavy tool or video workloads, full agent and browser peak-memory curves, and acceptance testing through external tunnels. Some pre-existing local MCP configurations were not logged in or failed to start; the workbench does not rewrite them.

## Test artifacts

- Raw evidence: `artifacts/live-smoke.json`, `artifacts/parallel.json`, `artifacts/lifecycle-300.json`, `artifacts/lifecycle.json`, `artifacts/idle.json`, `artifacts/browser-memory.json`; screenshots `output/playwright/workbench.png` and `output/playwright/mobile.png`.
- These files are git-ignored and kept for local inspection only.
- Test agents, previews and browsers were stopped afterwards; the default local instance kept running with its own separate data directory.

## Pairing flow regression

- Before: when the login expired the API returned 401, but the UI stayed on the workbench and only showed a "not paired" hint. Reproduced in a real browser.
- After the fix: an API 401 returns to the pairing page automatically, a wrong pairing code shows a clear message, and an SSE failure triggers a login-status check. Pairing codes and credentials were not changed.
- `scripts/auth-expiry.js` provides a Playwright CLI regression snippet.

## Native sessions and theme rework

- Go race tests cover the native catalog, archive filtering, path metadata, stale locks, Claude branch selection, the required first message, and deduplication of identical create requests.
- Against a real local catalog: about 1,167 main and sub-session metadata entries, first read in about 0.1 s. Internal background sub-agent records are not all listed as main sessions.
- After the workbench creates a Codex or Claude session, the official CLI resumes it with the same native ID and correctly recalls a test marker from the first message; the reply appended by the official CLI is readable in the workbench's native history. Evidence: `artifacts/native-roundtrip.json`.
- Final build: 3 isolated systemd cycles passed (sleep protection with tool subprocesses, cleanup after parent SIGKILL, native ID recovery). The isolated mock CLI uses its own `CODEX_HOME` and never writes to the real official index.
- Browser: default Neutral light and dark themes, hiding and restoring both side panels together, persistence across reload. Screenshots: `output/playwright/native-light.png`, `native-dark.png`.
- An unsupported older Codex database produces an explicit error. Very long history messages are truncated in the UI preview; the full content stays in the official history file. The first release is limited to Linux and the verified CLI versions.
- After loading the real native catalog and history: main service RSS 27,256 KiB (about 26.6 MiB), peak since start 31,768 KiB (about 31 MiB); no managed agent or preview units left over. Evidence: `artifacts/native-memory.json`.

## Workspace namespace and compact navigation

- Symlinked spellings of the same directory split 65 raw `cwd` groups. `TestNativeNamespaceMergesAgentsAndPathAliases` first failed with `same directory split into 2 namespaces`; after the fix it and the full Go race suite pass.
- New `workspace` field: the canonical path identifier of a namespace; the native `cwd` is kept unchanged. Two spellings of the same physical directory merge; same-named projects under different parents stay separate; a missing last path component still resolves aliases through the nearest existing ancestor. A read-only check against real data gave 62 namespaces.
- Navigation now shows the directory short name, a single-line title and a small Codex/Claude badge; status and full path moved to the tooltip. Each group shows 5 sessions initially with "show more" (verified 5 → 15 in a browser). Removed `.topbar`, the global `.layout-tools` and the path row; a 48px header row remains and session rows are 30px. Theme and session controls moved to the "More" menu; the left and right panel toggles are always available. Default Neutral tokens unchanged.
- Real browser: one group contains both Codex and Claude sessions; both panels hide and restore; at 390×844 the composer sits at y=711.5 with a height of 80px. Screenshot: `output/playwright/compact-sidebar.png`.

## Pairing off by default and settings toggle

- New persisted `pairing_required` setting, default false. It is not enabled automatically even if a pairing-code file exists from before the upgrade. A new code is generated only when pairing is enabled; the file mode is 0600. The toggle lives under More → Settings. Enabling keeps the current browser logged in while other browsers must pair; disabling restores direct access.
- `go test -race ./...` passes, covering: default off, persistence of the setting, migration of old pairing-code files, an anonymous browser cannot disable enabled pairing, the pairing code is not cached, Host/Origin protection and existing preview isolation.
- `npm run build`, `npm run format:check` and `git diff --check` pass.
- Separate real browser: enters directly by default with the toggle off; after enabling, a new browser gets API 401, sees the pairing page, gets an error for a wrong code and logs in with the correct one; after disabling, a fresh browser enters directly again and the API returns 200.
- The local service was updated and left with pairing disabled and no managed agents or previews running. Screenshot of the settings UI (no pairing code shown): `output/playwright/settings-pairing-off.png`.

## English controls and telemetry

- Unicode title extraction now strips known Claude command wrappers and uses character-safe length limits; raw transcript files are untouched. The regression covers Chinese text, emoji, command-only input and internal wrappers.
- Installed versions: Codex 0.167.0, Claude Code 2.1.322. Read-only metadata probes returned 8 Codex and 14 Claude model entries, the native permission and mode choices, and real quota windows. No inference is used to query metadata.
- `go test -race ./...` passes. New tests cover cumulative counter replacement, token subset fields, persisted snapshots, pending settings, Codex mode/profile mapping, and Claude options surviving the switch to a native session ID.
- Both native roundtrips pass: the workbench creates a session, the official CLI resumes it, and the workbench reads the appended reply. Evidence: `artifacts/native-roundtrip.json`.
- Codex controls acceptance used GPT-6.1 Sol, medium effort, Plan mode and the read-only profile; effective settings were acknowledged and token/context data was present. Claude acceptance used `sonnet`, medium effort and Plan; the resolved model was `claude-sonnet-5-5`, Pending was false, and token/context data was present. Evidence: `artifacts/claude-controls.json`. The first Claude run exposed options being lost when the native ID was assigned; this was fixed with a regression test and the run repeated successfully.
- Screenshots `output/playwright/english-controls.png`, `english-dark.png`, `english-mobile.png` confirm English labels, dynamic model/effort/speed choices and the Pending status. User-authored Chinese titles stay in their original language.
- Native CLI output remains the source of truth. The historical fallback covers the main conversation only; live Claude model totals can include subagents. Unsupported metrics show "Unavailable". Token speed is labeled as an estimate, and the final average includes waits within the turn.
- Final browser check: `lang=en`, dark Neutral theme, composer visible at 390×844, model selectors present in the new-session dialog. Afterwards the main process measured VmRSS 30,220 KiB (29.5 MiB) and VmHWM 40,312 KiB (39.4 MiB); no managed agent or preview units remained; pairing stayed disabled.

## Ink-style session display

- Problems before: Claude history rendered `tool_result` as user messages; parallel tool results sitting on branch leaf nodes were lost (several WebSearch calls in a real transcript showed as interrupted); Codex live tool started/completed items were duplicated; long sessions loaded from the oldest 200 entries; SSE polled every second; every Claude token wrote two events, so long replies pushed earlier content out of the 2000-event window.
- New Go race tests: native block history with newest-first paging; parallel `tool_result` leaves; incremental merging without persisting stream events; event push latency; approval decision mapping (`acceptForSession`, `updatedPermissions`, deny feedback, cancel); re-sending pending approvals; the queue (queue while busy, send at turn end, pause after interrupt, resume and remove); filtering summaries of in-progress turns; thumbnails served only for raster images inside the working directory (rejects SVG, HTML, a disguised PNG, path traversal, symlinks, unauthenticated requests).
- 18 Vitest tests: Claude live blocks match history after reconciliation; no reconciliation before the transcript is written; tools without results are marked interrupted; nested sub-agents; unknown content blocks and Codex items render as generic rows; diff stats; plan and TodoWrite; status-line activity; media path restrictions.
- Real browser (isolated dev instance with its own data directory and port): Claude and Codex each completed a tool turn; keyboard approval 3 times; a queued message was sent automatically; Esc interrupt; history consistent after reload; inline PNG thumbnail; file list refreshed after the turn ended; dark theme and 390×844. The Todo panel is verified by unit tests only, because the local Claude configuration did not expose TodoWrite and Codex did not call its plan tool.
- Test sessions lived in a scratch directory. Native transcripts stay in the official CLI directories; the workbench never deletes them.

## Sidebar tree and composer hierarchy

- Before: about 1,100 native sessions were listed flat across about 60 project folders, only the first two expanded, with no search, no active group and no pinning; the model and usage options under the composer wrapped onto three lines; `style.css` contained three generations of overlapping sidebar and layout rules.
- New Go race tests: sidebar preference operations (idempotency, ordering, limits, concurrent updates), the `prefs` event, Codex native rename with fallback to a display name on failure, setting and clearing Claude display names, auth and Origin checks on the routes.
- 7 new Vitest tests: project grouping and nested sub-sessions, Active ordering, pin order and pinned projects on top, hiding and showing hidden sessions, display names included in search, multi-keyword Chinese search and filtering of empty projects, relative times and escaping of the resume command.
- Real browser (isolated dev instance): a pin made in one browser appeared in a second browser via SSE; pinned projects move to the top; renaming a Claude display name and a Codex native name (test thread); copying the resume command; hiding and the Hidden toggle; multi-keyword Chinese search; the composer grows from 54px to 108px with content; the usage panel opens; composer options stay on one line (44px) at 600, 728 and 860px widths; light, dark and 390×844.
- Removed 113 overlapping CSS rules and replaced them with single sections for layout, sidebar, header, composer and conversation rhythm.

## Group sessions by launch directory

- Investigation: for Codex, `threads.cwd` and the directory in the first `session_meta` of the rollout agreed for all 66 rollout files still present, so it already was the launch directory; scattered Codex sessions really were launched in sub-projects (69), via `codex exec` (45), in temporary directories (32) and in app chat folders (17). The Claude reader used the last `cwd`: 10 of 31 transcripts had been started in a parent workspace directory and then `cd`'d into a sub-project, so they were grouped wrongly and the resume directory was wrong too. It now uses the first `cwd`.
- Real data: top-level projects dropped from 77 to 5; Other contains Chats 17, Automated runs 48, Temporary 29; 44 Claude sub-agents are nested read-only under 9 parent sessions; a session that updated two sub-projects is labeled `example-api, example-app` and appears in the Related list of both. Sessions assigned to two generically named sub-projects were spot-checked and had indeed worked in those directories.
- New Go race tests: first-`cwd` priority and folder name recovery, source classification, Workspaces excluding temporary and home directories, sub-agents (listed, read-only, history keeps the sidechain, refuse to start), the activity index counting only tool calls, absolute and relative paths, thresholds, incremental offsets and persistence.
- 8 new Vitest tests: nesting and accumulated counts, sub-agent child sessions, the Other group, Related links and sub-project folders without sessions of their own, search reaching into sub-projects and related project names, ordering of pinned sub-projects, collapsing folders with a common prefix.
- Adjustment: folders that would contain only related sessions are no longer created unless pinned (seven such folders in the real data); those sessions stay in their launch project and carry a second line marked ↗. Folders and sessions are merged into one list ordered by latest activity (child activity counts toward the parent), pinned folders first, and "Show more" counts both. 37 Vitest tests pass; in real data the first 6 entries of the parent workspace folder are strictly ordered by activity time.

## Inline new session

- Before: a new session was created in a modal dialog that only accepted a pasted path. Without a name, the directory name became the native session name (Codex `thread/name/set`, Claude `--name`), so new sessions all ended up named after the parent directory.
- New Go race tests: `/api/dirs` defaults to the home directory, expands `~`, returns 403 outside home and 404 for missing paths, does not list symlinks that leave home, marks hidden and git directories, and requires login. Unnamed creation does not send `thread/name/set` and takes the title from the first message; only explicit names are sent.
- New Vitest tests: ordering of recent projects (pinned first, then by activity), skipping non-project sources, filtering, splitting paths for completion and displaying `~`.
- Real browser (isolated dev instance): no modal; recent projects list; a partial path under `~` completes to the matching directory and Tab continues; browsing home, entering a subdirectory, toggling hidden folders and choosing a folder; `/etc` returns 403; "+" on a project row preselects that project; typing a path in a scratch directory created a real Codex session whose title became the first message and which replied READY; the dropdown fits within an 860px-high window and at 390×844; light and dark.

## Resizable side panels and agent/status icons

- 5 new Vitest tests: width range; the conversation area keeps at least 420px at 1280 and 1024px viewports (the side being dragged gives way first); clamping does not change the stored value; no error when localStorage fails; read/write roundtrip.
- Real browser (isolated dev instance): dragging the left panel +120px gives 408px; with an HTML preview iframe open, dragging the right panel across the iframe still works (564px, conversation 468px); widths persist across reload; → adds 16px, Home sets 200px, double-click restores 288px; at a 1024px viewport the right panel shrinks automatically to 316px with a 420px conversation; no drag handle at 390px.
- All 11 session rows start with an agent icon; the 7 sessions in use by other clients show a monitor icon; a new Codex session running `sleep 25` shows a spinner and then a green dot. The hand icon for "awaiting approval" was not triggered in this run (the Codex sandbox auto-approved); it uses the same component as the other states.

## Settings pills show effective values

- Before: Effort, Speed, Mode and Permissions without an override showed only the setting name and looked unselected; sleeping sessions had an empty `effective` and the capability probe did not read defaults; a running Codex session kept only `model` from the thread response and Claude only `model` from init; turn acknowledgements and `applyOptions` overwrote effective values with empty overrides.
- Fix: the capability response gains `defaults` (Codex: `config/read` plus the default model's `defaultReasoningEffort`, permission from the workbench launch `:workspace`; Claude: reads only four keys from the three settings layers). Codex `reasoningEffort`, `serviceTier`, `sandbox` and `collaborationMode` from the thread response and the rollout `turn_context` are stored as effective values, as are Claude's `permissionMode` and `fast_mode_state` from init. Overrides are now layered on top. The history summary cache key gained a version prefix to force a re-read.
- Frontend: each pill shows an icon and the value; the setting name is in the tooltip and `aria-label`; a native select is overlaid transparently on the pill; the first dropdown item reads "Default (high)"; CLI defaults are dimmed and user overrides use the normal color.
- New Go race tests: precedence of Claude's three settings layers, reading only allowed keys, skipping broken files; Codex defaults (config first, default model as fallback); thread response mapping and layering on turn acknowledgement; rollout `turn_context`; Claude init (including `cooldown` and plan) and clearing overrides hands control back to the CLI. New Vitest tests: resolution order, a resolved Claude name maps to the named model rather than the Default alias, value names, "Default (x)".
- Real data (isolated dev instance): Codex and Claude show their configured defaults (model, effort, speed, mode, permissions) as pills. After waking a Codex test session the thread response contained `serviceTier: priority` and the same values were shown. Changing Effort to low switched that pill to the normal color with Pending; clearing it returned to high. The composer stays on one line at 564px; the new-session page shows the same pills; light and dark. Claude's mapping of a running init is covered by unit tests only; no real turn was sent.

## Follow sessions running in other clients

- Before: a session in use by another client loaded its history once when opened and never updated; the sidebar only refreshed the "in use elsewhere" icon every 10 s. While viewing such a session, telemetry also re-read the entire native file every second through `nativeUsage` (the largest local Codex rollout was 1.3 GB, the largest Claude transcript 70 MB).
- Approach: while a page views a session, its SSE connection follows the native transcript read-only, at most once per second, and pushes only new or changed records (`event: external`). Claude uses an incremental index that reads only new bytes and reuses the existing main-branch selection. The Codex rollout is an internal format, so a resident read-only app-server reads the latest two turns (on a 1.3 GB thread the first call took 0.48 s and later calls 10–20 ms, and it sees new items while another process is writing). Running state comes from the end of the transcript: Codex `task_started` / `task_complete` / `turn_aborted`; Claude from the last message (`stop_reason`, a pending prompt, `[Request interrupted`). The first read scans back from the end of the file with a window that starts at 1 MiB and doubles. A branch rollback or a gap makes the frontend reload. Usage reading is now incremental with a byte-level prefilter.
- Also fixed: when an `attachment` record followed a parallel tool result, the history reader treated that result as an abandoned branch and the tool showed as interrupted. It now only checks whether a message continues from it.
- Not possible: token-by-token streaming of the other client's reply (the CLI does not write increments to disk), seeing its pending approvals (not written until handled), and approving or sending on its behalf.
- New Go race tests: running-state rules (sidechains ignored, interrupts, non-marker Codex records do not affect state); the scan-back window crossing 1 MiB to find the prompt; partially written lines are not consumed; re-read after truncation; incremental index matches a one-shot read; the follow flow (first round sends only state, first change sends the tail page, later only new records, nothing sent without changes, branch rollback requests a reload, final state sent after the other client releases the session); incremental usage; attachments not affecting parallel results. New Vitest tests: follow merges without duplicates and match the full history; wrap-up at turn end.
- Real data (isolated dev instance): a Claude session running in a terminal was detected as `external_running`. Commands, explanatory text and a README edit made during an observation script appeared within about 1 s; the first change sent 80 records (188 KB), later changes 2–4 each. The status line read "Working… (16m 44s · in another client)" with the turn timer counted from the current prompt, and the header read "Running elsewhere · Read only". `codex exec` running four `sleep 5` commands in a scratch directory: each command appeared about 1 s after it finished (one record each); afterwards the state became Sleeping, the composer was unlocked and "Worked for 39s" was shown.

## Read-only sessions falsely shown as interrupted at the end

- Cause: native history cannot distinguish "still running in another client" from "interrupted". When the Codex app-server rebuilds from a rollout, any turn without an end marker is reported as `interrupted` (a turn running in another process read as `interrupted` throughout and as `completed` only after it finished). Before an earlier fix, that summary was dropped only for turns the workbench ran itself, so every externally running Codex session ended with "Interrupted by user". For Claude, history loading did not treat an externally running session as having a turn in progress, so tools without results were closed as "Interrupted". Local rollouts: 2877 turns ended normally, 26 were genuinely interrupted (`turn_aborted`, all with reason `interrupted`), and none started without an end marker.
- After the earlier fix three cases remained: the frontend decided whether to close out history based on sidebar state (up to 10 s old); for Codex, reading the turn and determining running state were two separate reads, so a notice could appear at the boundary and never go away; tabs opened before an update kept running the old frontend.
- Fix: the history API returns a server-side `running` flag (a turn run by the workbench or still running in another client) and the frontend uses it to decide whether to close out. Followed records go straight to the adapter and are applied to the current state, so the real end of the same turn (for example `completed`) removes an earlier interrupted notice. The SSE connection first sends `hello` with a hash of the embedded `index.html`; if the version differs after a reconnect, the page shows "Workbench was updated" with a reload button.
- New Go race tests: history of an externally running Claude session returns `running: true`, then `false` after it finishes; the event stream sends `hello` with the build version first, and a different web build yields a different version. New Vitest test: a Codex turn first read as interrupted loses the notice once following reaches `completed`.
- Real reproduction: Playwright froze the sidebar list at its state before the turn started (simulating no refresh within 10 s), and `claude -p --resume` made an idle test session run `timeout 25 tail -f /dev/null`; the session was opened right after the tool call was written. The old build (main service) showed the session as Sleeping and the tool as "Interrupted" until the result was written 26 s later. The new build under the same conditions showed "Running…", a status line "Running Bash(…)", and switched to completed at the end. Reload notice: restarting the dev instance with a different web build while the page was open showed the notice after reconnecting.

## Terminal colors

- Basis: native transcripts contain plain Markdown only; colors come from each CLI's renderer and theme. From the Claude Code 2.1.322 binary: inline code and code blocks without a language use the `permission` color (dark `rgb(177,185,249)`, light `rgb(87,105,247)`); level-1 headings are bold italic and underlined, other headings bold; bold italic text is not colored; syntax themes are Monokai Extended (dark), GitHub (light) and the ANSI theme `ansi`, mapping highlight.js scopes to colors; 16 keywords such as `const`, `let`, `function`, `def` and `fn` use the `_storage` color. From the Codex TUI source (`markdown_render.rs`, `render/highlight.rs`): styles come from the syntax theme, default Catppuccin Mocha (Latte on light backgrounds); inline code (`markup.inline.raw`), heading levels, bold italic, links and quotes take colors from the tmTheme; only code blocks with a language are highlighted.
- Decisions: body text keeps a proportional font; Claude uses the default RGB theme; this round covers Markdown colors, code highlighting and ANSI in tool output.
- Implementation: the conversation area gets `data-agent`, and colors are CSS variables per agent and per light/dark theme. `rehype-highlight` is loaded lazily as a separate chunk (178 kB, 54.5 kB gzip) only when a block with a language is present, showing plain text first; the main chunk grew from 633.8 kB to 638.4 kB. The ANSI parser supports SGR reset, bold, dim, italic, underline, 16 colors, 256 colors and truecolor; other CSI and OSC sequences are stripped. `npm audit` reports 0 vulnerabilities.
- 7 new Vitest tests: ANSI styles and reset; bright, background, 256-color and truecolor; stripping non-color control codes and merging identical styles; `stripAnsi`; blocks with a language are highlighted and `const` is tagged as storage; blocks without a language or with an unknown language stay plain; inline code is not highlighted.
- Real data (isolated dev instance, dark and light): Claude inline code computed as `rgb(177,185,249)` / `rgb(87,105,247)`; in a `bash` block `cd` is Monokai green / GitHub blue and comments use each theme's comment color. In a real Codex session, inline code is `rgb(166,227,161)` / `rgb(64,160,43)`, bold `rgb(243,139,168)` / `rgb(210,15,57)`, links `rgb(137,180,250)` / `rgb(30,102,245)`, and a flowchart block without a language stays plain. `claude -p` ran a `printf` emitting ANSI in a test session: when expanded, FAIL is red bold, `(12 ms)` dim, PASS green, and 256-color orange and truecolor blue are correct; the collapsed summary is plain text.

## In-session file paths, file manager and media viewer

- Cause: relative paths in replies are relative to the directory the agent was in at the time, but the workbench always resolved them against the launch directory. Example: a session launched in a workspace folder had records whose `cwd` was a sub-project `<sub>`, and `video/plan.json` actually lived in `<sub>/video/`; `EvalSymlinks(<workspace>/video/plan.json)` in `confined` reported the first missing segment (`lstat …/workspace/video`). Thumbnails and image mentions in output failed the same way.
- Fix: new `resolveSessionPath` tries, in order, the record's directory (which must be inside the launch directory), the launch directory, and sub-projects the session worked in. The result must stay inside the launch directory (literal `../` is rejected first, then resolved symlinks). When nothing matches it reports "not found: … (looked in <sub>/, ./)" while still matching `fs.ErrNotExist`. Claude history events carry the record's `cwd`; the frontend attaches `cwd` to blocks when applying native records (Codex uses the command item's `cwd`), and each row provides it to path components through `BaseContext`; file preview, media and reveal requests pass `base`. The media endpoint now serves images and video (type sniffing, 4 GiB video limit, Range). `POST /api/sessions/{id}/reveal` calls `ShowItems` / `ShowFolders` through `busctl` and falls back to `xdg-open` on the containing folder; arguments are passed individually without a shell, with a 5 s timeout. New popup viewer: zoom, pan, pinch, 1:1, fit, gallery, video playback, Show in Files, open in the side panel.
- New Go race tests: record directory, sub-project fallback, absolute paths, file URLs, `..` inside the record directory, record directory preferred over the root, root preferred over sub-projects, readable not-found message without leaking `lstat`, `../`, absolute paths outside the root, symlinks pointing outside, an untrusted `base` outside the root; history events carry `cwd`; media endpoint video 206 with Range, rejecting SVG and HTML disguised as mp4, 400 for escaping the root, 32 MiB image limit; reveal `busctl` arguments (ShowItems for files, ShowFolders for folders), only `xdg-open` on the folder when FileManager1 is missing, rejection outside the root, 401 when not logged in, 403 for cross-origin (tested with a stub executor, no windows opened). New Vitest tests: Claude blocks carry the record `cwd` (including results merged into tools), Codex command item `cwd`, zoom keeps the pixel under the cursor fixed, zoom limits, fit and centering, gallery wrap-around.
- Real data (isolated dev instance): in that session, an image written relative to `<sub>/video/build/out`, another relative to the sub-project, a video path written relative to the launch directory, and the sub-project fallback without `base` all returned 206 from the media endpoint. File preview of a sub-project file with `base` worked, a missing file returned a readable message, and `../../../etc/hostname` returned "path outside working directory".
- Browser: an image chip opens the viewer (1920×1080 fitted to 67%); wheel zoom to 281%, drag to pan, 1:1 gives 100%, `0` returns to fit, Esc closes. A video of several minutes autoplays and seeks to its middle, with media requests returning 206. In the right-hand file list, entering `<sub>/video/build/out` and clicking an image shows "2 / 6", and → switches to the next image. Paths such as `<sub>/video/build/out/` and `notes.txt` render as clickable inline code. At 390px the toolbar wraps, the image refits to 20%, and there is no horizontal scroll; light and dark. One reveal call on the desktop returned `<sub>/video/plan.json` and a file manager window opened over the session bus.

## Live status after sending

- Symptom: after sending a message in a Claude session run by the workbench's own engine, the screen showed no change for a long time.
- Cause 1: the server emitted the user message and the running state only after the engine was ready. Codex also waits for all MCP servers to start (`mcpServer/startupStatus/updated` is a non-persisted event, so it does not show in the database), which took 4–6 s locally with the state still idle and nothing on screen. Once an MCP server stayed in starting and the send failed after 30 s with "agent initialization timed out".
- Cause 2: during a 40 s turn, Claude sent only `system/status: requesting` and a `system/thinking_tokens` event every 1.2 s (estimate rising from 50 to 1800), with the thinking text arriving all at once at the end. These events were ignored, so the status line showed a static "Working…". With the local Codex config `summary: none`, Codex also produces no text while reasoning.
- Fix: the frontend shows the message immediately ("Sending…") along with "Starting …", replaced when the server echoes it. While waiting for MCP, the server sets the state to starting and telemetry reports `phase: mcp` with the ready count, so every tab shows "Starting MCP servers (n/m)"; after 60 s the message is sent anyway. During a turn, `trackProgress` counts output tokens (Claude thinking from `thinking_tokens`, avoiding double counting with thinking text; reply text estimated; Codex reasoning and reply deltas; reported usage replaces the estimate when larger) and tracks the phase. Telemetry exposes `turnTokens` and `phase`, and tok/s includes thinking. The timer starts when the page sends and is not reset when the engine finishes starting.
- New Go race tests, driven by recorded event sequences: Claude phase and count when thinking has only estimates, thinking text not counted twice, tool and reply phases; Codex reasoning, tools, usage replacing estimates, replies; no progress in telemetry outside a turn; state starting and telemetry 0/1 while waiting for MCP, immediate send once ready, send after the wait limit when a server never becomes ready. New Vitest tests: phase text (MCP progress first, concrete actions over phases), token abbreviations and rounding, the sending message, the timer start.
- Real use (isolated dev instance): Claude cold start showed the message and "Starting Claude…" after 0.01 s, replaced by the server echo at 0.5 s, then "Waiting for the model…". With a prompt that needs reasoning, "Thinking… (5s · ↓ 50 tokens · ~10 tok/s)" climbed every second to 650 tokens, then "Responding… ↓ 668 tokens". Codex cold start showed "Starting Codex…" after 0.01 s, "Starting MCP servers (4/8 → 7/8)…" from 1.5 s, and after sending at about 7–9 s "Waiting for the model… (7s)" with the timer continuing, then "Responding… (10s · ↓ 26 tokens)".

## Local data retention and LAN access

- Database: events were append-only (1106 rows since early that morning, a 940 KB file plus a 4 MB WAL), and about half of the native events were progress-only signals (MCP startup status 121, `thinking_tokens` 95, `system/status` 21, and others). These progress events are no longer persisted (they still drive the status line in memory). Events are kept for 7 days and at most 2000 per session, cleaned at startup and hourly, followed by `wal_checkpoint(TRUNCATE)`; `VACUUM` runs when free pages exceed 8 MB and a quarter of the file. The size is shown in settings. Reasoning summaries were left unchanged by decision (with `model_reasoning_summary=auto`, gpt-6.1-sol does return summaries; currently TUI, exec and workbench turns all use `none`).
- Access: the default listen address is `0.0.0.0:17880`. Loopback and private-network clients may use any IP, the localhost names, single-label host names, local suffixes and the machine's own host name, subject to the pairing toggle. Other domain names require pairing-code login (DNS rebinding defense), and `auth/status` returns `reason: host` so the page can explain why. Public clients are accepted only with a standard host and always require login. Mutating requests must have an Origin that is same-origin with Host.
- New Go race tests: cleanup by age and per-session limit, newest events kept and small sessions unaffected, compaction and size reporting; progress events not stored while normal events are; classification of local names and private sources (IPv4/IPv6, mapped addresses, CGNAT, public); combinations of source and Host (loopback, LAN IP, host name, `.local`, `[::1]`, external domain 401, public standard host 401, public IP host 403); same-origin and cross-origin mutations; access after login from an external domain and from public addresses; `reason: host`. Existing tests now send requests from a loopback source, and the expected result for an external domain changed from 403 to 401.
- Real use (isolated dev instance listening on `0.0.0.0:17890`): `127.0.0.1`, a LAN address (`192.168.x.y`), the machine's host name and `localhost` all return 200; `evil.example` resolving to the machine returns 401 with `reason: host` and `pairingConfigured: false`. A browser opened via the LAN address loads the sidebar, receives the event-stream `hello`, and two sidebar writes return 200; opening via `evil.example` shows the explanation that a pairing code is needed. The host firewall already allowed 1025–65535/tcp. The settings API returns `storageBytes` and `retentionDays: 7`.

## `/` commands and `$` skills in the composer

- Basis: Claude's `initialize` response includes `commands` (64 entries with name, description, argument hint and aliases), and `system/init` includes `skills` (29) and the terminal-only `terminal_slash_commands` (doctor, color, focus, reload-plugins); `/name args` sent as a user message is executed by the CLI itself. The Codex app-server provides `skills/list` and skill input items; its slash commands are implemented in the TUI (about 65, mostly terminal display features). Those that map to app-server calls are `thread/compact/start`, `review/start`, `thread/goal/*`, `thread/name/set`, `thread/fork`, `mcpServerStatus/list` and `thread/shellCommand`; plan mode is `collaborationMode`.
- Fallback probe for the Claude skill list: sending the local command `/context` with `--no-session-persistence` yields `system/init`; measured cost 0, API time 0 ms, 0 turns, and no transcript written.
- Implementation: `GET /api/sessions/{id}/commands` (Claude native commands minus terminal-only and internal ones, workbench commands override same-named ones, skill descriptions taken from the command catalog; Codex uses a mapping table plus skills) and `POST /api/sessions/{id}/command`. On send, a leading `$skill` becomes `/skill` for Claude; for Codex `$skill` adds a skill input item, unknown `/` commands are rejected and `//` is literal. Claude local command output (live: an assistant message with `local_command_run`; native: `system/local_command`) renders as Markdown and stays in history. `/fork` names the new session "Fork: original title" and makes it in its own engine; the original engine is left alone. Settings returned by setting commands are pushed to the pills immediately.
- New Go race tests: catalog merging (workbench overrides, hidden terminal-only and internal commands, skill classification and descriptions, aliases, the Codex mapping table); send rules (Claude `$` to `/`, multiple Codex `$` become skill items, `$5` is not a skill, unknown `/` rejected, `//`); commands (`/plan`, `/fast`, compact and review start a turn with the right parameters, goal and mcp notices, fork returns the new session and puts the original engine to sleep, `/default <task>` is sent, unknown commands rejected, read-only sessions rejected); history keeps local command output. New Vitest tests: trigger positions (`/` only as the first word, `$` depending on the CLI), ordering and aliases, completion text, routing; local command output identical live and in history.
- Real use (isolated dev instance, test sessions): Claude catalog 62 entries and 29 skills; the `/` list appears, `/con` gives config / context / update-config, Esc closes only the list; `/context` is run by the CLI and shown as a Markdown table; `$da` Tab-completes to `$dataviz `; `/plan` and `/default` switch the mode pill. Codex catalog 18 entries and 69 skills; the `$` list appears; `/mcp` lists servers and tool counts; `/goal` set, view and clear all show notices; `/theme` reports an unknown command and the text returns to the composer; `/fork` took 4.7 s, the new session's title has "(fork)" and is editable, and the original session sleeps. No horizontal scroll at 390px; light and dark.
- The running state of external Claude sessions now comes from Claude's own process registry (`status` in `~/.claude/sessions/<pid>.json`: `busy` / `idle`), falling back to the end of the transcript only when that field is missing. This fixes compaction summaries that looked like prompts and made idle sessions show as running. New Go tests: `idle` overrides a transcript ending in a tool call, `busy` overrides a finished turn, and the transcript is used when the field is absent. Real check: after restarting the main service only the session actually running in a terminal showed as running, and previously misjudged sessions were idle again.
- Command list interaction: each row is a single line with no horizontal scroll; the description is truncated with an ellipsis, name and argument hint have limited width, and the badge always stays on the right. When a row is selected (arrow keys or mouse) for 0.5 s and its text is truncated, a tooltip shows the full name, hint and description (placed above when there is no room below, fixed to the page so the list does not clip it, hidden on scroll, mouse leave or Esc). Plugin skills (for example `anthropic-skills:docx`) are matched by their short name in the CLI command list and marked as skills, so `$docx` sends `/docx`; duplicate short names are not matched. New Go test for plugin skill matching. Real check: at 1640px, 820px (2x, dark) and 390px there is no horizontal scroll, badges stay inside the list, rows are 30px high, the `/docx` tooltip shows the full 951-character description, and skill badges went from 18 to 26.

## macOS, Windows and Linux packaging and installation

- Runtime layer: when the workbench is not running as the systemd service `agent-workbench.service` (macOS, Windows, Linux without a systemd user manager), engines and managed previews run as child processes, grouped with their descendants in a process group (Unix) or a Job Object (Windows, `KILL_ON_JOB_CLOSE`). Busy detection still means "processes added after ready" (Linux reads `/proc`, macOS uses `kern.proc.all`, Windows reads the job's process list). Whether an engine is ours is decided by its process set (`Owns`) rather than a single PID. The Codex write lock uses `LockFileEx` on Windows; outside Linux, Claude's process registry is protected against PID reuse by checking liveness and process name (claude / node). "Show in file manager" uses Explorer on Windows.
- Commands: new `status`, `install`, `uninstall` and `version`; `serve` can run directly in the foreground; without systemd, `stop` goes through `/api/local/shutdown` (loopback source and the token from `server.json` only). `install` first confirms that start-at-login can be configured, then stops the old instance, copies the binary, records `service-env.json`, sets up a systemd user service, launchd agent or Run registry entry, and starts it.
- New Go tests (runnable on all three platforms): `testdata/fakeagent` verifies DirectLaunch input/output, busy detection, `Owns`, Stop ending the whole process tree, and cleanup of children when the engine exits; source and token checks on the local stop route; `Run` writes and removes `server.json` and can be stopped via the route; `service-env.json` contains only paths and proxy settings, no keys; quoting and escaping in the systemd unit; end-to-end `start` / `status` / `stop` on the built binary. End-to-end `install` / `uninstall` runs only in CI (`AGENT_WORKBENCH_INSTALL_TEST=1`). 12 tests that depend on POSIX paths are explicitly skipped on Windows.
- Real checks (Linux): in direct mode (port 17891, scratch data directory) real Claude replied `direct-ok` and real Codex replied `direct-codex-ok`, with the engine running as a child of the workbench; after stopping the Codex session, its 4 MCP child processes (in separate process groups) all exited; CLI `stop` went through the route with exit code 0 and `server.json` was removed. With systemd simulated as unavailable, `start` launched a background process, and `install` made no changes when start-at-login could not be configured. A real systemd user service was installed under a scratch test name: enabled and started, `stop` / `start` worked, and `uninstall --purge` removed the unit, the enable link, the binary and the data. After rebuilding, the main service still ran in systemd mode; a new session's engine was an `agent-workbench-session-*` unit, replied `unit-ok`, and the unit was removed when the session ended.
- Packaging: `make dist` (GoReleaser v2.19.0) produces Linux amd64/arm64 tar.gz, deb and rpm; a macOS universal (x86_64 + arm64) tar.gz; Windows amd64/arm64 zip files (console build plus the GUI-subsystem `agent-workbenchw.exe`); and `checksums.txt`. The extracted Linux build runs `version` and `status`; the rpm installs `/usr/bin/agent-workbench` and prints a post-install note. Running on macOS and Windows, including real agent sessions, was not verified locally and needs CI and real machines.

## Archiving and deleting sessions, hover pinning, settings loading state

- Codex native operations `thread/archive`, `thread/unarchive` and `thread/delete` (parameter `threadId`) go through a one-shot app-server call. The session's engine is stopped first; the request is refused while a turn is in progress, an approval is pending, messages are queued, or another client holds the session. The catalog now lists all Codex threads with an `archived` flag, and archived sessions refuse `Start` / `Send`. Delete also removes the workbench's events, the session row, `options:` / `telemetry:` settings, activity counts and pin/hide/alias entries. Claude Code has no local session archive or delete (`archive_session` is for remote background tasks), so Claude sessions can only be hidden in the workbench.
- New Go tests: archive, unarchive and delete send the right methods and `threadId` in order; a running engine is stopped before archiving; sending after archiving is refused; delete removes workbench data (leaving only a `deleted` event to notify other tabs); requests are refused without sending anything for Claude, during a turn, or while the Codex write lock is held; the catalog lists `archived=1` threads and flags them. New Vitest tests: archived sessions do not appear in projects, Pinned, Active or search (their child sessions are hidden too), and appear flagged once "Archived" is opened.
- Real checks (scratch instance on 17891, touching only test threads in a scratch directory): after archiving, the Codex state database has `archived=1` and the rollout moved to `archived_sessions`; unarchiving restores both. Sending while archived replies "session is archived; unarchive it to continue". UI: the pin button appears only on hover, and clicking it moves the session to Pinned and turns it into Unpin. The Codex menu is Rename / Copy resume command / Copy session ID / Archive / Delete…; the Claude menu is Rename / Copy resume command / Copy session ID / Hide from sidebar. After archiving, the row disappears and the footer shows "Archived 109"; opening it shows dimmed rows, a banner and a read-only composer, and Unarchive restores the session. The delete dialog focuses Cancel by default. Deleting while the engine was running: the dialog showed "Deleting…", closed after 2.5 s, the row disappeared and the page moved to the new-session view; both the state database row and the rollout were deleted. Dark theme; 390px touch layout (the selected row shows the pin and menu, no horizontal scroll).
- Settings loading: with capabilities, telemetry and defaults delayed 3 s by request interception, switching from a Claude session to a Codex session shows "Loading…" on all four pills within 0.6 s (no Claude model shown), then the Codex values. Switching back to the cached Claude session shows values within 0.15 s. Changing the agent from Claude to Codex on the new-session page likewise shows "Loading…" before the Codex model and defaults.

## Steering a running turn

- Native mechanisms: Codex 0.167 has `turn/steer {threadId, input, expectedTurnId}`. Claude Code 2.1.322 accepts user messages sent during a turn (`command_lifecycle` queued → started) and includes them at the next step (the transcript records a `queued_command` attachment and `absorbed_mid_turn`). When `capabilities` in `system/init` include `interrupt_send_now_v1`, `interrupt {send_now, message_uuid}` (Ctrl+X Ctrl+S) processes the message immediately. Measured: send-now while the model is writing a reply aborts the turn (`aborted_streaming`, with "[Request interrupted by user]" in the transcript) and runs the message as the next turn. So Enter uses the same plain steering as the TUI, and send-now is used only when the user clicks "Send now".
- New Go tests: Codex steering sends `turn/steer` (current turn ID, skill and text items), retracts the displayed message and queues it when refused, and starts a new turn when idle. Claude steering writes a message with a uuid and does not send-now automatically; lifecycle updates notify the page with a `steer` event; `SendNow` sends `send_now` with that uuid and is refused once the message was absorbed or when the capability is missing. If send-now aborts the turn while a steer is still waiting, the workbench stays running and becomes idle only after the steered turn ends. Stop sends `cancel_queued` and cancelled steers return to the paused queue. Commands cannot be used to steer; while an approval is pending, messages are queued instead. Queued messages are removed when steered and put back on failure. Claude history shows `queued_command` (prompt) attachments as steered user messages and hides task notifications; Codex history marks the second and later user messages within one turn as steers. New Vitest tests: display and marking of steered messages, the marker kept on the Codex echo, retraction, Claude waiting and send-now states, steers in history.
- Real checks (scratch instance on 17891, test sessions in a scratch directory): while Codex ran four `sleep 5` commands, Enter steered "end your reply with BANANA", then "mention 42" was queued and the Steer button pressed; the final reply in the same turn contained both 42 and BANANA, and both steer markers survived the end of the turn and a reload. Steering Claude while it read three files: the transcript shows `absorbed_mid_turn` with no interrupt marker, the final reply contained BANANA, and the state never went idle. Steering Claude while it wrote a long reply without tools showed "Claude reads it at its next step · Send now"; clicking Send now produced BANANA immediately. At 390px the queue row with its three buttons has no horizontal scroll; light and dark.

## Sidebar status column alignment

- Action buttons on session and project rows (pin, ⋯, new) no longer reserve space. Status icon, time and count are right-aligned in a single column on every row, matching the counts in section headers (measured right edge 273px everywhere, difference 0).
- When shown (hover, keyboard focus, open menu, selected row on touch screens), the buttons float over that column using the row's own background, so title width and status icon position do not change (253px and 273px before and after hover).
- Buttons hide when the mouse leaves after a click. They are hidden with opacity rather than removed, so Tab moves through title, Pin and ⋯ in order.
- The container was renamed `side-actions` to avoid clashing with the reply copy button's `.row-actions` (copy button position and clickability verified unaffected).

## Dialog and side panel glow in dark mode

- Cause: `.modal` and the overlay side panel on narrow screens (`.artifacts`, at 850px or less) used `var(--muted-foreground)` as the shadow color, which is light gray in dark mode (`oklch(0.708 0 0)`) and looked like a backlight. Replaced with new `--shadow-lg` (dialogs) and `--shadow-drawer` (overlay side panel), black in both themes (opacity 0.16 / 0.14 in light, 0.6 / 0.5 in dark). Dialog and overlay panel backgrounds now use `--popover`, slightly lighter than the page in dark mode.
- Measured (dark and light; desktop 1280px and phone 390px): the settings dialog shadow changed from `oklch(0.708 0 0) 0 25px 80px` to `rgba(0,0,0,0.6) 0 24px 64px`, and the phone side panel from `oklch(0.708 0 0) -20px 0 70px` to `rgba(0,0,0,0.5) -16px 0 48px`. Screenshots show no glow around the dialog or along the panel's left edge, and the light theme looks unchanged. The delete confirmation and preview service dialogs share `.modal`.

## Color themes

- Eight themes, each with a light and a dark palette, next to Default: Everforest (Medium), Gruvbox (soft), Solarized, Paper (own sepia palette), Catppuccin (Latte / Mocha), Rosé Pine (Dawn / Moon), Nord (Snow Storm / Polar Night) and Tokyo Night (Day / Storm). Values were taken from each project's published palette files (sainnhe/everforest palette document, morhetz/gruvbox colors, catppuccin/palette JSON, rose-pine/neovim palette, arcticicestudio/nord-vim, tokyonight kitty themes). A theme sets the interface tokens, the 16 ANSI colors, the conversation colors (`--t-*`) and nine syntax colors (`--syn-*`); `themes.css` holds one block per theme and mode on `[data-palette]`, so the picker's swatches render each theme in place. Named themes override the per-agent heading, link, quote, inline-code and highlight.js rules; Default keeps each CLI's colors.
- Contrast (checked by `themes.test.ts` for every theme and mode): body text 4.5:1 on page, cards, popovers, sidebar and code blocks; muted text 4.5:1 on the page (3:1 on code blocks); button text 4.5:1; state colors, headings, links and inline code 3:1; quotes 4.5:1; syntax colors 3:1 on code blocks (plain variables 4.5:1); ANSI colors on tool output no lower than Default's own palette there (1.9:1 light, 2.9:1 dark, grey 2.6:1). Colors below a target had only their OKLCH lightness moved, keeping the hue; the largest changes are Nord's accents in light mode (Nord has no light palette) and Everforest Light's grey. The test also fails when Default gains a color token that themes do not define, when `style.css` colors a highlight.js class or `--t-*` variable that themes do not override, and when the first-paint script's theme list differs from `themes.ts`.
- Default unchanged: computed colors of page, sidebar, selected row, header, composer, pills, user message, inline code, diff, side panel, muted text, status, every probed highlight.js class, the 16 ANSI colors and the `--t-*` variables, in a Claude and a Codex session, light and dark, were identical before and after (0 differences). The Default tokens additionally match `[data-palette="default"]` for its swatch; `--info` moved into the main token block without changing its value.
- Real checks (scratch instance on 17891, demo project): a Claude and a Codex demo session each ran one `printf` with eight ANSI colors and replied with three heading levels, emphasis, inline code, a link, a quote, a list and TypeScript and Python code blocks. Screenshots of every theme in light and dark for both sessions were reviewed; both agents render identically under a named theme. A first round showed Gruvbox Dark's red, Nord Light's accents and several dark greys too faint in tool output, which led to the ANSI floor above. The ⋯ menu shows Mode as a three-way switch and Theme as a collapsible list with swatches; it fits at 1440×900 and 390×800 (612px tall with the list open). Choosing a theme sets `data-palette` and `workbench-palette` at once; Dark sets the class and `workbench-theme`; Default removes the attribute. With the app's JavaScript blocked, a reload already paints the stored theme (Nord dark, Paper light, Tokyo Night with the system's dark mode), so there is no flash; an unknown stored theme falls back to Default.

## Access from other devices: only this computer is open, pairing code or password

- Rule: a request is this computer only when it comes from a loopback address and names a loopback host (`localhost`, `*.localhost`, `127.x`, `[::1]`). Everything else follows `remote_access`: `off` (default) answers with a 403 page, `pairing` serves the app and needs a pairing session for the API, `password` puts HTTP Basic in front of every request and ignores pairing sessions. Settings shows one choice (Off / Pairing code / Password), because with the password on the code is not asked. The previous local-name rules (single-label names, `.local`, the machine's host name) are gone: every name other than loopback signs in, which also covers DNS rebinding. Installs with `pairing_required=true` become `pairing`, all others `off`.
- Credentials: default username `workbench` and a 16-character password without look-alikes, in `access-password.json` (0600, written atomically like `pairing-code`); username 1–64 characters without `:`, password 8–128, no control characters. Comparisons are constant-time; failed sign-ins (password and pairing) are limited to 10 per minute per client address. Pages for other devices carry `X-Workbench-Access` (`off`, `sign-in`, `limited`), and an open page reloads on such a response, so the browser shows that page or its sign-in prompt instead of an error.
- New Go tests: the local/auth/denied table (loopback names over IPv4, IPv6 and mapped addresses; rebinding names, the machine's name and LAN IP from loopback; a LAN client claiming `Host: localhost`; public clients); default off (pages and API 403, no secret files created); pairing (local open, the LAN gets the page and 401 on the API until login, cookies HttpOnly and SameSite=Strict, a mode change ends sessions, code persisted 0600, sessions lost on restart, attempts limited per address); password (401 with the exact challenge on page, API, events and status; wrong password 401; pairing cookie refused; cross-site PUT refused; invalid edits rejected without changing anything; an edit from a signed-in LAN device makes the old credentials fail at once; persisted 0600, kept across restarts, regenerated if the file is gone, kept when switched off); migration. Tests that checked signed-out access from loopback now ask from a LAN address. New Vitest tests: the reload/pairing decision for refused calls, password generation, and the warning shown to a remote device.
- Real checks (scratch instance on `0.0.0.0:17891`, "another device" = requests to this machine's LAN IP): Off: `127.0.0.1`, `[::1]` and `agent.localhost` answer 200; the LAN IP, a LAN request with `Host: localhost`, and a loopback request for `evil.test` get 403 with the page. Password: 401 with the challenge without or with wrong credentials; `/`, `/api/sessions` and the event stream work with them; 10 wrong attempts make the right password get 429 from that address while this computer is unaffected; a username with `:` or a 5-character password is rejected; after editing, the old credentials get 401 and the new ones 200. Pairing: the LAN IP gets the page, 401 on the API, Basic credentials alone are refused, and the code signs in. In Chromium: a context without credentials fails on the Basic challenge (headless cancels the prompt; the 401 page reads "Sign in to Agent Workbench"); with credentials the app loads at 390px; on that device, generating a new password shows "This device will ask for the new username and password" and saving reloads into the sign-in; in pairing mode the code form leads to the app; after Off, a reload shows the off page. Settings checked at 1280px and 390px, light and dark, without horizontal scroll.

## Relays on this computer: proxy headers, and sign-in on this computer too

- Problem: "this computer never signs in" also covered anything relayed through it. A TCP tunnel (`ssh -R`, frp, socat) lets the visitor send `Host: localhost`, and nginx's default `proxy_pass http://127.0.0.1:…` sends `Host: 127.0.0.1:…`; both arrive from loopback, so the visitor got full control. Before access from other devices existed, turning on pairing protected this case; the new rule had lost that.
- Fix 1: a loopback request with a proxy header (`Forwarded`, `Via`, `X-Forwarded-For`, `X-Forwarded-Host`, `X-Forwarded-Proto`, `X-Real-IP`, `CF-Connecting-IP`, `True-Client-IP`, `X-Client-IP`) is not this computer; browsers never send these. Fix 2: the `local_signin` setting ("Sign in on this computer too" in Settings) makes this computer sign in with the pairing code or password as well. It is refused with access Off (and choosing Off clears it), ignored at start if the database pairs it with Off, survives restarts, and ends existing sessions when changed. When pairing applies to the browser that saves, it gets a session and stays connected. Settings now reports `thisComputer` and `localSignin`; `auth/status` reports `local: false` while this computer must sign in.
- New Go tests: each proxy header turns a loopback `localhost` request into one that signs in; with access off a relayed request is refused, and with the password a relayed change without credentials gets 401; local sign-in is refused with Off, keeps the saving browser connected under pairing while others get the code screen, blocks switching to Off, makes this computer get the Basic challenge under the password, persists, and is ignored when stored with Off. New Vitest cases for the warning shown to this computer.
- Real checks (scratch instance on `127.0.0.1:17891`): with access off, `Host: localhost` requests carrying `X-Forwarded-For`, `Forwarded`, `X-Real-IP`, `Via` or `CF-Connecting-IP` get 403, including a write with a matching `Origin`; a plain request gets 200. With the password and sign-in on this computer, a plain loopback request gets 401 and the password 200. In Chromium: the switch is disabled while Off is chosen; with pairing it shows "This computer signs in too", the saving browser stays connected, a second browser on this computer gets the code screen and then the app; choosing Off clears the switch; with the password the dialog warns "This browser will ask for the username and password", a browser here without credentials meets the Basic challenge (headless Chromium cannot answer it, so its requests wait on the prompt a person would see), and one with credentials loads the app and can switch everything back off, after which this computer is open again. Checked at 1280px light and 390px dark.

## Allowed origins (HTTPS tunnels)

- Problem: through a Cloudflare Tunnel (`https://<name>`, cloudflared on this computer) the workbench loaded and signed in, but every change got `403 invalid origin`: the browser on the HTTPS page sends `Origin: https://<name>`, while changes required `http://` plus the requested host. Pairing could not even sign in. Checked live: the tunnel answered with the Basic challenge through cloudflared; the rest was replayed with cloudflared's headers on a scratch instance (reads and the event stream 200, settings, pin and send message 403; the same requests with an `http://` origin 200).
- Fix: an `allowed_origins` list in Settings (shown while access from other devices is on). Entries are origins only (`http`/`https`, host, optional port; no path, query, user info, wildcard or `null`), normalized to what browsers send (lowercase, default port and trailing slash dropped), de-duplicated, at most 20; invalid entries are refused with a message. Requests that sign in may make changes from a listed origin, also when a proxy rewrites `Host`. This computer, while it skips sign-in, only accepts its own origin, so a listed site cannot drive it from this computer's browser. A refused change from a well-formed origin says which address to add.
- New tests: origin normalization; through a simulated tunnel (loopback, Cloudflare headers, public Host), a change is refused with the hint until the origin is listed, then accepted with the password, still 401 without it, refused from another site, accepted with a rewritten `Host`; refused on this computer even from a listed origin; pairing sign-in through the tunnel; kept across restarts, replaced as a whole, cleared by an empty list, more than 20 refused. Vitest: parsing the field, and when a page cannot make changes.
- Real check (scratch instance on `127.0.0.1:17891`, pairing): Playwright served `https://ai.example.com` by forwarding to the instance with Cloudflare's headers, so the page had a real HTTPS origin (secure context). Before listing it, entering the code showed "changes from https://ai.example.com are refused: add it to Allowed origins in Settings on the workbench computer". In Settings on this computer, `HTTPS://AI.Example.com/` was saved as `https://ai.example.com`, and `https://ai.example.com/app` was refused. Then the tunnel page signed in with the code and a change returned 200; its Settings showed no blocked-page notice. Checked at 1280px and 390px.

## File previews on other devices and through tunnels

- Problem: opening a file through the tunnel (or from any other device) failed. The preview frame loads `http://p-<id>.agent.localhost:PORT`, which only resolves on the workbench computer; there, Firefox reached the server and got "invalid origin" from the preview handshake (it only accepts `http://agent.localhost:PORT`), and current Chrome blocked the frame outright (Local Network Access: a public page loading a local address).
- Fix: away from the canonical address, file previews open at `/__files/<grant>/<path>` on the workbench's own address, sandboxed by `Content-Security-Policy: sandbox` into an opaque origin (real PDFs excepted, for the browser viewer), with `no-store`, `no-referrer` and `Access-Control-Allow-Origin: *`. Every request there is signed in by a file grant from the auth system (`files.go`), because a sandboxed page's module scripts and fetches never carry the session cookie or the password: grants are issued only to signed-in pages, per open (never in the preview list), and checked against their sign-in on every request (this computer's grants only here; pairing grants with their session; password grants until the rules change via `signinGen`; at most 12 hours; gone with the preview or a restart). Dev-server previews show where they open. The page keeps preview origins at `agent.localhost` and adds an "open in new tab" button for file previews.
- New Go tests: through another device under the password, the page and its own files load with the grant alone; sandbox and cache headers; PDF unsandboxed and a fake PDF sandboxed; escaped file names; `..`, absolute paths, symlinks out of the directory, guessed and short grants refused; POST refused; no grants in the list; grants end with a password change, access off, expiry and closing the preview; anonymous devices get no grant; this computer's grant fails on another device; a pairing grant ends with its session; after "sign in on this computer too" this computer's old grants end; service previews have no file URL. Vitest: which mode a page uses, the canonical address, the frame sandbox.
- Real checks (scratch instance): through a simulated HTTPS tunnel in password mode (app requests signed in, no password on any `/__files` request), an HTML preview with an ES module and `fetch()` showed "module 42 · own fetch 200 · origin null · cookie blocked · parent page blocked"; the frame had no `allow-same-origin` and `no-referrer`, and a new-tab button. In real Chromium on this computer at `http://localhost:17891` (file mode, where the API needs no sign-in) the same page reported the workbench API blocked by CORS; at `http://agent.localhost:17891` the preview origin was used as before.

## Questions from Claude and Codex

- Claude (real session, Claude Code 2.1.322): asked for AskUserQuestion with one single-choice and one multiple-choice question. The card showed both headers, the option descriptions and an "Other" field; choosing Green, Dark mode and Search and typing "Breadcrumbs" returned `updatedInput.answers`, and Claude replied "Color: Green; Extras: Dark mode, Search, Breadcrumbs".
- Codex 0.167.1 no longer used the `item/tool/requestUserInput` server request (still supported) when asked to: the model called `request_user_input_async`, which posts an `agentMessage` with `delivery: "async"` and `questions: [{title, options?}]` and then waits with `clock.sleep`; without an answer the turn ended after four one-minute sleeps, the questions shown only as text. From the Codex source (`core/src/tools/handlers/request_user_input_async.rs`, `context-fragments/src/answered_question.rs`, `tui/src/async_question_reply.rs`, `tui/src/bottom_pane/async_questions`): the answer is an ordinary user message, steered into the running turn (the sleep ends when input arrives) or sent as a new one, whose text is `<send_user_message_question_reply>` + JSON `[{"answer","question","questionItemId"}]` + the closing tag, with ids `["request_user_input_async",<item id>,<index>]`; such a message marks those questions answered (also from another client), any other message skips them, and the TUI stops offering answers when the turn ends.
- Implementation (`web/src/transcript/questions.ts`, `AskCard.tsx`): async questions render as a card (first option preselected, a typed answer per question), Send answers goes through the composer's path (steer while the turn runs), reply messages display as question and answer, and each card is open, answered, skipped or "Not answered" from the messages and the turn end after it. Read-only sessions show where to answer instead. (Later changed so unanswered questions stay answerable; see below.)
- Tests: question parsing and bounds, the reply envelope (exact text Codex parses, 512-byte titles), envelope parsing (with the IDE context prefix, rejecting partial or malformed ones), answered/skipped/ended states, and the Codex adapter on the recorded item.
- Real check (Codex 0.167.1, GPT-6.1-Sol, scratch instance): asked to use `request_user_input_async`, Codex posted two questions; the card preselected Red; choosing Blue and typing "Buy now" sent the envelope into the running turn (recorded as a steered user message with the exact ids, one turn in total), the card settled as Answered in about 100 ms, Codex replied "Blue / Buy now", and after a reload the card was rebuilt from history as Answered. The earlier unanswered session shows "Not answered". Checked light and dark.

## Answering questions later (Claude and Codex)

- Models often end the turn right after asking (Codex: "Choose your preferred language in the interactive prompt"), and the Codex TUI drops questions when a turn ends (`take_question_drafts` on turn completion). The workbench keeps any question that ended unanswered (declined, interrupted, the turn ended, another message sent instead) as a "Not answered" card with an Answer button, for both agents.
- One question model (`AskQuestion`: title, header, options with descriptions, multiple choice) and one card serve both: Codex's async questions from its reply; Claude's AskUserQuestion once its approval card is gone (tool `ok` → answered, with the answers read from Claude's result `The user answered: "Q"="A", …`; `declined`/`failed`/`interrupted`, or still `running` when the turn ends → not answered). Late answers go out as the next message (steered if a turn runs): Codex's reply envelope, or for Claude `Answers to your questions:` followed by `> question` / answer pairs, which the workbench recognizes in history (matched to the latest unanswered question with those titles) and shows as question and answer.
- Tests: Claude's input and recorded result, the late-answer format both ways, open → answered, unanswered after the turn or another message and answered later, pending → unanswered at the turn end, declined then answered later, matching the latest question.
- Real checks (scratch instance): Codex — in the session whose question had timed out, Answer → Green and "Order now" → Send; the card turned Answered and Codex replied "Green / Order now". Claude — asked with AskUserQuestion, declined on the approval card; the card showed Not answered with Answer; choosing Large sent the late answer, Claude replied "Large", the reply row showed question and answer, and after a reload the card was Answered.

## Engines stopped with the workbench showed "Error"

- Cause (event cache of a real Codex session): replacing the installed service at 11:00:36 stopped the session's loaded engine; its status went `idle → stopping → error` 6 ms later and stayed "Error" until the next message restarted the engine. Engine units are `BindsTo`/`After` the workbench's unit, so when the workbench stops, systemd stops them in the same transaction, and the workbench's own `systemctl --user stop` for the unit failed; `Stop` turned any stop failure into "error".
- Fix: `Manager.Shutdown` marks the workbench as closing and stops only sessions with an engine or previews; stopped that way, a session is "sleeping" (it resumes on its next message) and stop failures are not errors. `stopUnit` counts a failed stop as done when the unit is no longer active (`systemctl is-active` reports inactive, failed or unknown), waiting up to 3 s while it is still deactivating.
- New Go tests: a failed stop outside a shutdown is still an error; during `Shutdown` the loaded session ends up sleeping with its engine detached, and an unloaded session is left alone; `stopUnit` accepts stop failures for inactive, failed and unknown units.
- Claude has the same exposure, plus one more path. In the event cache no Claude engine was loaded during today's restarts (seven loaded Claude engines stopped outside a restart, all cleanly), but the code is shared, and a probe showed how each engine ends when systemd stops its unit (as it does first when the workbench's unit stops; `systemd-run --user --pipe --wait --collect`, stdin open, no model call): Claude Code exits with code 143 (`Main processes terminated with: code=exited, status=143`) and `systemd-run` returns 143; Codex exits 0. So whenever the workbench noticed the exit before its own SIGTERM, every loaded Claude engine became "error" with an "exit status 143" row, while Codex did not.
- Fix (exit path): `exited` treats SIGTERM/SIGINT deaths, exits 143/130 and exits during shutdown as stops (sleeping, no error row); any other non-zero exit is still an error. A stopped engine also releases its pending requests (`approval_resolved` per request, from both `exited` and `Stop`), and the page settles running tools when the session becomes sleeping, stopped or error, so a Claude AskUserQuestion cut off by a restart shows "Not answered" with Answer right away instead of a stale approval card and a spinner.
- Tests: `stoppedOnRequest` against real exits (`exit 143`, `exit 130`, `kill -TERM`, `kill -INT` are stops; `exit 1`, `exit 2`, `kill -KILL`, `kill -USR1` are not; the test avoids SEGV and ABRT, which leave a core dump); `exited` for a clean exit, Claude's 143, a terminated client, a crash (error with its row) and a crash during shutdown (sleeping), each releasing a pending request; a waiting AskUserQuestion settled to interrupted becomes an answerable question.
- Afterwards (journal of the installed service): every engine started that day had a matching stop, done within 1 s (Codex at once, Claude after about 1 s with 143), with no SIGKILL, stop timeout or process left after its unit stopped, and no `agent-workbench-*` unit or cgroup left once the engines slept. Each Claude stop was still logged as `Failed with result 'exit-code'`, so engine and preview units now set `SuccessExitStatus=143`. Probe with a transient unit that exits 143 on SIGTERM: without the property the journal shows `Failed with result 'exit-code'` and `systemd-run` returns 143; with it, only `Stopped …` and `systemd-run` returns 0.

## Codex warned "Full-history hydration is deprecated" on every wake

- Cause: Codex 0.167 stores new threads as paginated (`historyMode: "paginated"`), and `thread/resume` or `thread/fork` without `excludeTurns: true` on such a thread sends a `deprecationNotice` (`thread_processor.rs`, `PAGINATED_FULL_HISTORY_DEPRECATION_SUMMARY`) and returns every turn. The workbench resumes the thread each time a sleeping engine wakes, so the notice came back after each wake; the event cache of the reported session has one per resume (none for its first engine, which started the thread). The workbench uses only the thread's settings from the resume result and only the new id from a fork; history is read with `thread/turns/list`.
- Fix: `thread/resume` and `thread/fork` send `excludeTurns: true` (a stable field; older app-servers ignore unknown fields).
- Tests: the resume request carries `threadId` and `excludeTurns`; `/fork` sends `excludeTurns`.
- Real check (Codex 0.167.1, a paginated demo thread, a separate `codex app-server`, no turn): without `excludeTurns` one notice and one turn returned; with it, no notice, no turns, and the same model, effort, service tier, sandbox and mode.

## Choices after a plan (Claude and Codex)

- Codex: a plan-mode turn that ends with a proposed plan (`ThreadItem::Plan`) showed only the plan; Codex's own client then asks "Implement this plan?" (`tui/src/chatwidget/plan_implementation.rs`, shown on turn completion in plan mode when the turn produced a plan and nothing is queued). The workbench now shows the same three choices under the last plan while its turn completed and no message followed: implement here (`/default Implement the plan.`), clear context and implement (a new session in the same folder with the session's settings in Default mode and Codex's fresh-context prefix plus the plan as its first message), or stay in Plan mode. Read-only sessions show no card.
- Claude: ExitPlanMode reached the page as an approval card, but approving it left the session's settings in plan mode, so the next turn's `set_permission_mode` put Claude back into plan mode (its record showed `plan_mode_reentry`, and asked, Claude answered "PLAN"). The card now offers Claude Code's own choices (from Claude Code 2.1.322: "Yes, auto-accept edits", "Yes, manually approve edits", "No, keep planning"); a Yes answers with `updatedPermissions: [{type: "setMode", destination: "session", mode}]` (`acceptEdits` or `default`), as Claude Code does, and sets the session to Default mode with that permission setting.
- Tests: `pendingPlan` (completed turn, later plans, a message since, streaming, interrupted, step lists, empty plans), the Codex adapter producing a pending plan once the turn completes, the fresh-context message; for Claude, each choice's reply and settings, a denied plan staying in plan mode, and an unknown mode refused.
- Real checks (scratch instance, demo project): Codex planned a one-file change; the card showed the three choices; "clear context and implement" opened a new session in Default mode that created the file; "implement this plan" sent "Implement the plan.", switched the mode pill to Default and created the file. Claude: the plan card showed the three choices; "Yes, auto-accept edits" made the edit without an edit approval, the settings became Default with auto-accept edits (nothing pending), and the next message went out in `acceptEdits` mode (Claude answered "NORMAL").

## `/goal` for Codex and Claude, and Markdown lists as the CLIs show them

- Codex (0.167.1): only set, show and clear were mapped, and `/goal pause` set the goal to the text "pause". After `thread/goal/set` the app-server starts the goal's turns itself (a `turn/started` with no `turn/start`, measured on a scratch thread); the workbench only recorded the turn id, so the page showed the session idle, a message went out as `turn/start` instead of steering, and the idle timer could put the engine to sleep between goal turns. `thread/goal/updated` and `thread/goal/cleared` were ignored. Setting an objective on a thread whose goal is complete only renames it: the goal stays complete and nothing runs.
- Claude (2.1.322): `/goal` is a native command (`supportsNonInteractive`) and works in stream-json mode: in a test session `/goal <condition>` set a Stop hook, the model replied, the check found the condition met and the goal ended, all within one `result`. Each unmet check arrives as a user message "Stop hook feedback: [condition]: reason" (after 9 the CLI ends the turn with a warning and the goal stays active). stdout has no goal events (`active_goal` is only sent with `CLAUDE_CODE_REMOTE`), but the JSONL records every step as a `goal_status` attachment: set (`sentinel`), not met (with `reason`), met (with iterations, duration and tokens), failed, cleared (`met` and `sentinel`). The CLI's argument hint for `goal` is empty in stream-json mode.
- Markdown: nested and loose lists showed blank lines between items, around sublists and before the next paragraph. List items keep single newlines as line breaks (`white-space: pre-line`, inherited by nested lists), and the newline text nodes react-markdown leaves between block elements were drawn as empty lines. The message copy button sat over the top-right of the first line.
- Fix: Codex turns that Codex starts run like page turns (running state, timer, steering, interrupt); the goal is read when the engine starts and kept from the notifications; `/goal pause|resume|edit <objective>` map to `thread/goal/set` with `status` or `objective`; a new objective clears the old goal first and is set `active`; reaching complete, stalled or a limit adds a line to the conversation; the idle timer skips Codex sessions whose goal is active. Claude's goal is read incrementally from the JSONL after `/goal` output, each goal check and each result; met and failed add a line. The goal is part of the session telemetry, shown in a goal bar above the composer with the CLIs' own status words and pause, resume, edit and clear. `/goal edit` alone prefills the composer, and a new Codex objective over an unfinished goal asks before replacing it. `/goal` from the page no longer reloads the session list, which could arrive after the goal turn's "running" and show the session idle. Markdown: a rehype step removes newline-only text between block elements (code blocks untouched); the copy button sits in the gutter in place of the bullet.
- New Go race tests: Codex subcommands (pause and resume send `status`, edit sends `objective`, "pause the deploy" is an objective, a replacement clears first and sets `active`, `/goal` shows objective, status, time, tokens and commands), the goal read on start without a notice, the achieved notice, clearing; a turn Codex starts is running, takes a steered message as `turn/steer`, ends idle, and an active goal keeps the engine awake while a paused one does not; the Claude JSONL reader (set, two unmet checks, a half-written line, met with its numbers and notice, cleared, failed, a replaced file); the Claude `goal` hint; duration and token formatting. New Vitest tests: list whitespace (nested, loose, line breaks inside text and between inline elements kept, code blocks unchanged), goal status words, the summary line, and when `/goal` prefills or asks.
- Real checks (isolated dev instance, test sessions in a scratch folder, Codex at low effort, Claude Haiku): Codex `/goal` showed *Pursuing goal* with Pause, Edit and Clear while Codex ran the turn it started (status line "Waiting for the model… / Responding…", header Running), then "Goal achieved · 3s · 1.5k tokens" in the conversation and in the bar; a completed goal was replaced without asking and its tokens started from zero; Pause gave *Goal paused* with Resume, Edit prefilled `/goal edit <objective>`, the edit kept the goal paused, a new objective asked "Replace the current goal …?" naming the edited objective, Keep current put the text back, Resume ran the goal to completion, Clear removed the bar. Claude `/goal` showed *Goal active* and then "Goal met · 1 check · 3s · 268 tokens"; Close hid the bar. Stop & clear during a goal turn interrupted it and cleared the goal. With a condition Claude could not satisfy, the bar counted the unmet check live (*Goal active · 1 check*, the reason under Last check), and after the second check the CLI ended the goal as impossible: *Goal can't be met* with its reason. The bar follows the session telemetry, so it can trail the server by up to about a second. A reply with nested lists showed no newline-only text in its lists and matched the terminal's spacing; the copy button appeared in the gutter. Light and dark; no horizontal scroll at 390px.

## Automatic approvals by default, and sessions that need you

- Basis (Codex 0.167.1, Claude Code 2.1.322, scratch thread and sessions): `thread/start` and `turn/start` accept `approvalsReviewer: "user" | "auto_review"`, the thread response echoes it, and a network command in the workspace sandbox went through `item/autoApprovalReview/started` / `completed` (status, risk level, authorization, rationale, the action) plus a `guardianWarning` text saying the same; the requirements endpoint limits approval policies, not reviewers. Claude accepted `set_permission_mode auto` with Haiku, Sonnet and the default model, then reported it in `system/status` (`permissionMode`); the CLI's own messages name when auto mode is unavailable (plan, model, fast mode, settings), and its plan approval offers "Yes, and use auto mode" when the mode before planning was auto. Before: only synchronous approvals set the `waiting` status (a plain hand icon); Codex async questions and "Implement this plan?" were visible only in the open session, with no title or notification.
- Change: built-in defaults for new sessions (Claude `auto`, Codex `auto-review`) under the saved ones, also returned by `GET /api/agents/{agent}/defaults` so the new-session pills preselect them; the Codex `auto-review` choice (workspace profile plus `approvalsReviewer: auto_review`, other choices send `user`), read back from thread and rollout settings; fallbacks to asking with a line in the conversation (Claude refuses `auto`; Claude leaves auto mode on its own; Codex refuses the reviewer, where the turn is sent again once); auto-review decisions as conversation lines (the duplicate `guardianWarning` text dropped); "Yes, and use auto mode" for Claude plans; `attention` on sessions (pending approvals and questions, Codex async questions until the next message, steer or interrupt, Codex plan-mode turns that ended with a plan until a message or the plan card's choice); the bell badge, highlighted rows, Active first and its count, tab title, a dot on the sessions button, and desktop notifications with a per-browser switch. Pending approvals restored for a page that opened later keep all their fields (the plan card's auto-mode choice was lost before).
- New Go race tests: the Codex choice sends and reads back the reviewer, other choices send `user`, no choice sends none, the choice list; defaults (built-in, saved over them field by field, a new Codex thread starting with the reviewer); a refused reviewer resends the turn without it and other errors stay errors; Claude falling back when `auto` is refused, leaving auto mode on its own (its own confirmation changes nothing), a plan returning to auto mode with `planResume`; pending kinds; attention for Claude questions and approvals (an approval outranks a question, a withdrawn request clears it), Codex async questions (kept after the turn, listed, cleared by a message), plans (only after a completed plan-mode turn, cleared by the plan card's choice, not after an interrupt), command approvals; the idle timer untouched. New Vitest tests: title count, which changes notify (not the first list, a new kind does, a cleared one doesn't), notification text, the badge replacing the working state, Active ordering with a sleeping session, auto-review lines (quiet when approved, warning when denied, the duplicate dropped), the reviewed action's name, the Auto-review label.
- Real checks (isolated dev instance, test sessions in a scratch folder, Codex at low effort, Claude Haiku): the new-session pills showed Auto for Claude and Auto-review for Codex (choices Read only, Workspace, Auto-review, Full access); a Claude session wrote a file without asking; a Codex session ran a network command without asking, and with the page open the conversation showed "Auto-review approved: curl … (low risk)" with the rationale. With Codex set back to Workspace, its network request made its row show the bell badge ("Needs your approval"), the Active header "1 needs you", the tab title "(1) Agent Workbench" and a desktop notification "Codex needs your approval" (page in the background, permission granted); approving cleared all of them. A Claude session in auto mode that planned showed the plan badge and "Claude has a plan for you to decide on"; its plan card offered "Yes, and use auto mode" first, and choosing it returned the session to auto mode, where it wrote the file without asking. The badge is legible in light and dark; no horizontal scroll at 390px, where the sidebar overlays the conversation.

## Background work

- Before: the page did not show work running outside the turns. The engine stayed awake ("Engine loaded", a green dot) and Sleep failed with "session has active work or previews". When a background task ended, Claude started a turn by itself and the page showed the session as idle while it worked.
- Basis (Claude Code 2.1.322 in stream-json mode, Codex 0.167.1, test sessions): a `run_in_background` shell produced `background_tasks_changed` (the live set), `task_started` (`is_backgrounded`), a tool result naming the output file, then `task_updated`, `task_notification` (status, summary, output file) and an empty set, after which Claude started a turn without input. The `background_tasks` control request moved a running foreground command to the background ("Command was manually backgrounded by user") once Claude had registered the task, and was silently ignored a moment earlier. Codex lists background terminals only on request (`thread/backgroundTerminals/list`: command, process, CPU, memory) and stops them with `terminate` / `clean`. Claude Code cleaned up a `nohup … &` it started when the command ended; Codex starts helpers of its own after the engine is ready (`codex-code-mode-host`), which must not count as left-behind work.
- Change: background tasks per session from Claude's records and Codex's polled terminals, plus (under systemd) processes in the engine's unit that no longer descend from it and have run 10 s; `background` on sessions and the task list in telemetry; Claude's own turns run as turns; stop one or all, read a Claude task's output, move a foreground Claude command to the background (kept until Claude registers it), sleep that stops background work. The page: a ring with the count in the sidebar, "Idle · N in background" in the header, a tray above the composer with rows, output and Stop / Stop all, ⌃B in the status line and Ctrl+B in the composer, and a confirmation before Sleep. A Codex terminal or another process that ends adds a line; Claude's own record already says when its tasks end.
- New Go race tests: Claude's recorded sequence (task listed, output file read, telemetry and session list count, the end without a duplicate line, Claude's own turn running then idle, ended tasks cleared by the next message); a task that leaves the set without a result; stop and move-to-background requests (sent once registered, at once afterwards); Codex terminals listed, terminated, all cleaned, and ended with a line; other processes (a real `sleep` listed when it does not descend from the engine, not when it does, stopped, sleep refused until forced); Claude's command wrapper reduced to the command. New Vitest tests: the one-line summary, progress and end states, Codex commands without the shell wrapper, what a turn waits on, the sidebar ring next to the running and needs-you states, a failed task's warning line.
- Real checks (isolated dev instance, test sessions in a scratch folder, Claude Haiku in auto mode, Codex at low effort): Claude's background loop showed "1 background task" in the tray, the ring in the sidebar and "Idle · 1 in background"; Output showed its lines while it ran; when it ended Claude's own turn showed as running and the row stayed with its result. Stop ended a `sleep 300` task; with two running, the header read "Idle · 2 in background" and Stop all stopped both. During a 40-second foreground command the status line offered ⌃B background, and Ctrl+B in the composer moved it to the tray. Sleep with a task running asked "Stop the background work?", then the session slept with nothing running. Codex left `python3 -m http.server` running: the tray listed it as a terminal; Stop ended it with a line in the conversation, and Codex's own helper process was not counted. Light and dark; no horizontal scroll at 390px. Other processes left behind under systemd are covered by the unit tests only (the dev instance runs engines without systemd, where none are listed).

## Requests and records the page did not handle, and Stop on the goal bar

- Basis: every notification and server request in the Codex 0.167.1 app-server schema and every stream-json record type of Claude Code 2.1.322, compared with what the workbench handled. Requests that left a turn stuck: Codex `item/permissions/requestApproval` and MCP elicitation (Codex `mcpServer/elicitation/request`, Claude's `elicitation` control request) showed the raw request and could only be interrupted; Codex `currentTime/read` would have shown as an unknown approval. Records dropped: Claude `api_retry`, `permission_denied`, `permission_check_status`, `informational`, `notification`, model fallbacks, hook events (only sent with `--include-hook-events`), `instruction_size_warning`, `session_title_changed`; Codex `hook/started|completed`, `item/autoApprovalReview/started`, `item/mcpToolCall/progress`, `turn/diff/updated`, `thread/settings/updated`, `thread/name/updated`. Clients-only or unused ones (realtime, file watching, fuzzy search, client-spawned processes, projects and sections, sign-in flows, Windows sandbox setup) were left out.
- Change: cards for permission requests (this turn, the session, or no; cancel also stops the turn) and MCP forms (fields from the flat MCP schema: choices, multiple choice, text with formats, numbers, checkboxes; URL mode with a link; device verification declined); `currentTime/read` answered; the status line's `detail`; conversation lines for the records above (tool and Stop hooks quiet, as their results already show; an auto-mode block marks the tool's row); the turn's Changes row; MCP progress on the tool row; settings and titles followed. The goal bar's Clear became **Stop**: Codex's goal is cleared and then the running turn interrupted, so no next turn starts for it; Claude's turn is interrupted and the goal cleared after.
- New Go race tests: permission answers (turn, session, deny, cancel interrupting), MCP elicitation for both agents (accept with content, decline) and its attention, `currentTime/read` answered without a card, details (API retry with and without status, cleared by the next stream record, hooks, auto-mode check, cleared at the end; Codex auto-review and hooks), settings and names from both CLIs. New Vitest tests: elicitation parsing (Codex and Claude, order, URL, unsupported), content types and required fields, the form's markup, permission lines, Claude records (auto-mode block on the tool, warnings without duplicates, model switch, failed hooks except tool hooks, instruction size), Codex changes row (moves after the latest change), MCP progress and blocked hooks.
- Real checks (isolated dev instance, scratch folder, Claude Haiku in auto mode, Codex at low effort): a test MCP server whose tool asks for an environment and a confirmation: the card showed the form, the session was marked as needing input, and the server received `{"confirm": true, "env": "production"}`; Decline returned `action=decline`; while the card waited the status line said "Awaiting approval… respond below". A failing UserPromptSubmit hook added "The UserPromptSubmit hook failed with exit code 1: …"; a PreToolUse hook's refusal stayed on the tool's row. Auto mode's check of the MCP tool sent `permission_check_status`. Codex creating two files ended with "Changes (notes/a.txt, notes/b.txt) +2 −0". With a Codex goal pursuing, Stop interrupted the turn, cleared the goal and removed the bar, and no new turn started. An auto-mode block, API retries, model switches, Codex permission requests and `currentTime/read` are covered by tests only (they could not be caused safely or on demand).

## Suggested next message after a Claude turn

- Before: Claude Code's terminal shows, after a turn, what you would likely type next in grey in its prompt (Tab takes it); the page showed nothing.
- Basis (Claude Code 2.1.322): the CLI makes the suggestion with one more single-turn request on the cached conversation, tools off, and skips it early in a conversation, after an API error, while a request or MCP form waits, in plan mode, when rate limited or on extra usage, when the cache is cold, and when the model has nothing obvious. With `--prompt-suggestions` (print mode, stream-json only) it writes `{"type":"prompt_suggestion","suggestion":…}` a few seconds after the turn's `result`, with no other records in between; `set_prompt_suggestions_paused` stops and restarts it. In its terminal, Tab fills the suggestion in and Enter sends what is typed; Enter on the empty prompt does not send it. Codex 0.167.1 has no suggestions (`thread/prediction/request` answers "not implemented yet").
- Change: Claude engines start with `--prompt-suggestions` (and `--include-hook-events`) only when `claude --help` lists them; the latest suggestion is kept between turns and sent in telemetry, not stored, and dropped when a turn or a request begins, when the user acts and when the engine stops. The composer shows it as the empty prompt's placeholder with a **Tab** key cap (Tab, or a click or tap, fills it in), and the hint line names Tab. "Suggest next prompt" in the "⋯" menu turns it off for all sessions (`/api/preferences`), pausing running Claude engines and new ones as they start.
- New Go race tests: a suggestion after the turn reaches telemetry and not the transcript, is hidden while a request waits, is stale during the next turn, two lines are dropped, the user acting and the engine ending clear it; turning off pauses the running engine and one that starts later, ignores a suggestion the CLI makes anyway, and turning on resumes; only the flags the CLI's help lists are passed. New Vitest tests: shown only in an empty prompt between turns in a writable session.
- Real checks (isolated dev instance, scratch folder, Claude Haiku): after a turn that saved a script without running it, telemetry carried "run it with python hello.py Alice" about 3 s after the turn ended. In the page the empty prompt showed it with the Tab key cap and "tab use suggestion" in the hint; Tab filled it in with the cursor at the end; clearing the prompt brought it back; Tab with text typed moved focus as usual; on a 390px touch screen tapping the key cap filled it in. Light and dark. Turning "Suggest next prompt" off removed it at once and the next turn ended without one; turning it on again resumed. Codex is unchanged (Go tests).

## Subagents: the same live and later, their requests, and links

- Before:
  - A Claude subagent's tool calls showed under its Agent row while the turn ran, and were gone after a reload: Claude writes them to the subagent's own transcript, not the session's.
  - Permission requests from subagents did not say who asked.
  - Nothing linked an Agent row to the subagent's session in the sidebar.
  - Codex sends a subagent thread's records on the parent's connection. The page treated them as the parent's, with four effects: the child's turn start replaced the parent's turn id (Interrupt then targeted the child); the child's turn end showed the parent as idle mid-turn and could send queued messages; the child's messages streamed into the parent's conversation; its token use counted as the parent's.
- Basis (Claude Code 2.1.322 at Haiku, Codex 0.167.1 at low effort, test sessions in scratch folders):
  - Claude: the agent id is the same in `task_started` (`task_id`), the Agent result (`agentId`) and the subagent's permission requests (`agent_id`). The meta file naming the Agent call appears right after `task_started`. In print mode subagents run in the background by default.
  - Codex: `multi_agent` is on by default. A spawned subagent appears in the parent as `subAgentActivity` (thread, path such as `/root/inspect_files`). Its whole thread arrives on the parent's connection with its own `threadId`: `turn/started`, `item/*`, message deltas, token use, `turn/completed`, and its approval requests. `collabAgentToolCall` appears only for waiting, with no receivers. The thread's metadata records `agent_path` and a nickname, but no title.
- Change:
  - Server: history pages add each subagent's latest 200 tool calls under its Agent call, reduced to what a line shows. Codex subagent records never touch the parent's turn, status or usage; their tool items become lines under the subagent's row, and history adds them from the child thread. Requests name their subagent. Records of a Claude subagent no longer start a turn. Untitled Codex subagent threads are named by their path.
  - Page: at most 200 lines per subagent row, reduced in the same way. A Transcript link appears on the row and on request cards once the subagent's session is listed. An "Open parent" banner shows on subagent sessions. Codex's wait calls show as "Subagents(wait)".
- New Go race tests:
  - History nesting in order, with only tool calls; bounded inputs and results; the Agent result or only the meta file naming the subagent; 250 calls cut to the latest 200 without results that lack their call; the subagent's own transcript unchanged.
  - Memory: a 1,000-call subagent of 8 KB results stays within the page budget, and 10 reads leave the heap within 4 MB. A benchmark shows the same allocations per read for 250 and 2,500 calls (about 3.9 MB). Marks across reader chunks; the head of a result decoded without reading the rest.
  - Requests from Claude subagents named from the running task (and after a reload); the session's own not.
  - A Codex subagent thread's turn, message, token use and end leaving the parent's turn running, its tool item bounded, its approval named, answered and resolved.
  - Codex history from the child's turns: 200 lines, its messages and activities left out, paging stopped once enough.
  - Untitled subagent threads named by path or nickname.
- New Vitest tests:
  - History nesting and reduced lines; the agent id learned live from the task and from the result.
  - 250 live lines in batches kept to the latest 200 with 50 counted.
  - A Codex subagent as one row with its lines and the left-out count, made even when a line comes first.
  - The row's Transcript link only once listed, with the folded and left-out count; the request card's "From subagent" line and link.
- Real checks (isolated dev instances, scratch folders):
  - Claude in Ask mode. The Agent row had its three Bash lines and a Transcript link while running. Each of the subagent's three requests read "From subagent · Run ls, cat, wc in cwd" with a link. After a reload the lines were still there. Transcript opened the subagent's session with "Subagent of …", and Open parent came back.
  - Codex at Workspace. While the subagent ran, the parent stayed running and none of the subagent's text reached it. The Agent(inspect_directory) row showed the subagent's commands. Its network request reached the parent's page as "From subagent · inspect_directory". After a reload the same five commands showed under the row (once the child thread's own activity records were left out). Transcript and Open parent worked; the child thread is titled inspect_directory.
  - Memory, with a scratch Claude home (`CLAUDE_CONFIG_DIR`) holding three subagents of 1,500 calls with 16 KB results (about 100 MB):
    - Browser heap after GC: 6.5 MB on a small session, and 8.5–8.7 MB with the large session open and every row unfolded (584 lines kept: 200, 200 and 184, the last at the page budget). Back on the small session it was 7.7–7.8 MB, flat over three rounds, with no further requests for the session left.
    - The server's RSS went from 21 to 23–24 MB over 40 loads of that history (0.2 s each) and stayed there.
    - Codex: the session's heap was flat within 0.1 MB a round on a live session list, and the server's RSS stayed at 36 MB over 10 history loads.
  - Light, dark and 390 px.
  - Test sessions, transcripts and threads deleted afterwards.

## Settings in tabs: General, Access & security, About

- Before:
  - Settings was one form: access from other devices, the code or password, allowed origins, and the local data size.
  - The versions of the workbench and the CLIs, the run mode and the data directory were only in `agent-workbench doctor`.
  - Nothing showed how the page itself was connected, or which devices were signed in.
- Change:
  - Three tabs (a tablist with arrow keys; the last one used opens next):
    - **General:** the ⋯ menu's appearance, notification and suggestion controls.
    - **Access & security:** a card on this connection (this computer or another device and how it signed in, HTTPS or plain HTTP across the network, whether this address may make changes, the access saved); the form as before, saved with its button; signed-in devices with **Sign out other devices**.
    - **About:** the workbench, each CLI, data, an update check and diagnostics.
  - Unsaved access changes are marked on the tab, kept across tabs, and confirmed before closing. The dialog keeps one size on every tab.
  - Server:
    - `GET /api/about`: each CLI's `--version` run once per binary (path, size, modification time) and kept, one entry per agent.
    - `GET /api/updates`: GitHub's latest release, asked only on request with a plain user agent and kept 10 minutes. The page's own content security policy stays `connect-src 'self'`.
    - `signedIn` in the settings, and `POST /api/settings/signout-others`.
- New Go race tests:
  - About lists the workbench, a CLI found (version, path, the optional Claude flags it has and lacks) and one not found. The version is asked once, and again after the binary changes.
  - Signing out other devices: three devices signed in with the code; from one, the other two end and it stays; signed-out devices are refused; from this computer every device ends; refused while access is off.
  - The update check sends no cookies or details and asks GitHub once for two requests.
- New Vitest tests: uptimes; release comparison (development builds never prompt); the connection lines for this computer, another device over plain HTTP or HTTPS, and a refused origin; the diagnostics text; the tablist's roles and the unsaved mark; a missing CLI and a lacking feature.
- Real checks (isolated dev instance over a scratch Claude and Codex home, so no real session was ever listed; a second browser opening it by the LAN address as "another device"):
  - Arrow keys moved between tabs. Choosing the pairing code marked the tab and survived a visit to About; undoing it removed the mark and disabled Save; Esc asked before discarding.
  - After saving, the other device signed in with the code. Its card read "Another device, signed in with the pairing code" and warned about plain HTTP. This computer's card showed "pairing code · 1 signed in". **Sign out other devices** (confirmed) answered "Signed out 1 device", and the other device was asked for the code again. Access went back to Off.
  - About showed `2.1.322 (Claude Code)` and `codex-cli 0.167.1`, as the CLIs print them, with both optional Claude features. Check for updates answered "You have the latest release." Copy diagnostics put the summary on the clipboard.
  - Light, dark and 390 px: no horizontal scroll, and the dialog the same size on every tab.

## Pixel logo, status animations and agent icons

- Before: the sidebar showed the word "workbench." as text, running sessions a generic spinner, sessions open in another client a generic monitor, and the agents line-drawn marks; the tab had no icon, and the sign-in page a generic one.
- Change:
  - **Drawing:** everything is pixel art on whole-pixel grids (`components/pixel.tsx`: grids of characters drawn as rectangles, runs merged across and down, crisp edges, sizes in whole multiples) in the theme's own colors.
  - **Logo:** two agents (a coral spark and a slate prompt tile) on a bench, with "workbench." in a 7-pixel lowercase font. The agents hop and the cursor blinks under the pointer. The same mark is the tab icon (`favicon.svg`, light and dark) and the sign-in page's.
  - **Status icons:** running is a block chasing round a ring (also on a running tool's row, at 8 px), connecting is three blocks in turn, and another client is a pixel monitor with a blinking cursor, or text typing across it while a turn runs there. The other states keep their icons.
  - **Agent icons:** the agents are 16×16 pixel marks, drawn at 16 and 48 px.
  - **Motion:** animations are CSS steps, with no timers; with reduced motion they hold a meaningful frame.
  - **Server:** `.svg` files are served as `image/svg+xml`. They were `text/plain`, which, with `nosniff`, kept the tab icon from showing.
- New tests:
  - Vitest: rectangles merged across and down, unknown characters left out; every grid whole and the agent marks symmetric (the tile's outline); names kept (or hidden when decorative); each state's animation and label; the logo's name and size.
  - Go: the tab icon's type.
- Real checks (dev instance, screenshots at 4× device pixels):
  - The logo in the Default theme light and dark, Gruvbox dark and Catppuccin light; its hop frames under the pointer.
  - The agent icons in the sidebar and on the new-session page.
  - The monitor's typing frames for a session running in another client.
  - The chase frames, in the sidebar and on the tool row, while a test Claude session (Haiku) ran `sleep 10`.
  - Reduced motion: two screenshots 450 ms apart were identical, with no animation running.
  - The tab icon is served as `image/svg+xml`.
  - The test session was deleted afterwards.

## Subagents under their parent in the sidebar, and Claude's icon

- Before:
  - Active and Pinned listed sessions flat. A Codex session's spawned threads (each with `parentId` from its `thread_spawn`) showed as rows of their own next to the parent, and the count included them.
  - The subagent threads of a session this workbench ran were shown as "running in another client", because the writer lock held by our own app-server looked like another client's.
  - Claude's pixel starburst, striped in coral, read as a flag.
- Change:
  - **Active:** built from families. A parent is listed when it or a subagent is at work or needs the user, with those subagents under it (folded, "N sub"). Families are ranked by their most urgent member and their latest activity. A subagent whose parent is not listed stands alone, and a search that finds a subagent shows it under its parent.
  - **Pinned:** a pinned parent keeps its subsessions.
  - **Status of our own subagents:** the engine tracks its subagents' turns (Codex `turn/started` / `turn/completed` on the child thread) and its Claude agent tasks. The session list shows those subagents as running or idle, read only, unless one runs an engine of its own. Viewing a subagent's page does not count as that. Every subagent page reads "Subagent transcript · read only".
  - **Claude's icon:** Claude is now the figure from Claude Code's welcome screen (` ▐▛███▜▌ / ▝▜█████▛▘ /   ▘▘ ▝▝ `), its quarter blocks laid out as pixels with rows doubled. The logo's agent is a 9×5 version, so the mark is 15 wide and the lockup 132 px; the tab icon follows.
- New tests:
  - Go race: a subagent thread whose lock the engine holds shows as another client until the engine sees its turn, then running, then idle, read only; viewing its page changes nothing; after the engine exits the lock decides again. A Claude subagent is running while its agent task runs and sleeping after.
  - Vitest: families in Active (only working subagents under a parent, a parent asleep while its subagent works, an orphan alone, search, a subagent that needs you counting for its family), pinned parents keeping subsessions, the figure's left-right symmetry, and the new mark sizes.
- Real checks (dev instance, test sessions in scratch folders, deleted afterwards):
  - A Codex session spawned two subagents running `sleep`. While they ran, both were "running", read only, and listed under the parent. Their page showed the read-only placeholder and "Subagent of …". After they finished, the parent stayed in Active without them.
  - A real session running in another client showed its three subagent threads folded under it as "3 sub".
  - A Claude background subagent showed as running under its parent ("1 sub") and was sleeping after.
  - Screenshots at 4× device pixels of the figure (16 px), the logo and the rows.

## Darcula theme

- **Basis:** JetBrains' own schemes from the IntelliJ Platform sources:
  - the Darcula editor scheme (`DefaultColorSchemesManager.xml`) and IntelliJ Light (`themes/Light.xml`, on top of Default);
  - their console colors;
  - the Markdown plugin's Darcula and Default schemes;
  - the Darcula and IntelliJ UI themes (`darcula.theme.json`, `intellijlaf.theme.json`).
- **Change:** a Darcula theme, with Darcula in dark mode and IntelliJ Light in light mode.
  - Surfaces: the editor (`#2b2b2b` / `#ffffff`) behind the conversation, tool windows (`#3c3f41` / `#f2f2f2`) for the sidebar and popovers, and the gutter or Markdown code background for cards and tool output.
  - Code: keywords, strings, numbers, functions, fields and comments in the schemes' colors. Inline code takes the string color.
  - Headings: function, keyword and field colors. Links take the UI link blue.
  - Tool output: the console's ANSI colors.
  - The theme lists JetBrains Mono first for code and tool output, where it is installed.
- **Deviations from the schemes, for the readability floors the other themes meet:**
  - Darcula's grey secondary text `#808080` / `#8c8c8c` is raised to `#ababab`, and its dark grey `#595959` (bright black) to `#737373`.
  - The default button takes white text: Darcula's `#bbbbbb` reaches 3.9:1 on `#365880`.
  - In IntelliJ Light, the console's bright yellow `#ecc32c` is replaced by its yellow `#b28c00`.
- **Tests:** the theme suite, with a light and a dark block, every token, and contrast floors for text, conversation, syntax and terminal colors, also covers Darcula.
- **Real checks:** a session's tool output, a reply with a heading, inline code, a link and a TypeScript block, and the theme menu, in dark and light. The test session was deleted.

## Agent and status icons at one size

- Before: the status icons were 8×8 grids drawn at 2 CSS pixels each, so their pixels were twice as coarse as the agent icons' (16×16 at 1 each). The monitor was 16×14 and the chase filled its whole 16×16 square, so both looked bigger and heavier than Claude's figure (16×10) and the Codex tile (14×14).
- Change (`components/pixel.tsx`, `AgentIcon.tsx`):
  - **One spec** for the agent icons and the pixel status icons: a 16×16 grid at one CSS pixel each; ink within the middle 14×14, 14 wide and centered vertically; strokes and blocks 2 pixels thick.
  - **Monitor:** 14×10, the same box as Claude's figure, with a 2-pixel frame. The cursor (2×2) and the typing line (8×2, in steps of 2) keep their sizes.
  - **Running:** 14×14, eight 4×4 dots with their corners cut and 1-pixel gaps. A tool's row in the transcript keeps the 8×8 ring, so its pixels stay whole.
  - **Connecting:** three of the same dots, 14×4, centered.
  - **Claude's figure:** the arms are one pixel shorter on each side, so it is 14 wide. The Codex tile already matched.
  - Each icon is one grid of characters, with its animated parts lettered. Waiting, error, needs-you, idle and background icons are unchanged.
- New tests (Vitest): each sidebar icon is 16×16, with ink 14 wide within the middle 14×14 and centered; Claude's figure and the monitor fill the same box; each of the eight dots has 12 pixels; the transcript's ring stays 8×8.
- Real checks (dev instance with empty Claude and Codex homes; the session list was stubbed in the browser with one session per state):
  - In the sidebar, the agent icons and the running, connecting and monitor icons all measured 14 px wide.
  - At 1× and 2× device pixels, the drawn icons on each row share the same vertical center. For example, Claude's figure and the monitor fill the same rows.
  - Screenshots at 4× device pixels: Default theme light and dark, Darcula dark and light.
  - The busy monitor's typing frames show the line at 2, 4, 6 and 8 px.
  - Reduced motion: two screenshots 450 ms apart were identical.

## Agents settings, more than one workbench, and old Codex records

- **Basis.** Claude Code 2.1.322 and Codex 0.167.1, read from their binaries and `--help`:
  - `CLAUDE_CONFIG_DIR` moves Claude's whole data folder, `.claude.json` included. With it set, the macOS Keychain login is named after a hash of the exact string.
  - `CODEX_HOME` moves Codex's, and must exist. `CODEX_SQLITE_HOME` or `sqlite_home` moves its databases.
  - Logins without a terminal were tried in throwaway homes and cancelled before completing. `codex login --device-auth` prints a link and a one-time code. `claude auth login` prints its sign-in link and reads the code from a pipe; a wrong code fails with its own message.
  - Codex compresses a rollout idle for 7 days to `.zst` (3,813 threads here only had one). It keeps the full rollout for paginated threads too. 259 threads from before 2026-07-30 have no rollout at all, and one names a file under another home.
- **Before:**
  - Programs came only from PATH, homes only from the environment at start.
  - A second workbench clashed with the first: service, engine units and sign-in cookie. Its engines could not run as units, and `uninstall --purge` removed the shared program.
  - Old compressed Codex sessions showed no usage, no related projects and no running state. Threads whose records were gone failed with an error.
- **New tests:**
  - **Go:**
    - Where the program and home come from: setting, environment, default. A home variable is set only when one is chosen.
    - An engine runs the chosen program with the chosen home.
    - `doctor` reads the setting without opening the store for writing.
    - Checks refuse a relative path, a missing file, a non-executable, another program's `--version` and a missing folder. A home change is refused (409) while that agent is at work.
    - Signed-in devices may change the settings; signed-out ones may not.
    - Sign-in from the page with fake CLIs: link and code, a pasted code reaching only the CLI's stdin, a wrong code's message, cancel, expiry. No browser, no display.
    - Instances: name rules, `instance.json`, units bound to their own service, a cookie per instance, other login starts seen, the legacy unit recognized.
    - A real second workbench started and stopped with only `--data-dir` and `--listen`.
    - Codex records: compressed, moved and missing found as they are; usage read once from `.zst` and cached; NULL columns in the index kept.
    - The related-project index counts a record compressed after it was indexed only once. A large compressed record waits for a pass with room.
    - A held thread with only a compressed record asks app-server, every 2 s.
    - The record line reader handles long and unfinished lines.
  - **Vitest:** the setup helpers, sign-in wording, four tabs with a dot per unsaved tab, About's program and home sources and instance, the missing-record notice.
- **Real checks** (development instances on your own CLIs; throwaway homes and sessions, deleted afterwards):
  - The Agents tab in light and dark. A pinned Claude Code (`versions/2.1.322`) with an empty home and an empty Codex home were saved through the page:
    - both read "Not signed in" with the terminal command for that home;
    - the sidebar listed no sessions;
    - About named the program and home chosen;
    - a Claude session there ran `versions/2.1.322 -p …` with only `CLAUDE_CONFIG_DIR` set, and showed the CLI's own "Not logged in".
  - Sign-in from the page for both empty homes: Codex showed its device link and code, Claude its sign-in link and the code box. Cancelling ended both CLIs.
  - Back to automatic, all sessions returned. A Codex home change while a Codex turn ran was refused with the reason; the turn finished.
  - A second workbench, `start --data-dir … --listen 127.0.0.1:17998`:
    - it ran as `agent-workbench-17998.service`, and its engine as `agent-workbench-17998-session-….service` bound to it (this found and fixed the instance being named after the engine launcher was chosen);
    - `stop`, `status` and `start` worked from `--data-dir` alone;
    - one browser signed in to both on `agent.localhost` stayed signed in to both, with `workbench_session_17997` and `workbench_session_17998`.
  - Old Codex sessions from `~/.codex`, read-only:
    - usage from compressed records matched Codex's own `tokens_used` exactly (10,428,908; 1,527,296), with model and context window;
    - the largest compressed record (6.45 GB, 9.5 GB decompressed) was read in 12.5 s, with the process at 39 MB at most;
    - the related-project index had counted 99 compressed records (4.5 GB decompressed) within 40 minutes;
    - a thread whose record is gone showed the notice with its first message and token count, with a read-only composer;
    - the thread whose index names another home showed usage, and its history error now says where the record is.
  - Found on the way: the files panel refused every path of a session whose folder is reached through a symbolic link; both sides are now resolved.

## Preview tabs, and nothing that grows forever

- **Before:**
  - The right panel was 360 px wide (900 at most) and laid pages out at that width.
  - Hiding the panel destroyed the frame: pages on preview origins came back blank.
  - Switching sessions cleared the preview, ✕ deleted it on the server, there was no reload, and a service preview had no new-tab button.
  - Every file opened made a preview object in memory, kept until the session ended.
  - An audit found more that grew with uptime or sessions shown:
    - a runtime for every session ever opened (with the last Codex prompt);
    - capability caches per directory;
    - usage scans holding every Claude reply's usage map;
    - follow state per session and per record;
    - related projects of sessions gone;
    - in the store, caches, goal `null`s, rows left by renamed or deleted sessions, and creation records.
- **Change:**
  - **Tabs:** preview tabs per session, the six most recent, kept on the workbench with their targets only. Only the tab shown loads, and nothing loads while the panel is hidden.
  - **Toolbar:** page widths (Fit, Desktop 1280, Tablet 768, Phone 390) scaled to fit, reload, "Updated · Reload" after a turn changes the file, expand over the conversation, full screen, and open in a new tab.
  - **Panel width:** a separate width for previews, half the window at first.
  - **Files:** file previews are store rows reused per file. Previews and tabs expire after 7 days unused.
  - **Retention:** as described in the architecture document's "Store and events".
- **New tests:**
  - **Go:**
    - tabs are kept as targets, annotated with file stamps, limited to six and checked;
    - file previews are rows, found, removed, and expired with their tabs;
    - idle runtimes and stale caches are dropped, and those still needed are kept;
    - a stopped engine lets go of its prompt;
    - reconciling drops the rows of sessions gone for the retention and keeps those listed or loaded; an empty list changes nothing;
    - caches expire, and an older store migrates;
    - goals and renames leave nothing behind;
    - following remembers only the tail.
  - **Vitest:** six most recent with dedupe, closing shows a neighbour, targets stored, titles, scaling, widths.
- **Real checks** (development instance, a test folder of pages and a short Haiku session):
  - **On this computer (`agent.localhost`):**
    - 7 files opened left the 6 newest tabs.
    - Hiding the panel left no frame in the page; showing it loaded the page again.
    - A preview opened at 720 of 1440 px; Desktop 1280 showed the page at 56%.
    - Expand hid the conversation and Esc brought it back.
    - Reload made a new frame, and the new tab opened the file with its grant.
    - After a page reload, and after a restart of the workbench, the same tabs came back with the shown one loaded.
    - The file changed and a turn ended: "Updated · Reload" appeared, and reloading showed the change.
  - **From another address (as through a tunnel):** the same tabs. The file opened from the workbench's own address, sandboxed, with a new-tab button. A dev server tab said it opens only on the workbench computer, with no new-tab button.
  - **A server started from the panel** (`python3 -m http.server`) opened as the newest tab. Closing it asked, and stopped it: the port was free.
  - **Phone width:** the panel with its tabs and toolbar.
  - **A copy of a real store** opened with this build:
    - settings went from 83 to 25 rows (caches moved to `cache`, a `null` goal and orphaned options dropped);
    - session rows went from 97 to 75;
    - the 7 creation records without a date went;
    - 1,404 existing sessions were recorded as seen.

### Afterwards: CI, feedback, and rereading the list

- **CI:** the v0.3.15 build failed its tests on every platform. Starting an engine now looked the CLI up first and refused when it was not on PATH, which the CI machines lack (the tests use a fake launcher). Now a launcher that needs a program reports the missing one itself, as before. Signing in from the page also no longer requires a default home that the CLI has not created yet; a chosen home must still exist. The tests now also pass with no `claude` or `codex` on PATH.
- **Feedback for every preview action.** A slow page served after 2 s was used to watch each one:
  - The reload button spins and a bar runs over the page until the page has loaded. The empty page a frame starts with does not count as loaded.
  - Opening from a reply shows the bar in the panel at once.
  - A file from the list opens its tab at once: 44 ms here.
  - Refreshing the file list spins its button.
  - Starting or connecting a server in the dialog says "Starting…" or "Connecting…".
  - "Start again" and stopping a listed server show that they are working.
- **Rereading the list.** It is now read again only where something changed.
  - **Measured** (same session viewed, real records, allocation profiles 30 s apart): v0.3.15 allocated 355 MB in 30 s, 89% of it rereading every transcript and copying the list for each lookup. Now about 3 MB, mostly sending the list to the page.
  - **New test:** a transcript with the same size and time is not read again, a grown one is, and a deleted one is forgotten. A thread added to Codex's index is listed.

## Downloads away from the workbench computer

- **Why:** on another device or through a tunnel, "Show in Files" opened a file manager window on the workbench computer, where nobody sees it.
- **Change:**
  - `GET /api/auth/status` says whether the page is on this computer (`thisComputer`: a loopback client and name, no proxy headers).
  - There, path links and their buttons still show the item in Files. Elsewhere they download it, and the reveal action is refused on the server.
  - `GET /api/download` sends a file with `http.ServeContent` (ranges, `Content-Disposition: attachment`, `nosniff`). A folder goes as a zip written straight to the response: compressed formats are stored, the rest deflated, and symbolic links and other non-regular entries are left out.
  - The page checks the path with a HEAD first, then lets the browser download it with a link. So the browser streams it to disk, and a missing path is reported on the page instead of as a failed download.
- **New Go tests:**
  - From another device, signed in: a file with a non-ASCII name downloads as an attachment, a range returns 206, and HEAD has no body.
  - A folder becomes a zip with its folders and files. Symbolic links to a file and to a folder outside are absent, a PNG is stored, and text is deflated.
  - `../`, an absolute path outside the directory, a missing path and a device not signed in are refused: 400, 400, 404 and 401.
  - The reveal action from another device returns 400 and names downloading.
  - `thisComputer` is true on this computer, and false from the LAN and through a tunnel.
- **New Vitest tests:**
  - The download address encodes the session, the path and the base.
  - The page checks with HEAD, then clicks one link with `download`.
  - A 404 or a 400 is reported, and no download starts.
  - Path links and buttons read "Show … in Files" on this computer and "Download …" elsewhere.
- **Browser** (scratch instance with a written Claude record; Chromium with tunnel headers and a password, then as this computer):
  - Through the tunnel, the path links read "Download notes.log" and "Download build/out", and the buttons by the chips read "Download report.pdf".
  - `notes.log` downloaded in 50 ms with its content intact.
  - `build/out` downloaded as `out.zip` (3 MB) in 90 ms, with `out/blob.bin` matching byte for byte and the symbolic link left out.
  - A chip's button downloaded `report.pdf`, and the image viewer's **Download** downloaded `shot.png`.
  - After renaming `notes.log` away, clicking it showed "notes.log no longer exists." and started no download.
  - As this computer, the same page still read "Show … in Files", and the viewer showed **Show in Files**.

## The sidebar's connection line

- **Why:** the line at the bottom of the sidebar always read "Connected locally", on other devices and through tunnels too, and also while the workbench was down.
- **Change:**
  - The line says **Connected locally** or **Connected remotely**, from `thisComputer` in `auth/status`. Its hover text says how the page signed in and whether the connection is encrypted.
  - It also follows the live update stream:
    - **Connecting…** before the stream first opens;
    - **Reconnecting…** (amber) after the stream drops, while the browser retries;
    - **Disconnected** (red), with **Retry**, when the server refused the stream.
- **New Vitest tests:** the label and hover text on this computer, through a tunnel with a password, with the pairing code, and with sign-in on this computer. Also the three stream states, and the state after an error.
- **Browser** (scratch instance; Chromium as this computer, then with tunnel headers and a password):
  - **This computer:** "Connected locally".
  - **Through the tunnel:** "Connected remotely", hover "Another device, signed in with a password; plain HTTP across the network".
  - **Workbench stopped:** "Reconnecting…" after 0.1 s. Once it started again, "Connected remotely" after 2.6 s, without a reload.
  - **Stream answered with a 503:** "Disconnected" with **Retry**. Retry reconnected in 0.1 s.

## The sidebar's status column, corners and Alt+Enter

- **Why:**
  - **Background-work ring:** a solid gray ball. Its class name was also a Tailwind utility ("bg-" and the theme's ring color), so the ring was filled with that gray, in the sidebar and in the composer's tray.
  - **Bell badge:** sat at the top of its row. It carried the request kind as a class, and `.question` and `.approval` (the cards' styles) gave it their margins.
  - **Icons:** of three kinds. Three were pixel art; the bell, the hand and the triangle were line icons; the background ring and the loaded dot were drawn in CSS. Sizes were 18, 16, 11 and 7 px. With a count, the ring moved left, out of the column.
  - **Colors:** amber meant both work in progress and "needs you".
  - **Numbers:** written six ways.
  - **Motion:** the bell pulsed for as long as the request was open, and an idle session in another client kept blinking.
  - **Rows:** the row of a session that needed you was tinted.
  - **Corners:** ranged from 4 to 16 px, plus pills.
  - **Alt+Enter:** sent the message.
- **Change:**
  - **Icons:** every status icon is pixel art to the sidebar's 16×16 spec:
    - a bell on a filled amber badge, also for "Awaiting approval", whose hand is gone;
    - a warning sign;
    - a heartbeat for background work, with the count before it;
    - one of the chase's dots for a loaded engine.
  - **Colors:** the text's own for work in progress, amber only for what waits for you, blue for elsewhere and background work, red for an error, green for a loaded engine.
  - **Numbers:** counts, times, "N sub" and the background count share one style.
  - **Header:** "N need you" is amber text without a fill.
  - **Motion:** the bell swings three times when a request arrives, then rests. Only work in progress keeps moving.
  - **Rows:** a session that needs you is no longer tinted.
  - **Corners:** three radii (3, 4 and 6 px).
  - **Alt+Enter:** adds a line, as Shift+Enter does, in the composer, the first message and the approval feedback.
- **New Vitest tests:**
  - The new icons keep to the spec (16×16, ink 14 wide and centered).
  - The badge and the warning sign are symmetric, and the bell stays on its badge as it swings.
  - The loaded dot is 4×4 and centered.
  - No status uses a line icon, and "waiting" is the bell.
  - A background count comes before its pulse, which lights in turn only in the tray.
  - No class in `style.css` is named like a Tailwind color utility.
  - Every corner uses one of the three radii.
  - Alt+Enter adds a line, Shift+Enter is left to the browser, and Enter sends.
- **Browser** (scratch instance with every write blocked; ten sessions given every state, light and dark, with and without reduced motion):
  - Every status icon is 16×16, with its right edge at the same x (273 px) and its center on the title line's (within 0.01 px).
  - No icon has a background; the background count sits before the pulse.
  - The header label has no fill.
  - The bell's animation runs 3 times, and has ended at 2.8 s. With reduced motion it never starts.
  - Alt+Enter and Shift+Enter added lines in a real session's composer without sending; Enter sent.

## Mermaid diagrams, and built assets kept by the browser

- **Why:**
  - **Diagrams:** a ` ```mermaid ` block showed as plain code.
  - **Caching:** every built asset was served with `no-cache` and no validator, so the browser downloaded the whole app again on every visit.
- **Change:**
  - **Where:** ` ```mermaid ` blocks in replies, plan rows and the plan approval card are drawn with Mermaid 12.2.0.
  - **Loading:** the library loads with the first diagram, in its own chunks. The first page load stays the same size (main chunk 774 kB, was 767 kB).
  - **Theme:** the diagram uses the page's tokens, read through a canvas as hex. Mermaid's shading library does not read oklch. Diagrams are flat (no shadows) and are redrawn when the theme or palette changes.
  - **Safety:** strict security level, and labels are SVG text, not HTML.
  - **Errors:** a block that does not parse keeps its source, with the reason below.
  - **Size:** blocks over 20,000 characters stay as code.
  - **While written:** the source shows until the reply is complete.
  - **On hover:** the source, a copy button, and a larger view in the image viewer.
  - **Memory:** nothing is kept per diagram outside the view that shows it.
    - The diagrams a session's transcript drew are cached in that transcript (32 at most), so rows scrolling back show at once. The cache is emptied when the theme changes and dropped with the transcript.
    - A diagram whose block left before its turn is skipped.
    - The render queue does not hold the last result.
    - One theme observer serves the whole page, and disconnects with the last diagram.
  - **Caching:** `/assets/` files (named by their content) are served `private, max-age=31536000, immutable`. `index.html`, and the page served for a missing asset, stay `no-cache`, so a new build is picked up at once.
- **New tests:**
  - **Vitest:**
    - a mermaid block shows its source before it is drawn and while written;
    - other fences are unchanged;
    - the view cache is bounded, least recently used first, and emptied for another theme;
    - the queue runs one task at a time, skips owners that left, and survives a failure;
    - theme tokens map to hex variables, and shadows are off;
    - large sources stay code;
    - the viewer image gets the diagram's own size and the page background.
  - **Go:** assets under `/assets/` are immutable; `/`, `index.html` and a missing asset are `no-cache`. The test fails without the change.
- **Browser** (scratch instance with every write blocked; a reply with 20 mermaid blocks added to a session's history: a flowchart, a sequence diagram, a 31-node chain, a block that does not parse, `click … call alert(1)` and a `javascript:` link, a node labeled `<img src=x onerror=…>` and `<script>`, and 14 small flowcharts):
  - **Drawing:** 19 drawn and 1 shown as source with "Parse error on line 3". No dialog opened. No SVG had an `on…` attribute, a script, a `javascript:` link or a `foreignObject`, and no temporary nodes were left on the page.
  - **Loading:** a session without diagrams requested no Mermaid chunk. The first diagrams drew in 1.2 s.
  - **Width:** the 31-node chain fit the column (532 px in 558 px).
  - **Themes:** node fills followed light, dark and Darcula.
  - **Tools:** the source toggle worked. The larger view showed the diagram as an image (360×413). Rows scrolled out and back showed their diagrams at once. At 390 px, the page had no horizontal scroll.
  - **Memory** (JS heap after forced GC, after leaving the session each time):
    - **Back and forth 25 times:** the diagrams' session added 0.73 MB from the 10th to the 25th visit, and less each time; the same loop without diagrams added 0.29 MB.
    - **Snapshot diff:** the growth was mostly V8's compiled code warming up, plus the session list and the browser's own records.
    - **Left in memory:** no drawn SVG (`<svg id="mmd-`). One copy of the reply's text stayed, held by the test tool's DevTools handles (the path to it starts at the DevTools console's global handle).
    - **First run:** a drawn SVG was held by the render queue's last promise (`catch()` passes results on). Fixed.
  - **Caching:** on a second visit, the app's JS and CSS came from the browser's cache; only `index.html` was fetched.
  - **ELK:** Mermaid 12 lays diagrams out with ELK (1.4 MB) by default, so it loads with the first flowchart and is then cached like the rest.

## Images and files in messages, and pinned sessions out of Active

- **Why:**
  - **Images and files:** the composer took text only, though the transcript already showed images in user messages.
  - **Sidebar:** a session both pinned and active was listed twice, under Pinned and under Active.
- **Change:**
  - **Adding:**
    - images can be pasted, dropped or picked with the paperclip button;
    - files of any kind can be dropped or picked;
    - paste adds images only, and only when the clipboard holds no text, so spreadsheet cells paste as text.
  - **Uploads** (`/api/uploads`, behind the same sign-in and origin checks as the rest of the API):
    - **Images:** sniffed from their bytes; only PNG, JPEG and WebP are kept. They are named by their SHA-256, at most 3.75 MB each, and served back sandboxed with `nosniff` and `immutable`.
    - **Files:** up to 100 MB, kept under their own (sanitized) name, written to disk as they arrive, never served back.
    - **Retention:** a week after last use, and 1 GB at most, by the hourly tidy.
  - **Before upload (browser):** an image over 2000 px or 3.75 MB, or in another format, is redrawn: PNG, or JPEG when still too large. One the browser cannot read (SVG, HEIC in Chrome) is added as a file.
  - **To the agents:**
    - **Claude:** image blocks (base64), then the text.
    - **Codex:** `image` items with data URLs, then the text.
    - **Files:** a line each after the text, `[File (12 KB): /path]`; the page shows these lines as file chips.
    - **Steering and the queue:** steered and queued messages carry them too. A Claude steer that is cancelled goes back to the queue with them.
  - **History:** an image over 512 KB in a record (Claude's base64, and now Codex's data URLs, which were passed whole) is left out and named by its hash; the page shows the workbench's copy when it has one, and "Image omitted" otherwise.
  - **Memory:** the page keeps no image data. Thumbnails are `<img>` of the workbench's address; drafts and the queue keep names only. A bitmap and canvas used to redraw an image are released at once. Uploads still running when the composer goes are stopped. An inline image is no longer named by its data (its `alt` and tooltip held the whole data URL).
  - **Sidebar:** a pinned session, with its subsessions, is left out of Active, and the Pinned header counts the sessions that need you.
- **New tests:**
  - **Go:**
    - uploads keep PNG, JPEG and WebP by content, and refuse SVG, HTML, GIF and text whatever the request claims;
    - uploads are size-limited, need sign-in and the origin, and are served inert;
    - bad names are 404s;
    - Claude gets images before the text, and Codex gets data URLs;
    - images or files alone are a message; unknown or too many are refused;
    - the queue, Codex steering and a cancelled Claude steer keep their images;
    - large record images are named by hash;
    - file names are sanitized, file lines are formatted, and kept files are never served;
    - retention removes old files and folders, and the oldest past the limit.
  - **Vitest:**
    - the paste rule, and which images are redrawn and to what size;
    - the strip with images, files, progress and errors;
    - queued images;
    - sent images on the message at once and as echoed;
    - large images found again or left out, and only the workbench's own names becoming addresses;
    - file lines read back;
    - a pinned subagent leaving its parent's family.
- **Browser** (scratch instance on a separate data folder; Chrome via Playwright):
  - **Adding:**
    - a pasted PNG was added and shown from `/api/uploads`;
    - text with an image, or a PDF, pasted nothing extra;
    - a dropped image and picked files were added, and the dashed outline showed while dragging;
    - a 4000×3000 PNG became 2000×1500; a 7.9 MB PNG became a 1.5 MB JPEG;
    - SVG and text files became file chips;
    - removing, the viewer, the new-session form, and a draft kept across a session switch all worked;
    - at 390 px the page had no horizontal scroll.
  - **Real sessions** (made in a scratch project, then deleted), Claude and Codex each:
    - **First message:** the image answered right ("ZEBRA 7, yellow background").
    - **A 1.2 MB image:** answered right ("FALCON 3, blue background").
    - **An image steered into a running `sleep 12` turn:** taken in ("DONE / OTTER 5").
    - **An attached text file:** read without a permission prompt in each CLI's automatic mode ("PELICAN-42").
    - **Codex history:** the 1.2 MB image came back named by hash and showed from the workbench's copy.
    - **Claude history:** Claude Code stored the image re-encoded (335 KB of base64), so it showed inline.
  - **Memory** (JS heap after forced GC, after leaving a session with images for one without, 10 times):
    - **Heap:** flat at 9.8 MB.
    - **Left in memory:** two small inline images from the session just left, held through one element Chrome's document keeps (the last interacted element of that view), not accumulating.
  - **Sidebar:** pinning an active session listed it under Pinned only; unpinning returned it to Active.
  - **Size:** main JS chunk 784 kB (was 774 kB).

## Editing text files in the preview

- **Why:** a file the agent wrote could be previewed but not touched up; a small change meant asking the agent or leaving the workbench.
- **Change:**
  - **Edit**, in the preview toolbar, for a UTF-8 text file up to 1 MB (HTML and SVG included; binary files, PDFs and images get none). The server says which files qualify when it opens the preview, from the first 8 KB.
  - **Editor:** the browser's own text box, with no library added:
    - Tab and Shift+Tab indent and outdent by the file's own unit;
    - Enter keeps the indentation;
    - Ctrl/⌘+S saves;
    - Esc leaves the box, and no longer reaches the turn's Esc or the expanded view's;
    - the line and column, line ends, size and a Wrap switch are shown;
    - edits go through the browser's undo.
  - **API** (`/api/text`, behind the same sign-in and origin checks as the rest of the API):
    - **GET** returns the text and a stamp (size and time).
    - **PUT** takes the raw text and writes it in place (permissions, owner and hard links stay), only over an existing regular file inside the session's directory. A stale stamp gets 409 and leaves the file alone; a read-only file gets 403. Bodies over 1 MB, or that aren't UTF-8 text, are refused.
  - **Line ends and BOM:** the text box holds `\n` only, so a CRLF file gets its CRLF back on save, and a byte order mark stays.
  - **Unsaved changes:** a confirm before switching or closing the tab, switching sessions, hiding the panel, or Done, and the browser's prompt before leaving the page. Only the file's name is kept outside the editor.
  - **Memory:** the text lives in the editor alone, which is unmounted when it closes; while editing, the preview's page is unloaded.
  - **Esc:** the expanded view's handler now ignores an Esc something else has handled.
- **New tests:**
  - **Go:**
    - read and save in place: mode 0640 and a hard link kept, the stamp moving on;
    - a stale stamp refused, then overwritten on purpose;
    - CRLF and a BOM kept byte for byte;
    - NUL, Latin-1, a PNG and over 1 MB refused;
    - `../`, absolute paths, folders and links out of the directory refused;
    - no file created, and a read-only file refused;
    - sign-in and origin needed;
    - previews flag text files, not a PNG, a text-looking PDF, a binary or a large file;
    - a character cut at the 8 KB edge.
  - **Vitest:** line ends and BOM round trips, the indent unit per language, indenting and outdenting a selection, and the line and column.
- **Browser** (scratch instance on a separate data folder, a Codex session in a scratch project, Chrome via Playwright):
  - **Which files:** Edit was offered for `.md` and `.txt`, and not for a PDF.
  - **Editing:**
    - the text box took focus;
    - typing then Ctrl+S saved, and the mode stayed 0640;
    - an edit undone counted as unsaved no more;
    - a CRLF file kept CRLF, and showed it.
  - **Keys:**
    - Python: Enter kept four spaces, Tab added four, and Shift+Tab took them away.
    - A selection of two lines was indented as a block, and Ctrl+Z undid every step.
    - Go: Tab inserted a tab.
  - **Esc:** in the text box it was handled, released the box, kept the expanded view, and didn't reach the turn's Esc.
  - **Changed on disk:** Save showed the bar; **Load the disk version** loaded it; **Overwrite** wrote ours.
  - **Unsaved changes:**
    - the Files tab, hiding the panel, another session and Done each asked, and cancelling kept the edits (and the session);
    - accepting moved on and closed the editor.
  - **HTML:** the source opened with the page unloaded; after saving and Done, the page showed the new heading, without an "Updated" notice for our own save.
  - **Layout:** 390 px had no horizontal scroll, and the conflict bar was amber in light and dark themes.
  - **Memory** (JS heap after forced GC, 0.95 MB file):
    - **Before:** 10.7 MB, with no copy of the text.
    - **While editing:** 11.6 MB.
    - **After Done:** 10.8 MB, with no copy of the text left.
  - **Size:** main JS chunk 791 kB (was 784 kB).

## Phone data use: the session list by deltas, compression, a quieter stream

- **Why:** on a phone, every 10 seconds brought a burst of download.
  - **Cause:** the page polled `GET /api/sessions` every 10 seconds (and after every action), and each answer was the whole list: 1,187 KB for 1,408 sessions, uncompressed.
  - **Measured** (390×844 page, sitting on a quiet session for 2 minutes): 412.6 MB an hour, 1.17 MB every 10 seconds, almost all of it the list.
  - **Smaller sources:**
    - `workspaces` (3.4 KB every 10 seconds);
    - the stream's usage figures (0.4 KB every second, unchanged);
    - a heartbeat every second;
    - every other session's events on the stream;
    - the agent's capabilities every minute (32 KB);
    - static scripts sent uncompressed.
- **Change:**
  - **The list by deltas:** `GET /api/sessions?since=<token>` answers with the rows that changed since the list the page had, the ids gone, the list's token and its count. An unknown token (first load, a restart, a token too old) gets the whole list. Without `since` the endpoint is as before.
    - **Server memory:** the server remembers the last 8 lists as row hashes only. The same list has the same token for every page.
    - **Page:** the page merges the delta newest first. A copy whose length no longer matches the count asks for the whole list next time.
  - **Compression:** JSON, scripts, styles, pages and SVG over 1 KB are gzipped (klauspost/compress `gzhttp`, already a dependency). Media, downloads, file previews and the event stream are not.
  - **Unchanged, not sent again:** `workspaces`, `previews` and agent capabilities carry an ETag and `private, no-cache`; the browser revalidates and gets 304. A weak `W/` tag from a proxy that compresses (Cloudflare) still matches. Background-task output stays `no-store` (command output can hold anything), compressed only.
  - **Fewer polls:** the 10-second poll reads the folders and previews only when the list changed; after an action, everything.
  - **Stream:**
    - usage figures are sent only when they change;
    - a heartbeat only after 15 quiet seconds (Cloudflare closes a stream idle for 100);
    - only the viewed session's events, plus every session's `status`, `deleted` and `prefs`. When other sessions' events are passed over, a `cursor` event moves the page's place on.
    - A failed stream probes sign-in with the small list poll, not the whole list.
- **New tests:**
  - **Go:**
    - deltas carry only changed, new and removed rows;
    - the same list gives the same token everywhere;
    - unknown and evicted tokens get the whole list;
    - the API keeps the plain list without `since`;
    - ETag 304, weak tags included;
    - scripts and large JSON are gzipped and unpack to themselves;
    - small answers, downloads and the stream are not compressed;
    - the stream sends the viewed session's records and other sessions' status, not their records, with a `cursor` after skipped events;
    - unchanged telemetry is sent once in 2.5 s, with no heartbeat while there is traffic.
  - **Vitest:** whole lists, unchanged lists (same array), replace, add and remove newest first with ties kept in order, and drift.
- **Browser** (scratch instance on the same native sessions, Chrome via Playwright, CDP byte counts):
  - **Same 2 minutes, new build:** 0.6 MB an hour.
    - **Session list:** about 0.5 KB per poll, mostly headers.
    - **Capabilities:** one 12 KB answer when the page opened.
  - **A session started in a terminal** (`claude -p`) appeared in the open page's list after 5 s; its record deleted, it left after 10 s. (Both test transcripts were removed afterwards.)
  - **No drift:** a page kept open on deltas while a new session appeared showed the same headers and counts as a page loaded afresh (`OTHER 116` on both).

## A conversation that stopped updating, a connection that never gives up, both status icons

- **Why:**
  - **The freeze:** a conversation stopped showing the agent's replies, and even the message just sent, while the footer said "Connected locally". A reload showed everything. The workbench had stored every record, and the stream was delivering them.
  - **Cause, in the page:** live events wait for an animation frame. Switching sessions, or reloading the history, cancelled a pending frame but kept its id, so no frame was ever requested again. A frame is pending at a switch whenever another session streams; in a background tab it always is. The sent message disappeared because the page dropped it when the request returned and waited for the echo, which was stuck too. See [Store and events](architecture.md#native-records).
  - **Asked for too:** the page should never stop connecting, at most retrying less often; and a session running a turn with background work should show both icons.
- **Change:**
  - **The freeze:** live events go through `frameBatch`, whose reset also forgets the frame. A page shown again applies what waited at once.
  - **Sent message:** it stays until its echo arrives; only a failed send or a session switch removes it earlier.
  - **Reconnecting:**
    - A stream the browser closed for good (an HTTP error on reconnect) is made again: 1, 2, 5, 10, 20, then every 30 seconds, forever.
    - The workbench sends a `ping` event after 15 quiet seconds (it was a comment the page could not see). The page renews a stream silent for 45 seconds, and on waking (shown again, online, back-forward cache) one quiet for 20 or not open.
    - The `hello` event carries where the stream starts, as data and as its id, so a renewed stream, or the browser's own reconnect, resumes there even before any event came.
    - When updates are down for more than 5 seconds, a line at the top of the conversation says so, with Retry. "Disconnected" is gone.
  - **Status icons:** running or connecting with background work shows the heartbeat (and count), then the turn's icon at the column's edge.
- **New tests:**
  - **Vitest:**
    - the frame batch keeps applying events after a reset while a frame was pending (where the old code froze), and flushes on request;
    - the backoff sequence and its 30-second cap;
    - when a stream is renewed;
    - the connection states without "closed";
    - both icons for a running session with background work.
  - **Go:**
    - a quiet stream pings, and does not ping while there is traffic, with no comment heartbeat;
    - `hello` carries the start as id and data.
- **Browser** (scratch instances, Codex sessions in a scratch project, deleted afterwards):
  - **The freeze, reproduced:** session A streams while frames are held as in a hidden tab; the page switches to B, then a message is sent to B.
    - **v0.3.25:** the message never showed and no reply in 90 s; after a reload both were there.
    - **New build:** the message showed at once, and the reply arrived live in 2.5 s.
  - **Through a proxy that misbehaves:**
    - Answering 502 (the browser closes the stream): the line at the top showed; the page was back 1.5 s after the proxy recovered.
    - A stream frozen without closing: renewed after 46 s. A sidebar change made while frozen reached the page through the new stream.
  - **Icons:** the heartbeat and the running dots side by side, aligned with the other rows, in light and dark themes and at 390 px.

## An approved Claude plan returns to the auto mode it left

- **Why:** a Claude session in auto mode was planned with `/plan`. Its plan card offered only "auto-accept edits", "manually approve edits" and "keep planning"; the user chose auto-accept edits, and every command after the plan asked. The session had no permission set in the workbench (it ran in auto because Claude Code resumed the mode its record held), and the card offered auto mode only for a session whose workbench setting said auto. The plan request carries no hint of the previous mode. See [Engines](architecture.md#native-records).
- **Change:**
  - **The mode before the plan** is the first of:
    - the permission chosen in the workbench;
    - the last non-plan `permission-mode` Claude Code recorded in the session's record (read from its last 256 KB);
    - the default for new Claude sessions.

    When it is auto, the card offers auto mode first.
  - **Each plan choice says what it means:** auto mode lets Claude decide what is safe to run; auto-accepting edits still asks before commands; approving edits asks for each.
- **New tests:**
  - **Go:**
    - auto is offered from the record when nothing was chosen here, and not when the record says acceptEdits;
    - a permission chosen here wins over the record;
    - with neither, the default for new sessions decides;
    - a plan line in the record is passed over;
    - reading the record looks only at its end and skips lines that do not parse.
  - **Vitest:** the choices, their order and their hints, with and without auto mode.
- **Real Claude** (scratch instance and project, the transcript removed afterwards):
  - **Setup:** a session in auto mode had its workbench permission cleared, then got `/plan`.
  - **The card:** offered "Yes, and use auto mode" first, with the hints.
  - **After choosing auto:** Claude ran `ls` with no approval asked, and the session's setting became auto.


## HTTP copying and quota summaries (2026-11-14)

- Shared copy helper: native Clipboard API, then legacy copy using a temporary read-only textarea inside the active modal when present. The temporary element is removed and focus restored. Failure selects an existing settings field or opens the shared manual-copy dialog. Agent sign-in codes now have a real selectable input with the ID the helper uses.
- Account-wide quota summaries use Codex 300/10080-minute windows and Claude session/weekly_all limits. Both percentages have native title hints containing the local reset timestamp and remaining days/hours/minutes. Missing, invalid and expired windows are omitted, including accounts with only a weekly window. Existing one-minute metadata refresh is reused.
- `cd web && npm test`: 39 files, 305 tests passed. New tests cover native/legacy copy success, rejection and exceptions, missing APIs, field fallback, cleanup and modal focus; both providers, scoped limits, missing windows, invalid data, bounds and reset timestamps. `npm run build`, `npm run format:check` and `git diff --check` passed.
- Isolated Chrome with a loopback-only Vite component fixture importing the production CopyButton, Sidebar, UsageDetails and dialog components: 15 checks passed. A routed non-loopback HTTP origin had isSecureContext=false and no Clipboard API; its legacy copy wrote the exact multiline Chinese/Mermaid source, read back from the secure test origin. Forced failure opened the manual dialog, selected settings fields, and kept the sidebar dialog open during text interaction; Escape closed it and its menu. Both quota hints and absent-limit hiding were checked. At 390x844 there was no horizontal overflow. Light/dark dialog screenshots were inspected.
- Local evidence (ignored): `output/http-compat/browser-result.txt`, `manual-copy-mobile.png`, `manual-copy-dark.png`, `quota-mobile.png`; fixture: `web/.vitest/http-audit/`. This is component acceptance with fixed data, not a live-model or end-to-end service test. Physical mobile Firefox was not tested. The main service was not restarted; no model requests were made.

## Settings Usage tab (2026-11-14)

- Added Usage between Agents and Access & security with independent Claude Code/Codex sections. Quota rows show used/remaining percentage, model scope, local reset date/time and time remaining. Refresh bypasses the per-CLI usage cache. Failed refreshes retain the last success and timestamp; expired windows do not imply restored quota. Polling runs only for an active, visible Usage tab.
- Shared quota normalization now supplies the composer details as well as its summary and the new settings page. Existing summary tests pass, including Codex account fallback when the per-limit map lacks the account window.
- Fake CLI HTTP tests for both protocols verify cached versus forced reads, explicit usage errors and recovery, configuration/home-specific cache keys, no thread creation or user messages. The usage-only path avoids Claude's unrelated context/skills probe. Complete Go race suite passed. Frontend: 40 test files, 309 tests passed; production build and formatting checks passed.
- Isolated loopback Vite fixture importing the actual UsageTab, SettingsTabs and dialog, with fixed account responses: 12 Chrome checks passed for tab count, scoped windows, visible reset times, forced Refresh, stale-data/error isolation and recovery, minute polling, inactive/hidden/closed polling pauses, and 390px layout. Light/dark screenshots were inspected. Evidence is ignored under `output/usage-tab/`; fixture under `web/.vitest/usage/`. This is component acceptance with fixed data; physical mobile Firefox and live CLI quota probes were not run for this change. Main service was not restarted.

## Banked reset integration (2026-11-14)

- Shared Settings and composer usage panel: Codex bank inventory, expiry, confirmation and redemption; Claude official Usage link. Both agents' `/usage` commands resolve to a local action. New POST `/api/agents/codex/usage/reset` validates the current CLI account and credit, serializes redemption, persists receipts and reuses native idempotency. Both Codex metadata caches are invalidated after an attempted redemption. Preflight rejection, unknown result and known result with failed refresh remain distinct.
- Frontend: 41 files / 312 tests passed; production build, format and diff checks passed. Complete Go race suite passed; final targeted race tests also cover reset validation and both local `/usage` routes. Fake CLI tests cover account/key mismatch, stale/expired/redeemed inventory, concurrent retry and unknown-outcome key preservation, ambiguous retry after inventory changes, receipt replay, all four native outcomes, post-success refresh failure, POST-only routing and anonymous denial. No real credits were redeemed.
- Isolated loopback Vite with production UsageTab and intercepted usage/reset responses: 11 Chrome checks passed. Verified Claude link, disabled expiry/unknown types, confirmation and cancellation, posted account/credit selection, preserved pending attempt through reload, identical retry key, distinct success/refresh error, clearing resolved attempts and 390px layout. Local ignored evidence: `output/banked-resets/result.txt`, `mobile-light.png`, `mobile-dark.png`. No physical mobile Firefox test or live redemption was performed. The main service was not restarted.

## Side chats (2026-11-15)

- `go test -race ./...` passed outside the sandbox, where local socket tests can listen. Nine side-chat regression tests also cover confirmation, independent persistence, cancellation acknowledgement, active-parent isolation, cleanup failures, twenty repeated cleanup cycles, cancelled-before-send requests, late fork ownership and child threads discovered during interruption.
- Web production build, 313 Vitest tests and Prettier checks passed. The production build retains the existing large-chunk warning.
- Real Codex CLI 0.169.0 and Claude Code 2.1.325, through an isolated Workbench at port 17986: a side question recalled a marker from its parent, confirmed cleanup completed, history remained readable, and closing an in-flight answer succeeded for both providers. During another test, each parent ran a dedicated `sleep 15` task; its side chat closed while the parent still reported running. No agent approval requests were automatically accepted by the acceptance script. Evidence: `output/side-chat-native.json`.
- Dedicated Playwright browser: read-only history reopened, Cancel preserved the side chat, Escape while focus was outside the panel requested confirmation, confirmed cleanup unmounted the view, and the 390×844 mobile view worked. Visual inspection caught and fixed confirmation layering beneath the panel. Captures: `output/playwright/side-close-mobile.png`, `side-history-mobile.png`, `side-history-desktop.png`.
- The installed service and binary were not updated. The isolated test instance and browser were stopped after acceptance. Side history intentionally remains in SQLite; closing releases live contexts and browser state, not the saved record. Shared-engine memory allocators may retain reusable memory, so resource completion is checked through native thread/request ownership rather than an exact RSS decrease.

## Side chat icon and panel style (2026-11-16)

- The header's Side chat control was a text-only small button inside the heading's fixed 30×30 button slot, so it showed no icon and its label overflowed. It is now a ghost icon button (`MessagesSquare`) with an accessible name and title, like its neighbours.
- The side chat drawer now uses the workbench's own parts and theme tokens: a 48px heading with ghost icon buttons (new, refresh, close), the status pill, the error banner, the panel empty state, the main composer card with its send button and key hint (Enter sends; Shift/Alt+Enter add a line), and the shared confirmation dialog buttons. Hard-coded colours and shadow were replaced with tokens.
- Web production build, 313 Vitest tests and Prettier checks passed.
- Isolated Workbench on a loopback port with its own data directory and home, one seeded Claude session, and the side chat endpoints answered by Playwright with fixed data: light and dark 1440×900 and dark 390×844 screenshots were inspected for the header icon, an idle side chat, the empty state and the close confirmation. Running, approval and cleanup-failed states were not exercised with a live engine. The installed service was not updated.

## Waking into a Codex goal turn (2026-11-16)

- Seen after a service restart: a message woke a sleeping Codex session with an active goal. On `thread/resume` Codex started a goal turn of its own (`turn/started`, status running) while its MCP servers still started; the message's MCP wait then set the status to starting and, finding the session busy, reverted it to idle. The goal turn ran for minutes while the sidebar showed it idle (no running animation), and the message was refused.
- `SendWith` now returns `errSessionBusy` as soon as a ready session runs a turn or waits on a request, without touching the status, and its revert restores the resting status (`waiting`, `running` or `idle`) instead of always idle. `EnqueueWith` (queue and steer paths) keeps such a message in the queue instead of failing it. A plain send still reports busy and the page returns its text to the composer.
- New regression test `TestWakingIntoACodexGoalTurnKeepsItRunningAndQueuesTheMessage` (sleep, wake by a message, resume, MCP server starting, Codex's own `turn/started`): it failed before the change and passes after, with the status running, one queued message and no `turn/start` sent. `go test -race ./...` passed, and `go test ./...` passed with a minimal environment (no claude or codex on PATH).

## Hook failures and the engine's own helpers (2026-11-16)

- A Codex plugin hook that failed showed its status message ("Loading … mode...") as the reason. The notice now shows what the hook said (its error, warning or stop entry) and falls back to the status message only when it said nothing. The existing hook notice test gained a failed sessionStart hook with both; it failed before the change and passes after. Web build, 313 Vitest tests and Prettier checks passed.
- Sleep refused a Codex engine with no background work ("background work is running"): `Busy` counted every process started after the engine became ready, and Codex starts `codex-code-mode-host`, shipped next to its own binary, with its first command. `Busy` (systemd units and direct groups) now ignores another program from the engine binary's directory; the engine's binary run again, and anything from elsewhere, still counts. On the affected unit the engine was `…/vendor/<target>/bin/codex` and the helper `…/bin/codex-code-mode-host`; the other processes were MCP servers present at readiness.
- New Linux test `TestEngineHelperIsNotBackgroundWork` (a copied shell as the engine, a copied sleep beside it as the helper, then a command from elsewhere) failed before the change and passes after. `go test -race ./...` passed, `go test ./...` passed with a minimal environment, and `go vet` passed for Windows and macOS.
- The v0.3.34 tag's release did not publish: on the Ubuntu runner the test's renamed copy of `sleep` did not start (a coreutils multi-call binary goes by its name). The helper is now the shell again under another name, waiting to open a FIFO. The test passed locally (bash) and in an Ubuntu 24.04 container with dash as `sh`; released as v0.3.35.

## Side chat hides and closes, and says what it is doing (2026-11-16)

- Hiding (Esc, the hide button, the header button) keeps the side chat, its stream and its draft; closing (confirmed) releases it and keeps the read-only record in view. The panel is per session and stays mounted while its session is open. The header button carries a dot for a live side chat, pulsing amber while it works. A running question shows the status line with its phase (`waking`, `answering`) and elapsed time; a sent message shows at once as sending. The side stream wakes on changes instead of polling each second. Fixed on the way: a close that finished before its request returned put the view back to "closing" for good.
- Go: `TestSideSaysWhatItWaitsOn` (waking → answering → cleared on idle) and `TestSideStreamPushesChanges` (a new event arrives well under 500 ms; unrelated wakes repeat no status). `go test -race ./...` passed; `go test ./...` passed with a minimal environment; Windows and macOS vet passed. Web: new `side/status.test.ts`; 42 files / 316 Vitest tests, production build and Prettier passed.
- Isolated Workbench (loopback port, own data directory and home, two seeded Claude sessions, no claude or codex on PATH): 30 Playwright checks passed in light 1440×900 and dark 390×844. Real backend: hidden at start, shown by the header button, Esc hides, the header names a live side chat, the draft survives hiding, another session shows no panel and the first restores it, confirmed close keeps the read-only record in view with no composer and no dot. Mocked side endpoints: a hidden running side chat shows the working dot; the status line reads "Waiting for Claude's answer… (15s · esc hides, it keeps going)"; the box stays editable with send disabled; a sent message shows at once with "Sending…". Screenshots were inspected. A live engine was not used: real answers, Codex streaming and approvals in the side panel were not exercised.

## A note on a picked answer (2026-11-16)

- Question cards (live: Claude `AskUserQuestion`, Codex `item/tool/requestUserInput`; later: the Answer card sent as a message) take a note on the picked option(s), enabled once an option is picked. In each CLI's own form, checked in the installed binaries: Codex gets the note as an extra answer `user_note: <note>` (its TUI's "Select an option to add notes"); Claude Code gets `updatedInput.annotations[<question>].notes`, which its AskUserQuestion result reports as `notes: …`. An answer sent later carries the note on its own line (`Note: …`). For one choice, typing "Other…" now replaces the picked option instead of sending both.
- Go: `TestClaudeAnswerNotesBecomeAnnotations` posts the reply over HTTP and checks `updatedInput` with and without notes. Web: `approval/answers.test.ts` for the three encodings. `go test -race ./...`, the minimal-environment `go test ./...`, Windows/macOS vet, Vitest, production build and Prettier passed.
- Isolated loopback Vite fixture (`web/.vitest/notes/`, ignored) importing the production ApprovalCard and AskCard: 10 Playwright checks passed at 1100 px and 390 px — the note waits for an option, Claude's reply is `{answers:{q:"Postgres"}}` plus `{q:{notes:"…"}}`, Codex's is `{size:{answers:["Large","user_note: …"]}}`, and the later answer reads `Yes\nNote: …`. Screenshots inspected. A live CLI did not answer a question in this check.

## Side chat without a shadow (2026-11-17)

- The side chat panel no longer casts the drawer shadow; its left border separates it, as for the other panels. Computed `box-shadow` is `none` in light and dark on an isolated workbench (Playwright, 1440×900); screenshot inspected. Vitest (325), production build and Prettier passed.

## Image mark-up and fresh workspace images (2026-11-17)

- The media viewer marks up images (box, pen, text; six colors; undo/redo) as an SVG layer in image pixels, then copies the image with its marks as PNG or hands it to the open composer (added, or put in place of the attachment it was opened from). Marks, the drawing state and the export canvas live only in the viewer; closing with marks asks first.
- Stale images: `/api/media` sent `max-age=30` with only a one-second `Last-Modified`, file previews no cache header, and every mention of a path used one address the page reuses. Now both send `private, no-cache` with an ETag of size and nanosecond mtime; each transcript block adds its own `v=` to the address; the viewer fetches workspace images with `cache: no-cache` and shows them as a `data:` URL (the page's CSP allows no `blob:` images).
- Go: `TestMediaRevalidatesRewrittenFiles`, `TestFilePreviewsRevalidateRewrittenFiles` (no-cache, 304 on a matching ETag, 200 and new bytes after a rewrite with the same size in the same second). `go test -race ./...`, the minimal-environment `go test ./...`, Windows/macOS vet passed. Web: `media/markup.test.ts`; 46 files / 333 Vitest tests, production build and Prettier passed.
- Isolated Workbench (loopback port, own data directory and home, a seeded Claude session showing `out.png` in two messages, no claude or codex on PATH): 24 Playwright checks passed in light 1100×900 and dark 390×844 — each mention has its own address; after the file was rewritten the viewer showed the new pixels; reopening it revalidated with a 304 on the wire; three marks drawn, undo/redo by button and keys; no gallery arrows while marked; the clipboard PNG (240×150) has the red box edge over the blue image; Esc with marks asks and dismissing keeps the viewer; Add to message attached one image and closed the viewer; Replace in message kept one attachment with a new upload; after closing no viewer or mark layer remains. Screenshots inspected; a phone-width stage shift when the text input took focus was found and fixed (`overflow: clip`). Copy was checked in headless Chromium only; Safari and Firefox were not tried.

## Side chat answers longer than 12 minutes (2026-11-17)

- A Codex side chat ended with "context deadline exceeded" and then refused every question. The installed record showed the turn starting at 10:24:57 and the error at 10:36:57: one 12-minute deadline covered the whole answer, including tool calls and an approval waiting on the user. The turn was not interrupted and finished at 10:38:36, but because a turn was still open when the deadline hit, the side chat had been marked `cleanup_failed`. `turn/completed` only returns a `running` side chat to idle, so sending and approvals stayed refused until it was closed.
- Now only the start is limited (`sideStartLimit`: waking the parent and starting the turn; for Claude the single request). A started Codex side turn ends with `turn/completed`, an interrupt or a close. A start that runs out says so in plain words, and the side chat stays usable.
- Go: `TestLongSideTurnOutlivesTheStartLimit` (still running past the limit with no error, then idle on `turn/completed`, then takes the next question) and `TestSideGivesUpWaitingForTheParent` both fail on the previous code and pass now. `go test -race ./...`, the minimal-environment `go test ./...`, Windows/macOS vet passed. Not exercised against a live Codex.

## Side chats with v2 sub-agents, steer and stop; a new Claude session's history (2026-11-18)

- A Codex side chat could not close: its side thread had started a multi-agent v2 sub-agent, cleanup sent `thread/goal/clear` straight to that sub-agent, and Codex refused it with `-32600 direct app-server input is not allowed for multi-agent v2 sub-agents` on every retry. Cleanup now leaves such threads to Codex, which stops and releases them with the side's own thread, and does not wait for them to unload. `TestSideCleanupLeavesV2SubAgentsToCodex` fails on the previous code and passes now; the v1 child test still passes.
- A new Claude session showed "native transcript not found": measured with Claude Code, the session id arrives about 0.36 s after start but the transcript is written about 2.2 s after; the page opened the session in between, and the catalog kept the miss for 5 s. A miss now reads the records again at once, and a session whose engine runs here gets an empty page until its transcript appears. `TestNewClaudeSessionHistoryBeforeItsTranscript` fails on the previous code and passes now.
- a message sent while Codex answers a side question is steered into that answer (`turn/steer`); a stop ends a running answer of either agent (Codex `turn/interrupt`, Claude `control_cancel_request`, or cancelling a wake or fork) and leaves the side chat idle with a "Stopped" line, and the question back in the box. Go: `TestCodexSideSteersAndStops`, `TestClaudeSideRefusesSteerAndStops`, `TestSideStopWhileWaking`.
- `go test -race ./...`, the minimal-environment `go test ./...`, Windows/macOS vet passed. Web: 334 Vitest tests (with `canSteer` and `lastQuestion`), production build and Prettier passed.
- Isolated Workbench (loopback port, own data directory and home, a seeded Claude session, no claude or codex on PATH) with Playwright-mocked side endpoints: 17 checks passed in light 1440×900 and dark 390×844 — a running Codex side shows Stop and a steer box, Enter posts the steer; a running Claude side shows Stop with send disabled; Stop posts the interrupt and puts the last question back. Screenshots inspected. A live engine was not used: real steering, stops and v2 sub-agent cleanup were not exercised against Codex or Claude.

## Terminal tabs (2026-11-18)

- Terminal tabs in the preview panel ([Terminals](architecture.md#previews)): creack/pty (Unix) and UserExistsError/conpty (Windows), coder/websocket, xterm.js 5.5.0 with the fit addon in a chunk loaded on first use. A terminal ends only by its close, its shell's exit, its session's deletion or the workbench stopping; everything it holds is released then.
- Found and fixed during the browser checks: a background job (`sleep 300 &` in an interactive bash) outlived Close when the workbench ignored SIGHUP (started under `nohup`), since the job inherited that and bash exited before the SIGKILL step. Close now hangs up on, then kills, every process in the terminal's session.
- Go (`terminal_test.go`, on a real port): keys in and output out; resize seen by `stty size` (Unix); the history replayed on reconnect; `exit 3` reported, then only the status kept until the tab closes; output never in the database; the audit rows and device labels; a foreign Origin refused (403), an unsigned remote device refused (401); signing other devices out closes their socket with a policy close; Close ends a background job and one that ignores SIGHUP; after 20 open/attach/close cycles goroutines and open files return to their starting counts and nothing is kept; history capped at 1 MiB after 5 MiB and a stalled page dropped with a full queue; the 8-per-session cap; terminal tabs kept besides six files, a bad id refused; audit rows older than 7 days pruned. Passed with `-race` five times, in the minimal environment, and with Windows/macOS vet and cross-builds; the release workflow runs them on Linux, macOS and Windows (Windows runs the shell tests with PowerShell; there is no Windows browser check).
- Web: `tabs.test.ts` (terminal tabs outlive the six files), `terminal.test.ts` (socket address, control frames, retry delays, key guard, theme colors); 47 files / 341 Vitest tests, production build (xterm in its own chunk) and Prettier passed.
- Isolated workbench (loopback port, own data and home, two seeded Claude sessions, bash as the shell): 30 Playwright checks passed in light 1440×900 and dark 390×844. No xterm code before the first terminal; the shell starts in the session folder; Esc and Ctrl+B reach the shell (`cat -v` shows `^[^B`) and leave the panel open; hiding the panel leaves no terminal view or socket; after switching sessions and reloading, the terminal comes back with its screen and its background job alive; seven files leave the terminal tab in place; Close asks, then the job is gone and the tab too; `exit 3` shows "The shell exited (3)" and frees the view, and **Start a new shell** works in the same tab; after the workbench restarted the tab says it ended. Over CDP, no WebSocket or `.xterm` remains after closing, and the JS heap after a forced GC stayed within 0.6 MB over 10 open/close cycles. Settings → Access & security shows **Terminal activity** collapsed, with nothing fetched until it is opened; opened, it lists the opens and closes with the device. Screenshots inspected.

## Quotas every 5 minutes (2026-11-18)

- The composer and Settings → Usage read the 5h and weekly quotas every 5 minutes instead of every minute; each read past the server's one-minute cache starts the CLI once. The composer also reads them when its session's context figure changes (the agent worked), at most once a minute after the last read; an update without the figure keeps the last one known.
- Vitest: `quota.test.ts` (`quotaDue`); 47 files / 342 tests, production build and Prettier passed.
- Isolated workbench, Playwright with a fake clock: no capabilities read in the 4 min 50 s after opening a session, one at 5 minutes; a context change 11 s after that read caused none, one 73 s after caused one, an unchanged figure none. A live agent's own context updates were not used (no engines on PATH); they were simulated as the page's telemetry events.

## Subagents keep an idle engine awake (2026-11-18)

- An idle session was put to sleep, ending its work, when that work ran inside the engine process: a Claude background subagent (a background task Claude reports running) or a Codex subagent thread in a turn showed no extra process, so only their own output (which resets the 5-minute idle clock) kept the engine awake. Automatic sleep and the Sleep button now also wait for such work. It counts while the engine was heard from within the last hour, so an end that is never reported cannot keep an engine awake for good.
- Go: `idle_work_test.go`: a Claude background subagent keeps the engine awake through a sweep 10 minutes idle and refuses the Sleep button, then sleeps after its `task_notification`; a busy Codex subagent thread keeps it awake, then not; an unreported end stops counting after an hour of silence. All three fail on the previous code. `go test -race ./...`, the minimal-environment `go test ./...`, Windows and macOS vet passed. Not exercised with live engines.

## Scheduled tasks keep an idle engine awake; arrows in mark-up (2026-11-18)

- Claude Code's scheduled tasks (`CronCreate`, `/loop`, `ScheduleWakeup`) are timers inside its process: no process shows them and `background_tasks_changed` leaves them out, so an idle session was put to sleep under them and they never ran. Checked in Claude Code 2.1.327: tool results carry `scheduledFor` (ScheduleWakeup) and `{id, recurring, humanSchedule, nextFireAt}` (CronCreate) in `tool_use_result`, with the same in the result text ("Next wakeup scheduled for … (in Ns)", "Scheduled recurring job ID (…) … Auto-expires after N days", "Cancelled job ID."); fires are `scheduled_task_fire` records. Workbench now tracks them and keeps the engine awake (automatic sleep and the Sleep button) until they are due, plus 10 minutes for a late fire; the background tray lists them as scheduled with their next run.
- Codex checked for the same: its thread queue (`thread/queue/*`) is only filled by clients (Workbench keeps its own queue), v2 sub-agent follow-ups run as child threads (kept awake since v0.3.48), automations run in Codex's desktop app or cloud, goals and background terminals were already kept. Nothing like Claude's in-process timers.
- Mark-up gains an Arrow tool: drag from the tail to the point it shows; the head scales with the line, and a click without a drag draws nothing.
- Go: `schedule_test.go` (a wakeup keeps the engine awake through a 10-minute idle sweep and refuses the Sleep button, is listed with its time, and lets go past its grace; a recurring job read from text alone, kept until `CronDelete`, an errored call ignored; a one-shot task dropped after its fire; timers gone with the engine). With the timer check disabled each test fails at its keep-awake assertion. `go test -race ./...`, the minimal-environment `go test ./...`, Windows and macOS vet passed. Web: background tray (`taskState`, `summary`) and arrow-head geometry tests; 47 files / 345 Vitest tests, build and Prettier passed.
- Browser (isolated workbench, Playwright, light 1100 px and dark 390 px): an arrow dragged on an image has its tip where the drag ended, a click draws none, the copied PNG has the arrow's color behind the tip, undo removes it, and the tools stay on one row at phone width (after narrowing them there). The scheduled tasks were not exercised with a live Claude.

## Codex reconnects say so, with Retry now (2026-11-18)

- A Codex session showed "Reconnecting... 1/5" in red and then nothing for 4 minutes, until a message steered into the turn got an answer within 6 s. The local records show why: after "Selected model is at capacity" Codex's next attempt waits for its stream idle timeout (`stream_idle_timeout_ms`, 300 s by default; Codex 0.169): the same session's earlier episode recovered on its own after 5 min 40 s, and another session reported 2/5 5 min 36 s after its last activity. The turn kept running; nothing was lost on the workbench's side.
- A Codex `error` with `willRetry` is now a warning notice ("Reconnecting to the model (1/5) · Selected model is at capacity") instead of an error, and the status line says the same with how long it has waited and a **Retry now** button, which steers "Continue." into the turn. The model's next output clears it; an error Codex will not retry stays an error.
- Go: `reconnect_test.go` (detail and since from the recorded error, the second attempt keeps the first wait's start, cleared when the model answers, a final error not shown as a reconnect). Web: `reconnect.test.ts` (notice vs error, the words). `go test -race ./...`, the minimal-environment `go test ./...`, Windows and macOS vet, 48 files / 348 Vitest tests, build and Prettier passed. The Retry now button was not exercised with a live Codex reconnect.

## Routines (2026-11-19)

- Routines ([Routines](architecture.md#routines)) send a message to a session, run a command, or run a command and hand its output to a session, once, daily (on chosen weekdays) or every N minutes (at least 5). The scheduler is a goroutine of its own beside the idle sweep; missed due times are skipped, and runs open when the workbench stopped end as failed at the next start.
- Go: `routine_test.go` (next due times for daily with and without weekdays, the same minute next week, intervals from their anchor, once ahead and passed; validation of what the page sends and its defaults; a command alone keeps stdout and stderr and its exit code, a failing command fails without sending, a silent command skips the agent, an overlapping run is skipped; a message goes out with its `[Routine: name]` line, a second run queues behind the running turn, the first run ends done with the turn and the queued one fails with its failed turn; a run due an hour ago is skipped and rescheduled; open runs end at restart; a once routine turns itself off; the output keeps its end and the hand-off fence outgrows backticks in the output). `go test -race ./...`, the minimal-environment `go test ./...`, Windows and macOS vet passed. Web: `routines/when.test.ts` (schedule wording, nearby times, form to routine and back, the transcript label); 49 files / 366 Vitest tests, typecheck, build and Prettier passed.
- Browser (isolated workbench with a synthetic Claude session and no agent CLIs on PATH, Playwright, light 1280 px and dark 390 px): the label on a routine's message in the transcript; **⋯ → Schedule message…** makes a routine for that session (every 5 minutes); Settings → Routines lists it with the next run; a command routine's **Run now** shows its run with exit 0 and stdout plus stderr under Output; **Edit** opens it with its values; the new-routine dialog fits a phone without sideways scrolling; no page errors. A message run with no `claude` on PATH ends failed with the exec error. A message answered by a live agent and the desktop notification were not exercised in the browser.

## Assistants (2026-11-19)

- Assistants ([Assistants](architecture.md#assistants)) are folders with an `assistant.toml` in one repository. Where the CLIs look was checked first: Claude Code 2.1.328 lists skills from `.claude/skills` in the session's folder and its parent, not `.agents/skills`; Codex 0.170 (`skills/list` on `app-server`) lists `.agents/skills` from the folder up to the git root, not `.claude/skills`; so each folder keeps `.agents/skills` and links `.claude/skills` to it. `codex features list` shows `default_mode_request_user_input` still under development and off, so Codex assistants ask for approval in their reply.
- Go: `assistant_test.go` (assistant.toml errors: missing name, unknown agent or topic mode, unknown key, two schedules, a non-day, a routine with nothing to do, two routines with one name; days by name and `every`; setting up keeps a file the user wrote, writes the shared files and `main`, links the skills, starts git, does not make `main` twice; a new assistant's folder from its name, refused without one or when it exists; file routines become routines of their assistant, keep id and the page's off switch across an edit, go when left out, stay while the file is broken, go without a root, cannot be saved from the page; a continuous assistant keeps its topic while used today or busy, starts a new one at rest after a turn filled 60% of the context, after 04:00, or by hand). `go test -race ./...`, the minimal-environment `go test ./...`, Windows and macOS vet passed. Web: `tree.test.ts` (assistant sessions listed apart, out of Projects, still in Active), `lib/assistants.test.ts`, routines to an assistant; 51 files / 370 Vitest tests, typecheck, build and Prettier passed.
- Browser (isolated workbench, scratch HOME without git identity or agent CLIs, Playwright, 1280 px and dark 390 px): Settings → Assistants → Set up made `~/assistants` with its shared files, `main` and two commits (the fallback identity); **New assistant** added `weekly-report` (Codex, a session per request); Settings → Routines lists main's two routines "from main/assistant.toml" with Run now but no Edit or Delete; the sidebar lists both assistants above Projects, a session started in `main` under it and not under Projects; opening the per-task assistant shows a new request with its agent and folder fixed and no sideways overflow on desktop or phone; a routine can be sent to an assistant. Through the API, opening `main` without a topic is fresh, a message without `claude` on PATH fails with the exec error, New topic on a per-task assistant and an unknown assistant are refused. A live agent's answer, the approval card from a procedure and a topic change after a real turn were not exercised.

## Background runs and ingest (2026-11-19)

- Background runs ([Background runs](architecture.md#moss-and-memory)) were checked against the real CLIs first, in a scratch repository. Claude Code 2.1.328 with `-p --permission-mode acceptEdits --allowedTools Read,Edit,Write,Glob,Grep` still ran `touch` through Bash: acceptEdits and the user's allow rules let it. Adding `--tools Read,Edit,Write,Glob,Grep` left it with no Bash, and its write to `../shared/wiki` through `--add-dir` worked. Codex 0.170 with `exec --ephemeral --sandbox workspace-write -C <folder> --add-dir <root> -o <file> -` wrote the same file, could not reach the network (curl failed to resolve), and put its last message in the `-o` file.
- Go: `ingest_test.go` covers:
  - What the record keeps: Claude and Codex turns, a tool call as one line, an image as `[image]`; tool results, subagent lines and compact summaries left out; a record that starts at a later turn.
  - Redaction: API keys, GitHub, Slack, AWS and Google tokens, JWTs, bearer headers, private keys, a password in a URL, secret-named assignments. Ordinary text that uses the same words is left alone.
  - An ingest from a Claude transcript in a git repository:
    - the record has the secret removed, is committed apart from the run's changes, and the run's own commit is `ingest: <title>`;
    - the next ingest with nothing new does nothing;
    - Undo removes the page and keeps the record, and undoing twice is refused;
    - a new turn is recorded alone;
    - a failed run leaves the progress where it was, and Retry from the same record moves it on.
  - No ingest for an assistant without the wiki, or outside the repository.
  - A background routine: the command's output reaches the prompt, the run ends done with the summary and a notification, and the change commits `mail/state/inbox.md`. `background` without a message is refused.
  - The topic follows a session's move to its native id.
  - `waitUntil` waits for the progress itself: a check right after "done" raced once under `-race`.
  - Without a git identity, a revert once failed half done. Git is now asked for an identity first.
- `go test -race ./...`, the minimal-environment `go test ./...`, Windows and macOS vet passed. Web: 51 files / 372 Vitest tests (`lib/assistants.test.ts`: change text, a conversation's latest ingest), typecheck, build and Prettier passed.
- Browser (isolated workbench, scratch HOME without a git identity, a stand-in `claude` script on PATH that writes `state/inbox.md` and prints a `Summary:` line, Playwright, 1280 px and dark 390 px):
  - A `background = true` routine in `mail/assistant.toml` reads "In the background, as mail". Run now finished, with commits "chore: keep changes made before Sort mail" and "routine: Sort mail".
  - Settings → Assistants → Recent changes shows the change with its summary and file, and Undo made `Revert "routine: Sort mail"`.
  - A Claude transcript in `main` was set as its topic, and New topic ingested it. `raw/sessions/2026-11-19-00000001-1.md` has `token=[redacted]`, and the change is `ingest done`.
  - The conversation shows "Memory updated: … · 1 file · Undo" above the composer, and Undo turns it into "Memory update undone".
  - No page errors, and no sideways overflow on desktop or phone.
- Not exercised: an ingest by a real agent, and a session that goes to sleep after idling.

## Agents' commands (2026-11-19)

- Agents' commands ([Routines](architecture.md#routines)) were tested in Go.
  - `local_agent_test.go`:
    - Refused: another computer, no token, a wrong token, the stop token, a `Cf-Connecting-Ip`, `X-Forwarded-For` or `Origin` header. The token file is mode 0600.
    - Agent routines: 10-minute intervals, empty messages, `this` outside a session and unknown targets are refused. `this` resolves to the session, to a continuous assistant from its folder, and to the task's session in a per-task one. Each routine is marked `agent:<session>` and has no command. The 21st routine switched on for a session is refused while another session still has room. `rm` removes an agent's routine but not the user's.
    - `assistant send` reaches the ongoing topic as `[From another session: Main: Today]`.
    - The engine environment carries the three variables.
  - `cmd/agent-workbench/agents_test.go`, against a stub workbench:
    - `routine add` sends the caller, schedule, target and message with the token, and prints the result. `--in 2h` becomes a time two hours on.
    - Bad `--in` values and stray arguments are refused, and flags may follow the arguments.
    - `assistant send` and `routine rm` call their paths. With no workbench running, the command says so.
- Isolated workbench (scratch HOME and data directory, a stand-in `claude` that records its environment):
  - From a terminal, `--to this` was refused outside a session, and `--every 5m` was refused.
  - `routine add --daily 09:00 --days mon,fri --to main` listed "Mon, Fri at 09:00 to the assistant main, next 2026-11-20 09:00; by agent:cli".
  - `rm` removed it and refused main's file routine. A request with the tunnel header, and one without the token, got 403.
  - `assistant send main` started an engine whose environment had `AGENT_WORKBENCH_BIN`, `_DATA_DIR` and `_SESSION`.
- Not exercised: a live agent running the command from inside its session.

## Mail triage template (2026-11-19)

- `tools/test_fetch.py` (run as `python3` and `uv run`, Python 3.12, 8 tests):
  - A multipart mail with an encoded sender and subject, an HTML body (a script left out, entities decoded) and a PDF attachment, which is listed by name and not saved.
  - A long body is cut, and the file id is stable.
  - Saving keeps a file that is already there, and pruning removes days older than 30 but no other folders.
  - IMAP dates use English months.
  - A secret readable by others, or missing, is refused.
  - A config still holding `example.com` is refused.
  - Against a fake IMAP server, the main loop selects the folder read-only and fetches with `BODY.PEEK[]`. It prints "2 new mail:" with each mail's file. A second run, which finds the same mail under another UID, prints nothing.
- Go: `TestMailAssistantStartsFromItsTemplate`
  - An unknown template is refused.
  - The mail template writes its files, with the skill in `.agents/skills/`, and the rendered `AGENTS.md` has no template marks left.
  - It is per-task whatever was chosen.
  - Its "Check mail" routine runs `uv run tools/fetch.py` every 30 minutes in the background, and is off.
  - It runs the script's tests in the new folder.
- Browser (isolated workbench, Playwright):
  - **Start from: Mail triage** fills in the name "Mail", hides the topic choice and explains the setup.
  - **Create** lists it, and Settings → Routines shows "Check mail · Off · Every 30 minutes · uv run tools/fetch.py · In the background, as mail".
  - Before it is set up, `uv run tools/fetch.py` exits 1 with "config.toml: set host (see AGENTS.md, Setting up)".
  - No page errors.
- Not exercised: a real mailbox.

## Set up on first use, Moss, agents per assistant (2026-11-19)

- Go:
  - Setup with no fields:
    - With no CLI on PATH, it says to install one.
    - With only a stand-in `codex`, it chooses Codex and makes `~/assistants` under a scratch HOME.
    - The personal assistant is named Moss, its procedure names itself from `assistant.toml`, and the create-assistant skill is at the root.
    - A two-line name is refused.
  - Rename and agent switch:
    - Renaming `main` to "Mo" changes one line, and the routines keep their names.
    - A rename keeps the topic; switching to Codex starts a new one.
    - A bad agent, a two-line name, a name over 60 characters and an unknown assistant are refused.
    - A file without a top-level `name` line is refused, not broken. CRLF files keep their line ends.
    - Commits are "main: rename to Mo" and "main: switch to codex".
  - Older repositories: a repository without the skill gets it with one commit, the user's own `AGENTS.md` is left alone, and a second run commits nothing.
  - `AgentNewAssistant`: per-task by default; an existing folder is refused; `mail` works.
  - The CLI's `assistant new` sends its flags and refuses a stray argument.
- Web: `lib/assistants.test.ts` (the set-up event), 373 Vitest tests, typecheck, Prettier, build.
- Browser (isolated workbench, scratch HOME, only a stand-in `codex` on PATH, Playwright, 1280 px and dark 390 px):
  - The sidebar shows "Assistants · Moss · Set up", and the routine dialog offers "Set up assistants…".
  - The dialog reads "Meet Moss, your personal assistant" with Codex chosen. Set up and open Moss closed it and opened Moss's new topic with Codex in `…/assistants/main`.
  - Settings → Assistants renamed it to "Mo" and switched it to Claude, each one commit changing one line.
  - Against the same workbench, `assistant new --name "Weekly report"` made a Codex per-task assistant, and a second one into the same folder was refused.
  - No page errors, and no overflow on the phone.
- Not exercised: Moss making an assistant with a real agent.

## Assistants apart, quick start (2026-11-19)

- Web:
  - `tree.test.ts`: a running assistant session is listed under its assistant and not in Active.
  - `lib/assistants.test.ts`: the quick-start labels are distinct, short and include New assistant.
  - 374 Vitest tests, typecheck and Prettier passed.
- Go: setting up also writes the shared `help` skill. `go test ./...` passed.
- Browser (isolated workbench, Moss set up with an empty request, a Claude transcript in `main`, Playwright, 1280 px and dark 390 px):
  - Opening Moss shows its new topic with "Remind me · Schedule a routine · New assistant · Sort my mail · What can you do?". Remind me filled "Remind me in 2 hours to " and the row went away.
  - The Moss conversation, under Assistants only (no Active section), shows the same row above its empty composer. New assistant filled "I'd like an assistant for a job I keep doing: ".
  - No overflow and no page errors.

## Welcome, language, one template, backup (2026-11-19)

- Go:
  - `welcome_test.go`:
    - An unknown language is refused, and zh-Hant is stored and named in the root `AGENTS.md` (no template marks left).
    - Switching to English rewrites that line, and older rules get the line under their heading.
    - Setting up again does not make another main.
    - The welcome names the language, the assistants present, the quick starts, the clock button and new assistants, and offers no built-ins. The set-up message points to the create-assistant skill and never asks for a password. Both labels name their session.
    - The welcome reaches Moss's ongoing topic as `[Workbench: Welcome]` in English.
    - Commits are pushed to a bare remote: the first push with `-u`, then a new commit only at the next look (forced or after two minutes). A missing remote shows its error.
    - Backing up is refused when a remote exists.
  - A new assistant gets a `.gitignore` for `raw/`; main does not.
  - Minimal-environment `go test ./...`, `-race`, and Windows and macOS vet passed.
- Web: `routineLabel` with `[Workbench: Welcome]`; quick starts (Schedule a routine opens the dialog). 374 Vitest tests, typecheck, Prettier and build passed.
- Browser (isolated workbench, only a stand-in `codex`, Playwright):
  - The setup dialog's Language defaults to 简体中文, and 繁體中文 was kept.
  - The welcome could not start without a real agent, so the page opened Moss's new topic instead.
  - The sidebar's New routine button and Moss's "Schedule a routine" open the routine dialog aimed at Moss.
  - Settings → Assistants:
    - no template choice; Welcome on Moss's row;
    - Language switched to English, and the root rule followed;
    - Backup offers a private GitHub repository.
  - No page errors, and no overflow on the phone.
- Not exercised: Moss's real welcome, the push under the systemd service, and Create private repository from the page. The user's own repository was made with `gh` by hand: private, pushed.
- Memory less often (same day): `TestMemoryIsUpdatedWhenAsked`:
  - Asking with no conversation is refused. Asking for Moss's topic updates the wiki once; asking again with nothing new does nothing.
  - A session going to sleep no longer starts an ingest.
  - Asking an assistant without the wiki is refused.
  - `go test -race`, Vitest and typecheck passed.
- Credentials check (same day):
  - `TestCredentialsAreRefusedAtCommit`:
    - Refused: a GitHub token in a file (the hook does not print it), a `*token*.json` file, a URL with a password, and the workbench's own commit of the token.
    - Passes: the commit with `ASSISTANTS_ALLOW_SECRETS=1`, and ordinary text naming the secrets folder. A hook of the user's own is kept.
  - The user's repository:
    - A scan of its tree and full history found nothing.
    - The hook and `.gitignore` lines were installed.
    - Calendar's private iCal address moved to a secret file, and `caldav_url` with a user or password is refused.
    - Its first commit was refused for a test's fake `me:password@` URL; the test now builds it from parts.
- Order, on/off, grouped menu (same day):
  - Go `TestAssistantsOrderAndTurningOff`:
    - Moss is first, then the dragged order, then the rest by folder. A bad folder in the order is refused.
    - Turning an assistant off writes `enabled = false` after its agent line. Its routine waits and cannot be run, and a message to it is refused.
    - Moss cannot be turned off. Turning back on works.
    - An assistant without an agent line gets the key before its first table.
  - Web: `moved()` tests; 375 Vitest tests and typecheck passed.
  - Browser (isolated workbench, Playwright):
    - Moss is first; a turned-off assistant shows under "Show 1 more (off)".
    - Dragging Code Reviewer onto Calendar moved it above. Native drag and drop did not start from the row's buttons, so dragging is now done with pointer events.
    - The menu offers Open, New routine for it, Move down and Turn off, but no Move up for the row just under Moss. Moss's menu has no move or turn off.
    - Turn on brings an assistant back, and Show more goes away.
    - The ⋯ menu shows "This conversation" (with its status) above "Workbench".
    - No page errors.

## An assistant explains itself (2026-11-19)

- Go `TestAssistantsDescribeThemselves`:
  - Moss gets its description, capabilities and examples in the setup language (zh-Hant) and is ready.
  - A new assistant is not ready and has no description.
  - Patching description, capabilities (blank items dropped), examples, ready and topics writes TOML strings and arrays, and keeps the comments.
  - A file without the keys gets them.
  - Refused, leaving the file as it was: a 201-character example, a two-line description, 13 capabilities.
  - The set-up message says to set `ready`.
- Web: `routinesOf`. 376 Vitest tests and typecheck passed.
- Browser (isolated workbench, only a stand-in `codex`, Playwright):
  - Opening the per-task "Weekly report" highlights only its row, which reads "set up". Its card shows "Not set up yet · Set up" and "No description yet".
  - The settings dialog saved a Chinese description, capabilities and examples. The card showed them at once: it now reads the live list, not the copy taken when it opened. Clicking an example filled the input.
  - Moss's card shows its 简体中文 description and capabilities, and only Moss is highlighted.
  - The row menu offers Open, New routine for it, Set up…, Settings…, Agent (Claude marked not installed and disabled, Codex) and Turn off.
  - No page errors.
- "Start fresh" (same day):
  - "New topic" is now "Start fresh", with a tooltip, in the ⋯ menu and the assistant menu. A fresh topic's screen says "A fresh conversation · picks up from …".
  - The card of a continuous assistant explains when fresh conversations start on their own.
  - Above the composer of an ongoing conversation past 40% of its context, a note offers Start fresh.
  - Typecheck and 376 Vitest tests passed.
- `requires` and sign-ins outside the conversation (same day):
  - `TestAssistantsSayWhatTheyNeed`: parses and patches `requires`, and `shared/tools/secret.py` is a shared file.
  - `test_secret.py`, run as `python3` and `uv run`, 3 tests: saves with mode 600 and checks; refuses a file others can read; never prints a value; refuses bad names, empty values and non-https pages.
  - Its fixture tripped the repository's credentials check, which refused the commit; it is built from parts now.
  - Vitest 376 passed, and typecheck passed.
- Reload instead of polling (same day): `TestAssistantFilesAreReadOnReloadOnly`. An edited name and a new assistant are not seen until `assistantsChanged()`, then both are. Tests that edit files now reload. The page reloads once when it loads. `go test`, Vitest (376) and typecheck passed.
- Loaded on demand (same day): the assistant card, settings, setup dialog, change list, routine dialog and Assistants tab are lazy chunks (3–8 KB each) that load when first shown; their data is per view and released when it closes.
- Routines by assistant (same day): `groupRoutines` test (Moss first and taking unlinked routines, then the assistants' order, a removed assistant last). In the browser, ⋯ → Routines opened the Routines tab, grouped as "Moss 2 / Weekly report 1", with no page errors.

## Moss ships and comes back (2026-11-20)

- `TestMossFollowsNewVersionsAndKeepsUserChanges`:
  - Setting up writes Moss's procedure from `moss/AGENTS.md` and records all six digests.
  - A newer version replaces an unchanged file, and keeps and offers a changed one.
  - Keep mine stops the offer for that version; Use the new version writes it.
- `TestMossExportsOnlyItsDefinition`:
  - Nothing is copied while the files match.
  - A learned line in Moss's procedure is copied to `moss/AGENTS.md`, while `state/` stays home.
  - The language rule goes back to `{{.LanguageLine}}`.
  - A token in a skill stops the export, and a folder that is not a checkout is refused.
- The user's Moss procedure equals the shipped one, so upgrading offers nothing.
- Quick starts in one line (2026-11-20): Moss gets a "summarize this and add it to the wiki" example in all three languages. The quick start rows (the card's Try, and above the composer) stay on one line and scroll sideways, by swipe or by wheel, with faded edges. In the browser at 1280 px and 390 px, the row was 30/38 px high, scrollable and scrolled, with no page overflow and no errors.
- Cron routines (2026-11-20): `TestCronRoutines`. `0 9 1 * *` next runs at 09:00 on the 1st. `@weekly` falls on a Sunday at 00:00. Refused: every minute, every 3 minutes, a bad field, nonsense, and an empty expression. Every 5 minutes in working hours is accepted. It works in `assistant.toml`, where it is refused alongside another schedule. An agent's 5-minute cron is refused and its monthly one accepted. Web: `describeWhen` and `routineOf`/`draftOf` for cron. Parser: `robfig/cron/v3` (standard 5 fields and descriptors).
- Assistants' session settings (2026-11-20): `TestAssistantOptions`. Without a table an assistant uses Settings → Agents. `PATCH` writes `[options.claude]` and `[options.codex]` before the comment that introduces the routines, keeping the routines. Its table goes over the saved defaults key by key. A new table replaces the old one, and an empty table removes it. Refused: a quote in a value, an unknown agent and an unknown key. With no tables, a table goes at the end. Background runs get only `--model`/`--effort` (Codex `-m`/`-c model_reasoning_effort`).
  In the browser (an isolated instance, Playwright, the real Claude and Codex lists):
  - A new request to an assistant showed the Model, Effort, Mode and Permissions pills. Picking Sonnet 5.5 offered **Save as Report's default**, which wrote `[options.claude] model = "sonnet"`.
  - The request carried the chosen options.
  - In its Settings, picking Codex showed Codex's models. Setting the effort to low and saving wrote `[options.codex]` after the Claude table.
  - At 390 px in dark mode the page did not scroll sideways, and there were no page errors.
- Moss's icon (2026-11-20): `pixel.test.tsx` checks that both 16×16 drawings keep their ink within the middle 14×14, that both 32×32 drawings are square, that each screen shows its agent, and the labels and sizes (16 → 16-pixel grid; 64 → 32-pixel grid at 2×). In the browser, on an isolated instance in light and dark: Moss's sidebar row and its 64-pixel card showed the box camera with Claude's screen, and there were no page errors. Later the same day every assistant took the icon (its agent on the screen); typecheck and Vitest (379) passed.
- Approval before outside content reaches an agent, and background runs kept to their own files (2026-11-23): automated checks only so far.
  - `routine_approve_test.go`: a background run that changed its own `state/` and `drafts/` and also `tools/fetch.py`, another assistant's `AGENTS.md`, a new skill, the shared wiki (for a non-wiki assistant) and a deleted `assistant.toml` had only its own files committed; the rest was restored or removed, the change and its run failed naming them, and `git status` was clean. `writeAllowed` cases for a mail assistant and Moss.
  - A routine with `approve` left two runs `waiting` (notify on, no agent run); `Routines()` listed them oldest first with the preview's full path; dismiss skipped one, a second answer and an answer through another routine were refused; approve sent the message with the output to one background run, once. A waiting run outlasted 55 newer runs in pruning and went after a month. `approve` without a command or message, `preview` without `approve`, and previews outside the folder were refused.
  - `go test -race ./...`, `GOOS=windows go vet ./...`, `GOOS=darwin go vet ./...`; web typecheck, Vitest (390, with waiting and dismissed runs in the heartbeat) and Prettier check; `npm run build`.
  - Not yet checked in a browser: the home card's Preview / Approve / Dismiss and the waiting notification.
- Run now says what a click did (2026-11-24): `RunNowButton.test.ts` covers the note for a started and a skipped run; Vitest, Prettier check and `npm run build` passed. In the browser (an isolated instance on a loopback port with its own data directory and home, Playwright, light 1280 px and dark 390 px): in Settings → Routines a `sleep 3; echo hi` routine's **Run now** showed "Started"; a second click while it ran showed "Skipped: the previous run is still running" in red; the note was gone after 4 s; no sideways overflow and no page errors. Screenshots inspected. The same button in an assistant's Settings was not exercised in the browser.
- Messages from other sessions and subagents as Markdown (2026-11-25): Vitest (397) covers a session's message, a subagent's report from `handbackReportText`, and the same report taken out of an `<agent-message>` without origin metadata (preamble dropped, indent restored); `TestClaudeHistoryShowsPeerMessages` checks that a meta record with `origin.kind = "peer"` is listed in history while other meta records stay hidden. `go test -race ./...`, Prettier check and `npm run build` passed. In the browser (an isolated instance on a loopback port with its own data directory and home, a synthetic Claude transcript, no claude or codex on PATH, Playwright, light 1280 px and dark 390 px): after loading history, the subagent report shows a heading, a nested list and a code block under "subagent · From subagent general-purpose" with no hand-back preamble; the session message shows a numbered list and bold text under "session · From another session …"; no sideways overflow and no page errors. Screenshots inspected. A live engine's stream was not exercised.
- Diagrams on a page older than the workbench (2026-11-25): the reported "Diagram could not be drawn: expected expression, got '<'" was not a diagram error. Mermaid 12.2.0 drew the same flowchart, alone and in a reply. A page loaded before an update asked for the flowchart part of the library by its old name, and the server answered with the app page (200, `text/javascript`), which Firefox read as a script. Now a missing `/assets/*` file is a 404 (`TestMissingAssetIsNotFound`; other paths still get the app), and a library part that cannot load says "the workbench was updated since this page loaded" with **Reload** and is tried again next time (`isLoadError` cases for Firefox, Chrome and Safari wording). Mermaid was upgraded to 12.3.0. Vitest (398), `go test -race ./...`, Prettier check and `npm run build` passed. In the browser (an isolated instance, Playwright, the 120-line flowchart in a reply): 12.3.0 drew it in light and dark with no error line and no page errors; with its flowchart part answering 404 the reply kept the source and showed the message with Reload; after Reload it drew. Screenshot inspected. Firefox and Safari were not tried.
- Side chat in the right panel (2026-11-25): Vitest (401) adds the side chat's own width and the remembered open side chats (`layout/widths.test.ts`); typecheck, Prettier and `npm run build` passed. Found on the way: the side chat panel, mounted with `role="dialog"` while any session was open, made the conversation's Esc handler step aside, so Esc no longer interrupted a turn; it is now a complementary region (seen from the code and from no `[role=dialog]` on the page; a running turn was not interrupted in the browser).
  Isolated instance (loopback port, own data directory and home, two seeded Claude sessions, side chat endpoints answered by Playwright with a read-only side chat whose answer has a heading, a table, a list and a Mermaid flowchart), light 1280×900 and dark 390×844:
  - Desktop: the side chat took the right column beside the conversation (480px), the Outputs hid, and the buttons' pressed state followed. Its Markdown and the diagram were drawn. Dragging widened it to 572px (the conversation keeps 420px). Esc with focus in it hid it and the Outputs came back. A file link in the conversation switched to the Outputs. After a reload the side chat was open again at 572px. Hide Outputs left no right column.
  - Phone: the side chat and the Outputs are the same drawer under the header (351px); opening the sessions drawer closed the side chat.
  - No sideways scroll and no page errors. Screenshots were inspected. A live side answer (Esc stopping it) was not exercised.
- Runs waiting for approval show where you look (2026-11-25): the mail assistant's waiting runs notified only while the page was in the background with notifications on, and showed only on its own page. `routines/waiting.test.ts` counts waiting runs by assistant. On the isolated instance, a per-task assistant whose command routine has `approve = true`, run once with Run now: the tab title read "(1) …", the assistant's row showed the bell and 1, the Assistants heading "1 needs you"; in its session a line "Check mail: 1 run waits for your approval." with **Review** opened its card with Approve; after Dismiss the line, the row's count and the title count were gone.
- A subagent's report taken in mid-turn shows as Markdown (2026-11-26): Claude records a report that arrives while a turn runs as a `queued_command` attachment whose prompt is the bare `<agent-message>` and whose origin is inside the attachment; history dropped that origin, so the page showed the raw message. History now keeps it, and the page also recognizes a bare `<agent-message>`. Go (`TestClaudeHistoryShowsPeerMessages`) and Vitest (401) cover both; `go test -race ./...` passed. On an isolated instance with a copy of the affected transcript, `GET /api/history` carried `origin.kind: "peer"` and a browser showed "From subagent general-purpose" with the report as Markdown and no raw tag (screenshot inspected).
- Claude records read in one place (2026-11-27): `TestClaudeRecordsReadAliveAsInHistory` reads eight cases in `internal/workbench/testdata/claude` (reports taken mid-turn, between turns and without origin; task notifications mid-turn, between turns and a plugin's plain notice; another session's message; a steered message) against their `view.json`, and checks live shows the same reports under the same keys; `web/src/transcript/records.test.ts` renders the same files and checks a live report is replaced by the turn's record. `go test -race ./...` and Vitest (409) passed. With real data on an isolated instance: replaying two sessions' stored live events through `claudeView` gave four reports, each found once under the same key in the full history of copies of their transcripts (33 and over 500 records, paged); history had no raw `<agent-message>` or `<task-notification>` user record left, 154 task notifications (unique keys after a resumed subagent's repeated ones were found sharing a task id) and 63 peer messages. Browser screenshots (inspected): the report as a Markdown card, plugin notices and task lines in place, no raw tags. A real CLI run with a subagent was not done.
- A preview's links open the files beside it (2026-11-27): `TestRoutinePreviewOpensOnlyMarkdownBesideIt` reads a mail's file next to `raw/mail/preview.md`, answers 404 for a file pruned since, and refuses `../../config.md`, an absolute path, a link out of the repository, a link to the assistant's own files, a `.txt`, a folder, an empty path and a `..` spelled through a subfolder; `AssistantHome.test.tsx` checks `previewFilePath` sends only relative `.md` paths. `go test -race ./...`, `GOOS=windows go vet ./...`, `GOOS=darwin go vet ./...`, typecheck and Vitest (410) passed; Prettier check flagged only `RoutinesTab.tsx`, not touched here. Isolated instance (loopback port, own data directory and home, a fake mail assistant with two fake mails, Playwright, light 1280×900 and dark 390×844): after Run now, Preview showed the list; **open** showed the mail in place as plain text with no link or image from its body and **Back to the list**; back restored the list; an `open` to `../../config.md` showed "a preview opens only .md files in its own folder"; a link to an absolute path did nothing; Approve stayed available; no sideways overflow and no page errors. Screenshots inspected. Real mail was not used.
- An assistant's routine work takes turns; background runs keep to their own files (2026-11-27):
  - Go:
    - `lane_test.go`: approving three waiting runs sends one hand-off with three `--- run of` parts, and the others end `merged`, unnotified. A second approve is refused; dismissing all sends nothing.
    - A second routine of the same per-task assistant, and two more runs of the first, are `held` while the first's session works; the card's data names what they wait for and its session. Another assistant's routine is not held. When the turn ends the oldest held run goes alone; next the two checks go as one.
    - Held runs outlast per-routine pruning and a restart, and go on the next scheduler tick. A run whose message waits in a paused queue keeps the lane. A sent run whose session no longer has it is let go after `laneQuiet`, not before.
    - Start now sends a held run beside the holder, once; Dismiss drops it. A memory update (`holdLane`) waits for a routine's session and holds back routine work while it runs. `joinOutputs` keeps every run's share within `routineHandOffMax`.
    - `TestBackgroundRunLeavesOthersWorkAlone`: a background Claude commits only its own `state/inbox.md`. Its writes to `tools/fetch.py` (over the user's uncommitted edit, which comes back) and to a new skill are undone. A session's edit to `main/AGENTS.md` and a new `notes/` file made during the run stay uncommitted. The user's earlier note in `state/` is committed on its own first. Undo refuses while the run's file has an uncommitted edit, then reverts only its file.
    - `TestCodexBackgroundRunChangesOnlyItsOwnFiles` keeps the old whole-repository behaviour for Codex. `TestClaudeStreamNamesWhatItWrote` reads Edit/Write paths and the answer from stream-json arriving in pieces.
    - `go test -race ./...` passed, and the lane tests passed `-count=10`. `GOOS=windows go vet ./...` and `GOOS=darwin go vet ./...` passed.
  - Web: Vitest passed (`lane.test.ts`: held and merged wording and kinds; `AssistantHome.test.tsx`: HeldCard), as did typecheck and Prettier check.
  - Isolated instance: loopback port, its own data directory and home, a fake assistant repository, and a stand-in `claude` on PATH that answers background runs after 40 s with a stream-json Write record and fails sessions. No real agent was run. Playwright, light 1280×900 and dark 390×844.
    - Three Check mail runs waited. **Approve** made one background run whose prompt held all three outputs; the other two ended `merged`.
    - During that run, two Daily summary runs showed "2 runs wait for its turn, after Check mail … as one message" with Start now and Dismiss. Meanwhile `notes/README.md` was edited and `notes/draft.md` added.
    - After the run, its commit held only `mail/state/inbox.md`; the `notes/` changes were still uncommitted. The two Daily summary runs went as one (one `merged`).
    - Dismiss took one held run off the card; Start now sent the other at once.
    - No sideways overflow and no page errors. Screenshots inspected.
  - Not exercised: a real Claude conversation holding the lane while it asks questions; Codex.
- Every long session list in the sidebar folds the same way (2026-11-28): `limit.tsx` holds the rule. Lists show their newest five, Show more adds 15, Show less folds back, the open session stays listed, and a search shows every match. It covers a project's entries, an assistant's sessions (which a search now also opens in full), a session's subsessions, a project's related sessions and the Other groups. Before, these were 6/+15, 12 with no more, all, all and 8/+20 with no Show less. Pinned and Active are not folded.
  - Vitest (`limit.test.tsx`): the count, the open session and a subsession's parent kept past the limit, everything while searching, and the Show more / Show less wording and indent. Vitest (425), typecheck and Prettier check passed.
  - Isolated instance: loopback port, its own data directory and home, synthetic Claude transcripts for 8 sessions of a project under `/dev/shm` and 7 in a temporary folder, no agent on PATH. Playwright, light 1280×900 and dark 390×844.
    - The project listed 5 with "Show 3 more", then 8 with "Show less".
    - With the oldest session open, Show less left 6: the open one stayed listed.
    - The Temporary group listed 5 with "Show 2 more".
    - Searching "Proj task" listed all 8 with no fold buttons.
    - No sideways overflow and no page errors. Screenshots inspected.
  - Not exercised in the browser: subsessions and an assistant's rows (no synthetic subagents or assistants repository); unit tests cover them.
- Claude's 5h, weekly and context figures show again (2026-11-28):
  - Cause, from the installed service: `get_usage` alternated between `rate_limits.limits` and only `five_hour`/`seven_day`, and the page read only `limits`. Claude's context was read only with `get_context_usage` while the session was idle and its telemetry was asked for, and a turn's result saved an empty context over the last one. Many Claude sessions had none saved.
  - Vitest (`quota.test.ts`): the reply with only `five_hour` and `seven_day` gives 5h and Weekly. Go (`TestClaudeContextFollowsReplies`, `TestClaudeResultKeepsSavedContext`): the context follows each main-conversation reply (input plus cache read and write), not a subagent's; the window comes from the result's `modelUsage`, or the last one saved; a result without a figure keeps the saved one.
  - `go test -race ./...` (353) and Vitest (426) passed, and Prettier check. The broken state was seen in the browser on the installed service before the fix; after install, see the release report.
  - v0.7.21 installed: the page showed 5h 97% left and Weekly 27% left again. A session another client runs (Claude in a terminal) still read "Context unavailable": its transcript names the context used (149k) but not the window.
  - v0.7.22: a result's window and `get_context_usage`'s `maxTokens` are kept by model and fill in a context without a window; a saved window is kept only for the same model; the CLI's own replies (`<synthetic>`, zero usage) do not set the context. Go: `TestClaudeContextTakesTheModelsLastWindow`, `TestClaudeContextKeepsOnlyTheSameModelsWindow`, and the synthetic case in `TestClaudeContextFollowsReplies`. `go test -race ./...` (355) and Vitest (426) passed.
- An assistant's card says where what waits comes from and what runs; its row shows runs under way (2026-11-28):
  - Vitest (453): `waiting.test.ts` (runs under way by assistant, a background run without a session too, not counted as waiting), `when.test.ts` (`Running · 2 min`, held runs are not under way, `whereRuns`), `AssistantHome.test.tsx` (a session named by its routine, else by itself, with how long ago; the Waiting for you count; Running now with Open or Runs, empty when nothing runs), `waitingFor.test.ts` (rows carry their runs under way). Prettier and build passed. No Go change.
  - Isolated instance: loopback port, its own data directory and home, a stand-in `claude`, a Mail assistant with a 45-second command routine and an approval routine, both run with Run now.
    - While they ran: the row showed a pulse with "2" (hover: each routine, where and how long), the card listed both under Running now with Runs, and both routine lines said "Running · 4 s". The second command waited for the first (assistants' commands run one at a time, `as.bg`), and said running meanwhile, as the server does.
    - After: the pulse left, the row showed the bell with 1, and the card showed Waiting for you 1 with the approval card; the lines went back to "Next …".
    - 390 px wide: no sideways overflow; no page errors. Screenshots inspected.
  - Not exercised in the browser: a session that needs the user (needs a real agent); unit tests cover its row.
- Install and restart from Settings → About (2026-11-28):
  - Go (372 passed with `-race`; `GOOS=windows` and `GOOS=darwin go vet ./...` passed):
    - `cmd/agent-workbench/update_test.go`: each platform's archive name; checksums.txt read, a missing or malformed line refused; only the program taken from a tar.gz or zip's top level (`../`, nested and other files left); `.previous` beside the program; install for the same instance with the service's extra variables.
    - `update_linux_test.go`, with stand-in programs and a stand-in GitHub: the new release installed and the previous program kept; a failed install puts the previous program back (`rolled-back`); a checksum mismatch or a program of another version changes nothing; a workbench not installed, or a package manager's, is refused; another copy than the one the workbench runs is not replaced; the service's environment is taken when started with another; the newest is left alone.
    - `internal/workbench/update_test.go`: version comparison (with and without v, builds past a tag, dev); POST /api/update starts once (409 while one runs, unless it said nothing for ten minutes), refuses another release than the newest (asked afresh), the newest, a blocked install with its reason, a development build and another site's request; About carries whether it can and the last update.
  - Vitest (456): `update.test.ts` (the sessions a restart touches, what it does to them by engine mode, the last update in words).
  - Linux end to end: a stand-in GitHub on loopback (the release address set at build time with `-X`), and a workbench installed as its own instance (`agent-workbench-17997`: its own home, data directory and port; its unit in the user's systemd folder, removed afterwards with `uninstall`). In a browser, Settings → About → Check for updates → Install and restart:
    - v0.7.90 → 0.7.91 (a release build's version, without v): "Updated from v0.7.90 to v0.7.91." in about 4 s; the unit restarted on the new program; `agent-workbench.previous` kept; then "You have the latest release."
    - A release whose checksum does not match: "failed: … does not match its checksum", nothing changed.
    - A release whose program fails to install: "v0.7.93 did not start (exit status 1), so v0.7.90 was put back", and v0.7.90 served again.
    - Found and fixed on the way: the update, started by `systemd-run` with PATH and HOME only, did not find a unit under another `XDG_CONFIG_HOME` (it now takes the service's environment first); a release published between the check and the click made the server and the update disagree (the click now asks afresh); after an update the old "is available" stayed; a release build (0.7.91) was called a development build and had no release notes link.
    - No page errors. Screenshots inspected. The production workbench was not touched.
  - Not exercised: the confirmation over running sessions in a browser (unit tests cover its wording); macOS and Windows (unit tests, cross-platform vet, and the release's CI tests).
- A routine's reply is a report, shown until seen (2026-11-28):
  - Go (375 passed with `-race`; also with PATH=/usr/bin:/bin and no agents; `GOOS=windows` and `GOOS=darwin go vet ./...` passed): `report_test.go` (`reportOf`: the mark as the last line only, in bold, code or with a period, the reply cut at 8 KiB on a character boundary; a quiet reply kept but not listed and not notifying; a newer report replaces an unseen older one, which stops notifying; `SeeReports` empties the list; the message ends with the note; Codex's last `agentMessage` of a turn), `routine_test.go` (a Codex turn's last message becomes the run's report and notifies).
  - Vitest (461): `waiting.test.ts` (reports by assistant, counted in the total), `waitingFor.test.ts` ("1 question, 1 report"), `AssistantHome.test.tsx` (the reply rendered as Markdown with Open and Dismiss; no Open without a session), `when.test.ts` (the note to the agent left out of the transcript's routine label).
  - Isolated instance: loopback port, its own data directory and home, a stand-in `claude` (stream-json handshake; a reply with a list for "Daily check", one ending with `[Nothing for you]` for "Quiet check"), Moss set up through the API and a per-task Mail assistant, routines run with Run now. Playwright, 1280×900 light and 390×844 dark.
    - Quiet check: run done, report kept for the run list, nothing listed, no notification flag. Daily check: `forYou` and `notify`, listed as the routine's `report`.
    - With the page on Mail's new request: Moss's row showed the bell with 1 (hover: "Waiting for you: 1 report"), the Assistants heading "1 needs you", the tab title "(1) Agent Workbench". Opening Moss's conversation cleared all three.
    - Mail's card showed **Waiting for you 1** with the reply rendered (bold, list), **Open** and **Dismiss**; Dismiss cleared the card, the bell and the title.
    - Found and fixed on the way: the report counted as seen while an assistant's new request covered the conversation it went to (the page still had that session active).
    - 390 px wide: no sideways overflow; no page errors. Screenshots inspected.
  - Not exercised: a real agent following the note (the stand-in's replies are fixed), desktop notifications in a browser in the background (their text comes from the same report).
- An icon for each assistant, with its agent as a badge (2026-11-28):
  - Drawings: eleven new pixel icons drawn from simple shapes by a script (16×16 and 32×32), checked by eye enlarged on light and dark backgrounds; the camera keeps Moss's drawing with a red lens.
  - Go (378 passed with `-race`): `assistant_icon_test.go`: `icon` accepts drawings and plain `.png` names, refuses paths, other types and unknown names (and so does `assistant.toml`); choosing a drawing writes and commits the line; an upload must be a 128×128 PNG of at most 512 KB and is committed with its line; uploading again commits only the image; GET serves it as `image/png` with `nosniff`, and refuses a named file that is not such a PNG; a named file that is missing shows the camera; removing deletes it and goes back to the camera.
  - Vitest (465): every drawing is 16×16 and 32×32 in its palette, the sidebar's within the middle rows; the icon names the assistant and its agent, with the mark from 48 pixels and a dot below, none where turned off; an uploaded image's address; the camera by default; the centred square of a picture.
  - Isolated instance (its own port, data directory and home, stand-in agents, seven assistants with different drawings and both agents): the sidebar told them apart, in light and dark; the card showed the drawing with Claude's mark. In Settings: choosing Alerts, then uploading a 400×300 photo whose sides were red showed the photo in the preview and the sidebar at once; the stored image was a 128×128 PNG without the red sides; switching to Codex changed the badge; Remove upload went back to the camera; choosing Mail and Save showed the envelope. Each change was one commit in the assistants' repository. 390 px wide: the settings dialog without sideways overflow. No page errors. Screenshots inspected.
- The camera without the agent on its screen (2026-11-28): Vitest (465) checks the camera is the same drawing for Claude and Codex, without the Claude colour. Isolated instance: Moss (Claude) and another assistant on Codex with the camera showed the same blank-screened camera, told apart by the badge only, in light and dark. No page errors. Screenshots inspected.
- Codex subagents in the background tray, with Claude's (2026-11-28):
  - Cause: Claude reports subagents as background tasks; Codex runs each as a thread of its own, which the workbench tracked only for the sidebar (`r.children`, `childBusy`), never as a task.
  - Go: `TestCodexSubagentIsListedAsBackgroundWork`: a started subagent becomes a running agent row named from its path and model, with its session; its thread's items set its progress; its turn's end sets how it ended and the first line of its reply, without a notice line; a new turn brings the same row back; the terminal poll leaves it; Stop sends `turn/interrupt` on its thread and turn, then steers the session's turn; an interrupted turn shows stopped; a late item after the row was cleared brings no row back. `TestClaudeSubagentTaskNamesItsSession`. Existing background tests unchanged and passing.
  - Vitest: Codex agent rows read as Claude's; Stop only where it can stop.
  - Real Codex (codex-cli 0.170.0; an isolated instance with its own port and data directory, a temporary folder; three short runs): a subagent told to run `sleep 60` showed in the tray as "slow check · gpt-6.2-sol" with its command as progress, Open and Stop. Stop interrupted it in about 7 seconds. In the first run the session's turn kept waiting for it (Codex's `wait` is not told), which led to telling the session; in the next run it replied "slow_check 已被停止，未返回输出。" and ended its turn. In the first fixed run, the subagent's command ending after the interrupt brought back an empty "agent" row; only a turn makes a row now, and the last run showed no row and "Idle" 70 seconds later. Open showed the subagent's own conversation with its command and "Interrupted by user". No page errors. Screenshots inspected. The sessions were stopped and the instance removed.
- Assistants install from catalogs; definition and data apart (phase 1, 2026-11-28):
  - Go: `defs_test.go` (what is definition, data, generated, caches; `settings.toml` over `assistant.toml`: keys set win, routines by name, empty tables not written, no file when nothing is set, unknown keys and agents refused); `catalog_test.go` with a local catalog repository (listing; refusing an agent its author did not name; install: definition, `config.toml` from the example, settings, state, links for both agents, execute bits, not the catalog's state; the lock; only data and the lock committed; a changed definition file committed and leaving again when put back; missing files restored at start; a clone set up elsewhere restored and clean; installing over a folder refused; the Codex warning); the migration (dry run, refused with uncommitted changes, settings moved, matching files leaving the repository, changed ones kept, a file taken from the catalog, Moss left alone, not bound twice). Existing tests updated where settings now go to `settings.toml`. `go test -race ./...` passed.
  - Vitest: catalog names and agents offered.
  - Isolated instances with a local clone of the restructured catalog:
    - A copy of the real repository of assistants: the dry run listed per assistant what matches, what stays and which settings move (it showed `__pycache__` files the published catalog held; the rule now leaves caches out, and the catalog was cleaned). Bound with five files taken from the catalog (paths and test data only): every assistant's ready, on/off, icon and agent, and all twelve routine switches, unchanged; no load errors; clean; 178 committed files became 107 (data, settings, the lock, and the two files with the owner's own content).
    - That copy cloned into another home: before the fix nothing came back (restore ran only at start, before assistants were set up); setting up now restores them; all seven loaded as before, nothing missing, clean, and the restored mail scripts' tests passed.
    - A fresh home: Browse listed six assistants with their icons and agents; Install for Codex showed the warnings and wrote only the owner's files to the repository; the settings dialog named its catalog and commit. No page errors. Screenshots inspected.
  - Not yet: the real repository bound, the catalog's new layout pushed, a real Codex run of an installed assistant.
  - v0.7.30's release stopped on Windows: a catalog's clone was named after its whole address, past Windows' path limit, and a test checked an execute bit Windows does not have. v0.7.31 names clones by their name and a digest of the address (`TestCatalogClonesHaveShortNames`), and the test accepts Windows' note in place of the skills link.
  - Real Codex (v0.7.30 build, an isolated instance on the published catalog): Mail and Release watch installed for Codex; Mail named its skills (`check-mail`, `daily-summary`) and the first step of its setting up; Release watch ran its routine's command (in a copy of its folder) and reported two new releases. Sessions stopped and the instance removed.
- Catalogs, phase 2, and the workbench's own commits (2026-11-29):
  - The workbench's commits had swept the assistants' work in progress into "chore: add shared files" and the like (seen in the real repository). `TestWorkbenchCommitsOnlyWhatItChanged`: a setting, the shared files at start, a file put back as the catalog has it, and an icon uploaded and removed each commit their own paths only; two assistants' uncommitted state stays uncommitted. On the way: naming a path the exclude file ignores stopped `git add` (now left out), `check-ignore -z` needs `--stdin` (lines now), and an uploaded or removed icon was not in its setting's commit.
  - `TestAssistantsFollowTheirCatalogWithTheirChanges`: no update without a new commit; a check changes nothing; a file unchanged here takes the catalog's; the user's line in a script and the catalog's change merge; the same line changed on both sides is a conflict that keeps the user's file, and the next time "theirs" takes the catalog's; a new file is added; a file deleted there is deleted here; a routine's command change and scripts are marked as running; files as the catalog has them leave the repository, merged and kept ones stay; the lock names the new commit; clean afterwards.
  - `TestAgentsInstallFromACatalog`: the local commands' API refuses without the agent token, lists, installs for Codex, checks for an update, refuses to install over a folder.
  - Vitest (470): the update panel's files, what runs, conflict choices and Ask Moss; a check when nothing is known.
  - `go test -race ./...`, `GOOS=windows` and `GOOS=darwin go vet ./...` passed.
- Review of the catalog work (f4b228e, 756769b and after; two reviewers, backend and page, 2026-11-29). Fixed with tests (`catalog_review_test.go` unless named):
  - A catalog or the lock naming `../` paths could write outside the folder: paths are checked (`safeRel`, `lockEntryValid`); clones and fetches take `--` before the address and give up on a stalled server.
  - A background run could change definition files as the catalog has them (not tracked, so not seen) for good: copied before the run and put back after it; for Claude only what the run wrote, so a session's edit meanwhile stays.
  - Deleting an installed assistant's folder brought it back from its catalog at start: it is uninstalled (the lock forgets it). Installing always writes `state/` and `log.md`, so a clone keeps the folder.
  - An icon changed on both sides went through `git merge-file`: binary files are conflicts. A script that only became runnable was not an update; modes are compared and set.
  - A file taken out of the index at start was not taken out of the commit (`TestStartUpCommitsWhatLeavesTheRepository` fails without the fix).
  - Choosing the default icon over the author's saved nothing: it saves `camera`.
  - Also: Claude's settings (hooks) and a skill's scripts are marked as running; the lock is changed under one lock; a commit is made again when a session committed meanwhile; an apply sends the commit that was shown (a moved catalog is refused).
  - Page: an older catalog's answer arriving last, choices kept after a check, "Update available" counting kept files, Ask Moss inside the radio group and sent twice, the file's name sent to Moss unquoted (now quoted as data), the dialog keeping old values after an update, a failed catalog list shown as nothing.
  - Not changed: an agent's options in `settings.toml` replace the author's whole table, as the settings form sends all of it.
  - `go test -race ./...` (394), Vitest (471), `GOOS=windows` and `GOOS=darwin go vet ./...`, Prettier and the build passed.
- The owner's additions beside an assistant's definition; Moss installs; Settings → Assistants folds away (2026-11-29):
  - Cause: the catalog's setup steps told agents to switch on in `assistant.toml`, and there was no place for the user's own rules, so personal details went into definition files (a real assistant's `assistant.toml` and a skill), which updates could then only merge.
  - Go (`defs_local_test.go`): `AGENTS.local.md` makes `CLAUDE.md` import it and `AGENTS.override.md` hold both, follows `AGENTS.md`, is not rewritten unchanged, goes away with the additions, and leaves hand-written files alone; in an installed assistant only the additions are committed (the override and the definition are not) and nothing is made outside the repository; `settings.toml` routines change the keys set (a new time replaces the author's), add the owner's own after the author's, ignore a switch for a removed routine and refuse an own routine without a time or a message or command; card text in settings; the page's card edits of an installed assistant leave its `assistant.toml`; an update with the owner's settings and additions is all fast-forward, with notes for their command and their routine of a name the catalog adds; Moss's card left as an earlier version wrote it becomes the current one, a changed one stays; Moss's procedure and the welcome tell of catalogs.
  - Vitest: the disclosure shows its title and note, opens as left, by force, and without storage; Moss's starts add Install an assistant and Schedule a routine to the card's; a browse request waits once.
  - Isolated instance (its own port, data directory and home, stand-in agents, a local clone of the changed catalog): Bilibili installed, `settings.toml` (ready, two routines, own examples) and `AGENTS.local.md` written: `CLAUDE.md` imported it after a restart, `AGENTS.override.md` was made, the repository clean with only `AGENTS.local.md`, `config.toml` and `settings.toml` of its definition-side files tracked; the page read ready, the examples and both routines.
  - Real agents (Claude Code and codex-cli, one question each, read-only): in a copy of that folder both answered the user's name from `AGENTS.local.md`. Under `/tmp/claude-1000/` Claude Code loaded no project files at all (it did in `~/assistants/bilibili` and in a folder under `~/.cache`), so the first check there said nothing; Codex answered there too.
  - Page (Playwright, light, dark, 390 px): the tab shows the two ways to add and short rows; a row unfolds the agent switch, folder, topics, routines and Rename; Moss's page has the Install an assistant start and Browse assistants, which opened Settings with the catalog unfolded and listed (six). The first build lost that request in a render React threw away (a lazy part suspending): the request is now looked at while rendering and taken once listing starts, forgotten after ten seconds. No sideways overflow; no page errors. Screenshots inspected.
  - Review (two reviewers, backend and page), fixed with tests:
    - A Codex background run could leave an `AGENTS.override.md` (excluded from git, so not undone, and kept as "hand-written"), which would replace the shared rules for every later Codex session; and an installed assistant's excluded `CLAUDE.md` likewise. Both are copied before a run and put back after it (`TestBackgroundRunsDoNotChangeAgentFiles`); `AGENTS.override.md` is now always the workbench's.
    - Agent files regenerated inside the run were undone as the run's and failed it: made before the "changes made before" commit, which takes the tracked `CLAUDE.md` files too; a session starting during a background run leaves them alone.
    - A routine the catalog removes, which the owner had changed, broke the assistant after the update: such changes are left unused, and the update says so; `approve = false` clears the author's preview; the note for a catalog routine of the owner's routine's name says the two are laid together; all notes, not the first.
    - `CLAUDE.md` with Windows line ends now takes the import; text with control characters writes back as valid TOML; Moss's card upgrade is written only when it reads back right, and committed only when it happened; an override of a missing `AGENTS.md` goes; files are replaced whole.
    - Page: an ask to browse no longer lists the catalog again on each fold or catalog switch, nor when Settings opens with it left unfolded (each fetch is a `git fetch`); the section keeps its spacing (no wrapper); a request no section took is taken at mount; backup unfolds when not pushed yet; row toggle, switch and Rename names for screen readers; the language note is visible.
    - Templates: the per-assistant template no longer says to switch on in `assistant.toml`.
    - `go test -race ./...` (402), Vitest (477), `GOOS=windows` and `GOOS=darwin go vet ./...`, Prettier, build; the page again: one fetch for Browse assistants, none on fold and unfold or on opening Settings.
- Agents ask and answer each other; "%" in the composer (2026-11-29):
  - Causes found: every hand-off was one-way; the receiver could not address the sender (a title, no session id); templates asked for replies with nowhere to go; a queued message read "Sent"; a receiver starting up outlasted the command's 30 seconds. Codex agents could not reach the workbench at all: in codex-cli 0.170's `workspace-write` sandbox, `curl` to the loopback address failed to connect and a Unix socket gave "Operation not permitted"; writing in a folder of the temporary directory worked.
  - Go (`agent_messages_test.go`): an ask's answer comes back by itself (the receiver's last reply), not answered again; `reply` goes back once and the turn's end adds nothing; a failed turn sends back why; a tell gets no answer; a chain deeper than four, more than twenty asks in a row after answers, more than 60 messages from one, and unknown, ambiguous or own targets are refused; asks sent as each answer comes stay at one level (v0.7.40); after a restart a queued message goes out again and a half-done ask tells its sender; an answer without its sender is kept; sessions started by messages are named after them. `local_agent_test.go`: the new header. CLI (`messages_test.go`): ask waits with `--wait`, reply, sessions, the limits; with nothing to connect to, the mailbox carries the request and the answer.
  - Vitest: "%" and "％" at the start of a word only ("60%", "a%b", "%20" stay text); matches ranked, assistants first; insertion; mentions; direct and delegated routes, both forms refused, a name alone refused; agents' message headers read for the page.
  - Isolated instance (its own port and data directory, a scratch repository of assistants without a remote; real agents): a Claude session ran `ask helper` (a Codex assistant, a new session per message) and ended its turn; the helper answered "42" without `reply`; the answer came back and the Claude session went on with "GOT 42". A Codex session did the same through the mailbox and got "Paris". The first Codex run said "the workbench is not running": the sandbox hides other processes from the command, which now leaves that to the request when the mailbox is there. The first runs also named the answer after the helper session's title (the message itself) and marked a delivered answer "queued" (saved over); both fixed.
  - Page (Playwright, light, dark, 390 px): the answer's label and Open; the "%" menu (the assistant, then sessions); the target bar; "Sent to Helper" with Open; both forms refused; typing right after picking from the menu kept its place (it landed before the name until the pick rendered at once); no sideways overflow; no page errors.
  - `go test -race ./...` (410), Vitest (485), `GOOS=windows` and `GOOS=darwin go vet ./...`, Prettier, build.
  - Review (two reviewers, backend and page), fixed with tests:
    - A malformed request in the mailbox (a message id with a space, a bad escape) made `httptest.NewRequest` panic in a goroutine and would have taken the workbench down: requests are built with `http.NewRequest`, methods checked, and a panic answered as an error (`TestTheMailboxAnswersEveryRequest`); the command escapes ids. Requests older than two minutes are dropped; the command takes back a request nothing picked up within ten seconds (the workbench is not running) instead of leaving it to run later.
    - Background runs no longer get the mailbox (with the readable token they could have reached the local API around their limits); the rule now says a background run cannot send messages.
    - Short session ids shown in `sessions` and in answers were "claude:3…" (useless as targets): they are the start of the session's own id.
    - Recovery after a start only takes messages left before it (a message delivered in the first seconds could have gone twice); queued tells are recovered too.
    - Messages no longer stay "queued" or "working" for good: removing one from the queue, a turn stopped with its session, a deleted session, and a queued message steered into a running turn (which then answers it, unless it answers another) each end it and tell its sender.
    - Turns that handle an answer count rounds, not levels (since v0.7.40), so two agents answering and asking back stop after twenty rounds, and a step-by-step run of asks is not stopped at four; a continuous assistant cannot ask its own conversation; `reply` is refused to the message's sender, and a later answer adds to the first; a message whose new session was made but not confirmed in time is not reported as failed (it would be sent again); an answer to an earlier topic carries the question; a session's part (a subagent) is not a target; an engine's exit no longer resumes a queue the user had paused.
    - Page: a failed "%" send's error stayed only an instant (cleared by putting the text back): it clears on typing; several targets are sent to at once, the note saying which failed, without putting the text back (no double sends on retry); a message with images or files is refused for "%" instead of losing them; indentation and code blocks are kept (only one space after a name goes); a name ends at punctuation or Chinese text and starts after Chinese text or brackets ("问一下％moss看看", "%moss, hi"); the assistant whose conversation this is is not offered; the queued state of an assistant's message is reported; Open on a label says when there is no session; removing a chip keeps the caret; the menu's selection resets when the list shrinks; error text is an alert.
    - Real Codex again through the mailbox after these changes: answered "Jupiter".
    - `go test -race ./...` (411), Vitest (487), `GOOS=windows` and `GOOS=darwin go vet ./...`, Prettier, build.
- Asks after answers counted as rounds (v0.7.40, 2026-12-01):
  - Cause found: a turn handling an answer counted as handling the message answered, so an agent asking another step by step (each ask as the last answer came) went a level deeper every step and was refused at the fifth ("agents in a row asked each other").
  - Go (`agent_messages_test.go`): six asks in a row after answers stay at level 0 with rounds 0 to 5 and one root; an ask back while handling one is a level deeper with its own rounds; a turn of the user's starts again; a level deeper than four, more than twenty rounds and a 61st message of one root are refused with a note that the user can say to go on.
  - Review (one reviewer, the diff only), fixed with tests: both kinds of ask can follow any message, so the two limits alone allowed tens of thousands of messages to come of one (before, about 31): a third limit, 60 messages of one root; rounds were carried into a deeper level, so twenty was shared along a whole path, not "in a row": a deeper level starts its own.
  - `go test -race ./...` (421), `GOOS=windows` and `GOOS=darwin go vet ./...`. No real agents: twenty real rounds cost too much; the counts are covered by the tests above.
- Sessions and assistants have their own address (v0.7.41, 2026-12-01):
  - Cause found: the address was always `/`; what was open lived only in the page, so a reload or new tab opened the first session and nothing could be bookmarked.
  - Vitest (`route.test.ts`, `NotFound.test.tsx`): addresses go both ways (colons kept, slashes, spaces and Chinese encoded); `/session/`, `/foo`, `/assistant/a/b` and bad escapes are unknown; the screen's route (session, assistant topic or card, new session); home is the most recent session of its own; the three 404 titles and the reason.
  - Go (`about_test.go`): `/session/…`, `/assistant/…` and other addresses get the page as `text/html`; a missing asset is still 404.
  - Isolated instance (its own port and data directory, the machine's sessions listed, nothing sent) with Playwright: `/` opens a session and shows its address; a session address opens it and survives a reload; choosing another pushes, Back and Forward move between them, choosing the open one again adds no entry; the new session page is `/` and Back returns; `/session/claude:nope`, `/assistant/nope` and `/foo/bar` show their 404 with "Not found" in the header; Back to home opens a session and Back returns to the 404; no page errors; screenshots light, dark and 390 px. Not checked on a real instance: an existing assistant's address (the isolated instance had no assistants; setting them up would start a welcome turn).
  - Review (one reviewer, the diff only), fixed: choosing the session already open left a "push" behind for the next change nobody asked for (now set only for a change of screen); an assistant that opened after the user had gone elsewhere took the screen and its address (each move is counted, a late answer is dropped); an assistant address read before the list lacked "continues"; a failed network call showed "Assistant not found" (now an error, as elsewhere); after pairing, previews were no longer read; Back to the new session page lost its folder (kept in the history entry); declining to leave an unsaved edit on Back from a 404 put the wrong address back.
  - `go test -race ./...` (422), Vitest (494), `GOOS=windows` and `GOOS=darwin go vet ./...`, Prettier, build.
- Updates when GitHub's API limit is used up (v0.7.42, 2026-12-02):
  - Cause found: a user's Check for updates answered "GitHub answered 403 Forbidden". The check and the update asked only GitHub's API, which answers 60 times an hour for each network address without sign-in (`x-ratelimit-limit: 60`); behind a shared address others use it up. One Install and restart asked three times (the check, the server again, the update process again), a refusal was asked again on every click, and GitHub's reason was dropped.
  - Go (`about_test.go`): with the API refusing for its limit, the release page's redirect gives the tag and page, files are at their fixed addresses, and the API is not asked again before its reset; with the API failing otherwise, the page answers and the API is asked first next time; both failing says "used up until HH:MM" or GitHub's message, and the page's error; no request carries a cookie or authorization.
  - Go (`update_linux_test.go`): `update --to` downloads, checks and installs without asking the API; `update` with the API limit used up installs from the release page and fixed addresses; a missing file says the release has none.
  - Real GitHub (a temporary test, not kept, with the API stood in by a 403): the release page gave v0.7.41 and its page; `checksums.txt` at the fixed address listed the Linux archive, and the archive answered 200 (9 MB).
  - Review (one reviewer, the diff only), fixed with a test: `update --to` no longer had to equal GitHub's tag, and the version check reads only what comes before "-", so `--to 'v0.8.0-/../..'` named the data directory as the download folder, which is emptied first (typed in a terminal only; the About tab's value is checked against GitHub): `--to` must now look like a release tag (`vX.Y.Z` with an optional `-suffix` of letters, digits and dots). A reset time more than an hour off (this machine's clock behind GitHub's) is taken as an hour.
  - `TestProgressFollowsClaudeThinkingWithoutText` failed on this machine before the change too: without a process, Telemetry looks the session up among the agents' histories in the real home folder, which took over five seconds here, longer than the live speed counts. The test now has a home of its own (0.05 s).
  - `go test -race ./...`, `GOOS=windows` and `GOOS=darwin go vet ./...`. The web page is unchanged.

- Download from the preview toolbar and the Files menu; the mail assistant's "JSON parse" error (2026-12-03):
  - Cause of the error: `POST /api/routines/{id}/seen` (since v0.7.26) answers 204 without a body, and the page's `api()` always called `r.json()`, which throws the browser's JSON parse error (Firefox: "JSON.parse: unexpected end of data"). The report card's **Open** and **Dismiss** showed it under the card; the mail assistant gets a report after each approved check, so it showed there most. Opening the conversation by other means also called it, but quietly. No other endpoint answers 204. `api()` now returns undefined for an empty body.
  - Vitest (499): `api.test.ts` (JSON read, a 204 gives undefined, the server's error text thrown), `FileList.test.tsx` (the menu offers Download and the file manager on this computer, Download alone away from it).
  - Isolated instance (loopback port, own home and data directory, stand-in `claude`, Mail per-task assistant), Playwright 1280×900: a Mail report's **Dismiss** and then **Open** left no error text and took the report away (Open went to its conversation); right-clicking a file in Files listed Download and Open in system file manager, and Download saved the file; a file tab's toolbar showed Download (between Full screen and Open in a new tab), which saved the file. No page errors. Screenshots inspected.
  - Not exercised: Firefox itself (the error text is Firefox's; Chromium's parser fails the same way on an empty body).
- Codex goal changes after a reload (2026-12-03):
  - Cause, from session `codex:01a227ed-…` (rollout 462 MB): the page showed "Goal set"/"Goal updated" only as live notices, never stored, and `thread/turns/list` has no trace of a goal change (its history page held 12 user messages, none of them the goals). The rollout keeps each change as an `event_msg` `thread_goal_updated` (plus internal-context user messages Codex hides), 15 real changes among the events Codex also writes for progress.
  - Go: `codex_goals_test.go` (progress-only events are not changes; set, update, pause, resume and a new goal worded as the live notices; the rollout read again only where it grew, a line without its newline left for later, the scan cached; changes placed before the first item that started after them, from a page's first item on, all of them on the oldest page, at the end after the last item). Reading the real rollout's goal events took 62 ms (the file in the page cache) and found the 15 changes.
  - Vitest (501): `transcript.test.ts` (a goal notice keeps one key when an older page holding it is prepended; the live notice, with its Plan-mode hint, gives way to the recorded one on reconcile, other live notices stay).

## The user's repository on a new computer (v0.7.45)

- Cause of "only Quark until a restart": catalog-installed assistants' definition files (their `assistant.toml` included) are not committed; only a start ran `restoreDefinitions`, so after a clone a reload listed just the assistants made by hand. `TestReloadRestoresDefinitions` fails without `ensureShared` in the reload and passes with it.
- `repo_clone_test.go`, against local bare repositories and a local catalog: a fresh Moss-only repository takes the user's (main, mail from the catalog, quark of their own) in place, mail's definition restored and still untracked, the old commit on `before-clone-*`, upstream set; the same address again only reloads, another is refused; an empty remote is pushed to; before setting up, it clones to `~/assistants` and sets up; option-like and multi-word addresses are refused.
- Binding (`MigrateAssistants`) now needs only the lock file and the folders it binds committed: an assistant with uncommitted changes in its folder is skipped ("commit the changes in its folder first"), another assistant's work in progress stays uncommitted (`TestOlderRepositoriesBindToTheirCatalog`). Used on the installed service to bind `quark`, which the catalog already had byte for byte, while bilibili and code-reviewer had work in progress.
- Review fixes (v0.7.47): reloads no longer wait for their commit behind a background run, and the page's reload brings definitions back in the background (`TestPageReloadRestoresInTheBackground`, also under `-race`); keeping and checkout under one `as.bg` hold, and a failed checkout leaves the same branch, commit and uncommitted changes with no kept branch (`TestSwitchingBackWhenTheCheckoutFails`); `assistants/clone` refuses a caller outside Moss's folder (`TestCloneOnlyFromMoss`); addresses with a token or password refused; the bind plan already shows a folder with changes as skipped. New tests also pass with no agent on `PATH`, as on CI.

## Snippets in the composer (after v0.7.47)

- Go (`snippets_test.go`): a missing file reads as the template with no stamp; `new` creates it once, a second `new` or a stale stamp is a conflict, the stamp read saves; non-UTF-8 and over 1 MB are refused and leave the file as it was; no assistants is an error (404 over HTTP); a file link, a `shared/wiki` link or a `shared` link leading out of the repository, and dangling links, are refused and nothing is made outside; neither `shared` nor `wiki` there makes both inside; GET is `no-store` with `{text, stamp, exists, path}`, a stale PUT answers 409 with the current stamp. `commands_test.go`: `/s` and `/snippets` in Codex's catalog.
- Vitest (`snippets.test.ts`, `unsaved.test.ts`): sections, the `>` description, text kept as written, `##` in fenced blocks, the first of a name, empty ones left out, `## C#` keeps its `#`; `/s ` opens only on a single line; `/s`, `/s …` and `/snippets …` never route to the agent, `/sx`, `//s` and `/snippetsx` do; ranking by name, its start, inside it, description, text; all snippets for no query, 60 for one; one editor's unsaved mark is kept when another opens and closes, and discarding clears only the one asked about.
- Isolated instance (loopback port, own data directory, repository of assistants under `/tmp`, set in its settings without a welcome turn; one throwaway Haiku session in a scratch folder, deleted afterwards), Playwright, light and dark at 1440×900 and the new-session page at 390 px: `/s ` lists the snippets, a Chinese description filters, Enter replaces the message and closes the list; `/s` with no match stays in the box after Esc and Enter; Esc then Enter inserts the best match; `/s` alone opens the list; `/snippets` opens the dialog, Ctrl+S saves, a change on disk shows the conflict and Load the disk version reads it; Esc in the text keeps the dialog and Esc again closes it; the list shows a save at once; a missing file lists nothing, opens as the template, "Saving creates the file." and Save without an edit creates it; on the new-session page Tab inserts and `/snippets` opens a dialog that fits 390 px. The session's record had no new user message after all of it. Screenshots inspected.
- Review (`/code-review high`, the diff), fixed: a `shared` link leading out with no `wiki` yet let a save create the file outside (now the nearest existing folder is resolved and checked; test added); the dialog's editor cleared the preview panel's unsaved mark (`unsaved.ts` keeps one per editor); Moss's procedure did not mention snippets (added, in the template and the user's copy); `## C#` lost its `#`; the unchanged template could not be saved; the list was cached for a minute (now read each time it opens) and skipped the sign-in check; the new-session page ignored `/s` and `/snippets` until a project was chosen; Shift+Enter in the snippet list picked instead of adding a line; an empty filter showed only 60.
- `go test -race ./...` (all packages), Vitest (515), `GOOS=windows` and `GOOS=darwin go vet ./...`, Prettier, typecheck, build.

## Animated images play again in the viewer (v0.7.49)

- Cause: Chromium keeps one animation per image address. A WebP with `loop=1` (h3-character-studio's one-shot actions) that has played shows its last frame in every later `<img>` of the same address, including the viewer's `data:` copy, whose bytes, and so address, were the same on each open. Checked in headless Chromium with a red-then-blue `loop=1` WebP under the page's `img-src 'self' data:` policy: the same `data:` address again showed the last frame; `data:image/webp;aw=N;base64,…` with a new `N` loaded and showed the first frame.
- `animated.ts` (`animated.test.ts`): WebP VP8X animation flag, APNG `acTL` before `IDAT`, GIF with `NETSCAPE2.0` or two graphic control extensions; still JPEG/PNG/WebP and one-frame GIF are not animated; `restart` gives each showing a new `aw=` parameter and leaves other addresses alone. Full Vitest, TypeScript, Prettier and the production build pass. The viewer itself was not driven in a browser.

## Codex replies cut off by a steer (v0.7.50)

- Cause, from `codex:01a246dc-f5f2-…` (2026-12-05 23:58 local), AW's persisted live events (read-only): two `agentMessage` items got `item/started` and deltas (24 and 12), then a message came into the turn (an `ask` from another assistant, then the user's steer) and no `item/completed` came; the rollout has neither text. The page cleared `streaming` only on `item/completed` or at turn end, so the caret blinked on.
- Now a live Codex `item/started` of a main-thread user message, reply or reasoning stops any other streaming reply (`cutOff`, text kept) and thought; a later delta for it takes the mark back; `reconcile` neither waits for a cut-off reply in the record nor drops it. Tests in `transcript.test.ts` ("Codex replies cut off by a steer"); the 60 real events (seq 759237–759304) replayed through `applyEvents` left both partial replies `cutOff` and the next reply finished, nothing streaming. Full Vitest (526), TypeScript, Prettier and the production build pass. Not driven in a browser.

## Session list no longer holds the workbench lock for seconds (v0.7.64; v0.7.63 stopped on an empty list sent as null)

- Cause, on the installed service (v0.7.59): about 280% CPU and 40k read syscalls per second; `/api/sessions` and `/api/agents/setup` 5.8 s, `/api/previews` (a list copied under `Manager.mu`) up to 2.9 s, so sending, answering options and previews waited too, and the browser queued further requests behind them. `NativeList` checked under `Manager.mu`, for each of 584 Claude sessions, all of `~/.claude/sessions/*.json` (305 files, 300 of them left by stopped processes in two days): about 178k file reads per list, and the page asks for the list again and again.
- Now the registry is parsed once and only changed files are read again; the list takes one snapshot for all sessions and checks after the lock is released; the "not in the CLI's records yet" pass uses the list's index. Test `TestClaudeRegistryReadsChangedFilesOnly` (300 dead entries and one live: only the live one holds, unchanged files are not read again, changed and removed files are). Real data, read-only (589 Claude sessions): the same 5 held sessions, 2.06 s before, 3.8 ms first and 0.8 ms after.

## A request to an assistant can choose its agent (after v0.7.66)

- `TestAssistantChosenAgent`: no choice or the default gives the default agent; another listed agent gives that agent's `[options.<agent>]` over its Settings → Agents defaults; an unknown agent and one the author did not list in `agents` are refused, by `AssistantMessageWith` too. `NewSession.test.tsx`: an assistant's request starts on its default agent, the others are offered, and ones not made for it or not installed are disabled with the reason. Full Go package tests, full Vitest (79 files), TypeScript and the production build pass.
- Isolated instance (own data directory, port and scratch HOME with two assistants: `cr` on Claude with tables for Claude and Codex, `only` with `agents = ["claude"]`): `GET …/cr/options` gave Claude's table, `?agent=codex` Codex's (`effort: low`), `?agent=gemini` 400; `…/only/options?agent=codex` and `POST …/only/message` with `agent: codex` 400 "its author made it for claude". Headless Chromium on the page: `cr` started on Claude with its pills, Codex loaded `options?agent=codex` and Codex's pills, the hero and placeholder said Codex, and Enter sent `{agent: "codex", options: {effort: "low", permissions: "auto-review"}}` (the request was stopped by the test, so no session was started); `only` showed Codex and Antigravity disabled "Only is not made for it"; the plain new-session page still offered all three. A real session on a chosen agent was not started; it goes through the same `createWithMessage` as before.

## Antigravity takes messages during a turn (after v0.7.67)

- agy 1.5.27, `agy acp` driven directly from a script in a scratch folder: a second `session/prompt` sent while the first ran made agy answer the first at once with `end_turn` (once without usage, once with), and the second's answer ended the turn with its own usage. Asked to run six `sleep 5 && echo AN` commands one per tool call, with "stop, run no more commands, reply BANANA" sent while the second ran: that command finished, no further command ran, and the reply was BANANA. Replies streamed with no message id.
- `agy_steer_test.go`: a steer sends another prompt and shows the message as steered; the first prompt's early `end_turn` adds its usage and the turn goes on; the steer's answer ends the turn once; a late answer to an old prompt leaves a new turn running. A steer agy answers with `-32603` is taken back, put at the front of the queue and sent after the turn. While a permission request waits, a message is queued, not sent. Interrupted, both prompts answer `cancelled` and the turn ends once. After review: a late answer once nothing runs is ignored (it used to end the turn again and show its error; `TestAgyLateAnswerDoesNotSendQueuedTwice` fails on the old rule), and a `$skill` message, which agy gets as a `/` command, is refused as a steer like any command. `transcript/agy.test.ts`: a steered message keeps its mark if agy echoes it. Full Go tests (CI-like PATH), full Vitest, TypeScript and the production build pass.
- Isolated instance (own data folder and port, this computer's agy sign-in) through the page's API: a new Antigravity session in Auto ran the same six commands; `POST /api/sessions/{id}/send` with `steer: true` at 16 s answered `{steered: true}`; the stored events show the steered message, two tool calls (A1, then A1 again outside the sandbox), then BANANA, one move from running to idle; agy's own history has the steered message after the tool calls. The test sessions were deleted afterwards. The steered mark was not checked in a browser; the side chat still queues for Antigravity.

## Agents' messages sent with --now (after v0.7.68)

- `agent_messages_test.go` (two fake Codex sessions): `ask --now` into a running turn goes out as `turn/steer` with ` · now]` and the answer-first note, no new `turn/start`; the message is `working`, and the end of that turn sends its last reply back as the answer and leaves no steered tag. With no turn running it is sent as a new turn (`sent`); while an approval waits it is queued (`queued`) and still answered after; `tell --now` into a running turn is `steered`; a session stopped with an `ask --now` in its turn sends back "its session was stopped". `messages_test.go`: `--now` reaches the request and the command prints "Sent into …'s current turn". Existing message, steer and agy tests pass; full Go tests with the CI-like PATH pass.
- Isolated instance with two real Codex sessions (codex-cli on this computer, data folder under the home folder: Codex's sandbox does not see `/dev/shm`, where a first try left the receiver unable to run `reply`, so the turn's last reply "DONE" went back as the answer, as designed): B ran three `sleep 8 && echo BN` commands; at 10 s A's `ask --now` "what is 2+2?" came back `steered`; B ran `reply <id> "4"` after its first command, then B2, B3 and "DONE"; the message was answered "4" within 6 s, A was woken with the reply, and nothing more went back at B's turn end. The test sessions were deleted.

## Antigravity's approvals in the log (after v0.7.69)

- Cause: `ReplyWithNotes` logged a hand approval only when `describeRequest` read it as a tool request, and that returns `other` for every agy request (rules never match agy), so `approval_log` had none; `agyPlanAutoAllows` answered without logging at all.
- `TestAgyPlanWithAutoAllowsCommandsButAsksForEdits`, extended: the command Plan with Auto allowed is logged with rule `agy-plan-auto`, the edit the user allows (Always allow) by hand with agent `agy`, `Edit` and its path, and the edit the user denies is not logged. `TestDescribeAgyRequests`: `execute` is `Bash` with `rawInput.CommandLine`, `args` or the title; `edit`/`read` take `rawInput.Path` or the first location; other kinds keep their name; `describeRequest` still reads agy's requests as `other`. `TestSuggestionsLeaveOutAgy`: three hand approvals of one agy command give no suggestion, three of a Claude command still do. `TestAnOlderApprovalLogTakesItsSessionsAgent`: a log without the `agent` column gets it at start, rows taking their session's agent (empty for a routine). Full Go tests with `-race` pass except `TestQuestionsGoBackToTheSessionThatAsked`, which on this computer fails the same way at 750f1cc without this change, under `-race` or with an Agent Workbench session's `AGENT_WORKBENCH_*` variables set, and passes on its own without both (CI passes it); `go vet` for Windows and macOS, full Vitest (79 files), TypeScript pass.
- Isolated instance (own data folder and port, this computer's agy 1.5.27 sign-in), through the page's API: an agy session with Manual permissions asked `session/request_permission` (`kind: execute`, `rawInput.CommandLine: "echo AW_AGY_LOG_TEST"`); approved once by hand, `approvals log --days 1` showed `tool  agy  by hand  Bash  echo AW_AGY_LOG_TEST`, and `approvals suggest` printed its usual "Nothing approved by hand…". In Plan with Auto, a prompt that only asked for a command made agy write a plan and run nothing; asked to look at the folder first, its `ls -la .` was allowed without a card and logged as `agy  agy-plan-auto  Bash  ls -la .`. The three test sessions were deleted (gone from agy's conversation index too).

## Antigravity with Full access (after v0.7.71)

- `TestAgyFullAccessAllowsEverything` (fake `agy acp`): two requests (a command and an edit) asked under Auto wait; switching the session to Full access allows both and clears them; agy, already in `auto`, gets no `session/set_mode`, and `agyModeID` maps Full access to `auto`; `current_mode_update` and `config_option_update` reporting `auto`, and `plan` after switching to Plan, keep the effective permissions at `full-access`; in Plan an edit is allowed too; the three are logged with rule `agy-full-access`. `TestAgyKeptCapabilitiesOfferFullAccess`: capabilities kept by an older build (Ask, Auto) are served with the current four choices. Full Go tests (CI-like environment), `go vet`, TypeScript, Prettier and the `agentOptions` Vitest pass.
- Isolated instance (own data folder and port, this computer's agy 1.5.29 sign-in), through the page's API: a session started with Ask permissions waited on `echo AW_FA_TEST > fa.txt`; switching it to Full access let it run (the file written), `cat fa.txt` went through too, the turn ended idle with nothing pending, and `approval_log` held both with `agy-full-access`. A session started with Full access edited `README.md`, ran `wc -l` and `rm`, then `ls /etc`, a `curl` to the network and a `touch` outside its folder, with no card; agy's auto mode asked about none of these, so nothing more was logged; its effective permissions read `full-access`. The test sessions were deleted. Not driven: the page's pills, an agy side chat (its requests still go to the user), agy subagents' requests.

## Every message expects a reply; idle fallback (after v0.7.72)

- Go (`agent_messages_test.go`, two fake Codex sessions): the turn's last words are not a reply; a receiver idle for `messageIdleWait` without replying has them forwarded once as `· automatic`, and a later `reply` still goes back; each reply goes back on its own; running background work keeps the fallback off; a failed last turn and an empty one are said; a message removed before it reached the receiver tells its sender "not delivered"; a user's turn keeps no last words, a turn Codex started itself does; a reply that lands while the fallback is on its way drops it; after a restart a half-done message is left to the fallback ("Agent Workbench restarted…") and only the reply on its way is sent again; `--now` into a running turn asks to reply first and the turn's end sends nothing; stops, exits and steers racing the turn end leave how it ended for the fallback. `steer_test.go`: a cancelled Claude steer of a message is `queued` again. `approvals_test.go`: forwarded last words do not answer a forwarded question. `local_agent_test.go`, CLI (`messages_test.go`): the new note, `--now` with `ask`, `tell` refused. Web: `agentMessage.test.ts` (new and older headers, automatic replies). Full Go tests, the CLI tests, Vitest for the transcript and `npm run build` pass; with `-race` on this computer only `TestQuestionsGoBackToTheSessionThatAsked` times out, as it does on `main` before this change (CI passes it).
- Isolated instance (own data folder and port, two Claude sessions on Haiku with auto permissions, this computer's Claude sign-in): A's `ask` asked B to start `sleep 90 && echo UPLOAD-DONE-52GB` in the background, reply with progress, then the result. B replied "Progress: background task started…" at once, and when the task ended Claude woke it and it replied "Final result: … UPLOAD-DONE-52GB"; A got the two as separate `[Reply from …]` messages 91 s apart, with no automatic one. A second ask told B not to reply: B ended its turn with "BANANA-42", and about 80 s later A got `[Reply from … · automatic]` with it and the note. `agent-workbench tell` printed "tell was removed: every message expects a reply; use agent-workbench ask". The test sessions and the data folder were deleted. Not checked by eye: the page's "automatic" label.

## Messages and replies are always steered (after v0.7.73)

- Go (`agent_messages_test.go`): a message without any flag goes into the receiver's running turn as `turn/steer` with no new `turn/start`, and its note says it may come in the middle of other work; a reply goes into the sender's running turn the same way and is marked delivered; an idle receiver gets a turn of its own, one waiting for approval a queued message; the earlier message, fallback and approval tests pass with every message steered. CLI (`messages_test.go`): `ask` without `--now` reports "Sent into …'s current turn". Full Go tests pass.

## Steering with real sessions (v0.7.74)

- Isolated instance, two Claude Haiku sessions and one Codex session, auto permissions. A message sent to a receiver busy with a six-step task went into its running turn (Claude after the step under way, Codex at once) and was answered with `reply` before the task ended; a reply sent while the sender was busy went into the sender's turn, which carried on with no new turn; an idle receiver got a turn of its own. Once, auto mode's classifier blocked Claude's `"$AGENT_WORKBENCH_BIN" reply` as unsanctioned communication; the idle fallback then forwarded its last words, marked automatic, about 1.5 minutes after its turn ended.

## Claude may always send ask and reply (after v0.7.74)

- `claude -p` with `--allowedTools=Bash(agent-workbench reply *),Bash(agent-workbench ask *)` in default mode: `agent-workbench reply …` and `ask …` ran without approval, also with line breaks in the text; `agent-workbench routine list` was refused, and a `touch` chained with `&&` or put in `$(…)` still needed approval. A rule on `"$AGENT_WORKBENCH_BIN" reply *` never matched ("a variable in this command can't be checked").
- Isolated instance run as a systemd user unit (the `SystemLaunch` path): each Claude engine got the rules and `<data dir>/bin` first on its `PATH`, and `command -v agent-workbench` in Claude's shell gave the link there. Three messages steered into a busy Claude session in auto mode were all answered mid-turn with no classifier denial; in a session in manual mode a `reply` ran with no approval request while `agent-workbench routine list` waited for approval. Go tests (`TestEnginesLearnWhereTheWorkbenchIs` checks the link and that a missing one is made again) and the web composer/transcript tests pass.

## A stop after the turn ended no longer breaks a Codex session (v0.7.76)

- Cause, from `codex:01a272bf-…` (2026-12-14, AW's persisted events, read-only): a stop ended the turn (`interrupted`, session idle), a second stop 3 s later still went out with the ended turn's id (`turnID` was never cleared), Codex answered `-32600 no active turn to interrupt`, and every Codex error answer marked the session `error`, so the next message was refused until the session was ended.
- Now `turn/completed` clears the turn id and a stop between turns is refused by the workbench; stops carry `interrupt:` ids whose refusals become a diagnostic; a stop asked before Codex names the turn is sent on `turn/started`; the ⋯ menu's interrupt is disabled between turns. Test `TestCodexStopAroundTheTurn` (fails on the old code: the second stop was sent).

## Commands and skills in the new session box (v0.7.77)

- Before: the new session box knew only `/s` snippets; Claude's own commands and `$skill` worked when typed blind, and a Codex first message starting with `/` was refused, so the session did not start.
- Now `GET /api/agents/{agent}/commands?cwd=` gives the catalog of what works before a session exists (`fresh` on `workbenchCommands`); the page routes the first message with `freshRoute` (settings into the pills, Codex `/goal` and `/review` through `POST /api/sessions` with `command`, the rest sent). Tests: `TestFreshCatalog`, `TestCreateWithCommandSetsTheGoal`, `TestSessionStartedWithACommand`, and "the first message in the new session box" in `commands.test.ts`.

## Any file a session names opens (v0.7.78)

- Before: only files inside the launch directory opened, edited, downloaded or showed in Files; `~/…` was looked up as a folder named `~` inside the project, and absolute paths elsewhere and `../` escapes were refused or not links at all. Images and videos were the only exception.
- Now one resolver (`sessionFile`, `resolveSessionPath`) takes relative, absolute, `file://` and `~/…` paths and follows symlinks anywhere; the page names files by `pagePath`. An outside file preview is served from the file's own folder. Go tests: outside paths through `../`, absolute, a link and an outside base; `~` expansion; text read and saved outside and through a link (the link kept), 403 for an unreadable folder; the file list of an absolute folder, listing a link as its target; an outside HTML preview loads what is beside it, not above it, and one in the home folder only itself (`mayServe`); a folder listed by absolute path names entries inside the launch directory as links do; saved tabs keep absolute paths; download of an outside file. Vitest: `workspacePath` keeps outside, `~/`, `../` and drive-letter paths; `parentFolder`; tabs named by the preview's `path`.
- Isolated instance, one Claude Haiku session whose reply named `~/.cache/…/note.md`, `/dev/shm/…/site/page.html`, `../other/file.txt` and an outside PNG, in a headless browser: the note opened, was edited and saved to disk; the `../` file opened; the outside page rendered with its sibling image; the outside PNG showed inline; Show in Files listed the outside folder with the file marked, and the up arrow went on to `/`. No API request failed. The session, its transcript and the files were removed.

## Back and Forward in HTML previews (v0.7.79)

- Before: a page in the preview panel could follow its links, but the toolbar had only Reload (back to the tab's page).
- Now framed HTML ends with a script that reports each address (`preview_nav.go`), and the panel keeps the list and moves the frame with `location.replace` (`frameHistory.ts`). Go: a file preview's HTML gets the script once after its content, extensionless HTML by sniffing, not for a page opened as a document, a script, XHTML or a page over 8 MiB, Range still served; a service preview's HTML gets it with a correct `Content-Length` even when the service compresses, while JSON and a top-level page pass unchanged. Vitest: back, forward and dropping what is ahead; reloads and replaced entries; pages that said nothing; a move to an `#anchor`; reports from elsewhere ignored.
- Isolated instance, headless browser: a file preview went a.html → b.html → `#part` → c.html → a `pushState` step, back four times to a.html (Back then disabled), and forward three times to c.html; a service preview (`python3 -m http.server`) went a → b → c, back twice and forward. The workbench's own address never changed and no API request failed. Found on the way: Chrome fires the frame's load when the panel moves it to an `#anchor`, which counted as an unknown page and dropped the entries ahead; such a move now skips that load. The session, its transcript and the files were removed.

## The user's messages to assistants and `%` targets steer (after v0.7.79)

- Before: only agents' `ask` and `reply` steered; a message from an assistant's new request box or `%name` waited in its ongoing topic's queue until the turn ended, and `%name` to a session was sent with `queue: true`.
- Now `POST /api/assistants/{dir}/message` steers into the ongoing topic's running turn (`AssistantSteerWith`) and the page sends `%name` to a session with `steer: true`; a command (or a Claude or agy skill) sent to steer is queued with its reason instead of refused, and the queue's own Steer still puts a command back at the front; Ask Moss about a catalog update sends `queue: true` and still waits. Go: `TestUsersMessageToAnAssistantSteers` (a fake Codex topic in a turn takes the user's message as `turn/steer` with no new `turn/start`; `/compact` is queued with "commands run after the turn"; a routine's message is still queued; an unknown agent is refused) and `TestSteerRefusalsAndQueuedSteering` (a command steered is queued; a command in the queue, steered from there, stays in front of a later message).
- Isolated instance (own data folder and port, a new assistants folder without a remote, this computer's Claude sign-in): Moss's ongoing topic on Claude Haiku in auto mode ran a 45-second foreground command; a message to Moss through `POST /api/assistants/main/message` 15 s in answered `steered: true`, Claude took it in at its next step in the same turn and ended with both lines asked for. `/compact` sent the same way while a turn ran answered `queued: true` with "commands run after the turn". Not checked in a browser: `%name` to a session.

## One task, one session with an assistant that starts a session per request (after v0.7.80)

- Before: every `ask <assistant>` to a per-task assistant started a new session, and the command did not say which; on 2026-12-16 one session's six follow-ups about one video started six Bilibili sessions, and another split one script across two.
- Now a session's later asks to that assistant go to the session its earlier one started (`followUp`, `conversationWith`), `ask --new` starts another, and the command prints the session and where later asks go. Go: `TestAsksToAPerTaskAssistantStayInOneSession` (a follow-up goes as a new turn to the newest session that the sender's asks by the assistant's name started, labelled with it, with `continued`; an ask by session id and another sender's message do not count; `--new` and a sender with no such ask are not routed; with the newest archived, the one before it) and `TestAskNamesThePerTaskSession` (the command's lines for `continued` and `started`, `--new` sent as `new`).
- Isolated instance (own data folder and port, a new assistants folder without a remote, this computer's Claude sign-in): a per-task assistant on Claude Haiku in auto mode and a Haiku session as the sender. `ask video` printed "It started session aa2199f8"; a second `ask video` went into that session's running turn and printed "It went to session aa2199f8, the one your earlier message to video started"; `ask --new video` started session 415a396d. Each of the three was answered with `reply` (ONE, TWO, THREE) and came back to the sender.
- After review fixes, the same instance again: a first `ask video` (the earlier records predate `toDir`) started a session and printed its full id; the second went into it; an `ask video --wait 2m` from a terminal (no session) got its answer and printed no follow-up line.

## Markdown links to files with non-ASCII names (after v0.7.81)

- Cause, from `codex:01a1eee3-…`: the reply linked `[分镜脚本](xiaoxiao-renjian/out/bilibili-stylized-art/分镜脚本.md)` (raw in the transcript, the file on disk); the Markdown renderer percent-encodes link and image URLs, so the page asked for `…/%E5%88%86…md` and got "not found". Inline code and plain-text paths were not affected.
- Now the page decodes a Markdown link's or image's path (`markdownPath`), and `resolveSessionPath` tries a path holding `%` once more decoded. Vitest renders Markdown with a Chinese link, a line reference, a Chinese image and `<my notes.md>`; Go resolves `分镜 脚本.md` by its escaped name and still finds `100%41.txt` as written. In an isolated instance, a Claude Haiku reply with the same link and a `截图.png` image: the link opened the file in the panel and the image showed, with no API error; the session and files were removed.

## Thumbnails in the conversation, and images Claude read (after v0.7.82)

- Cause of "Image omitted" on images Claude read: an image over 512 KB in a record is left out (`boundImage`), and only images added in the page had a kept copy. The file Claude read is still named by the Read call's `file_path`, so the page shows it from there (`readImages`), for image files only (a PDF's pages stay omitted).
- Before, `/api/thumb` was `/api/media`: every thumbnail downloaded and decoded the original. Now `thumb.go` scales in memory to 512 px and stores nothing. Go (`thumb_test.go`): a large opaque PNG becomes a 512 px JPEG under a quarter of its size, a tall one fits its height, transparency stays PNG; small images, a header claiming 100 megapixels, GIF, APNG and a JPEG with EXIF orientation 6 come back unchanged (orientation 1 is scaled); 304 for its ETag with no Content-Type; a Range with If-Range gives a range of the thumbnail; 404, 415 and a disguised PNG as for `/api/media`; a rewritten file gets a new ETag; the memory budget waits for a release and gives up when the request ends. A 24-megapixel JPEG took 0.7 s once. Vitest: a Read result's omitted image becomes its path, not for another tool or a PDF; path items carry `/api/thumb` for the conversation and `/api/media` for the viewer.
- Isolated instance (own data folder and port), a Claude Haiku session that read a 1.9 MB 900×700 PNG (recorded at 681 KB, so omitted) and replied `![shot](shot.png)`, in a headless browser: no "Image omitted"; the Read result and the reply showed `/api/thumb` (512×398, 89 KB JPEG); opening one loaded `/api/media` and showed 900×700; a reload got 304s; no API request failed. The reply's image also shows a second time below it, from the paths named in its text (`Mentions`), as before this change. The session, its transcript and the files were removed.

## File links to a page's section (after v0.7.84)

- Cause, from a Codex session: the reply linked `[…](</…/evidence/goal-01/index.html#compare>)`; the file exists with `id="compare"`, but `splitLineRef` took only line fragments off a path, so the page looked for a file named `index.html#compare` and did not see it as HTML.
- Now `#name` after a file name with an extension is the section the page opens at: the tab carries it for that opening only, the frame's address gets it, and another section of the open page moves the frame without reloading. Vitest: the split (`index.html#compare`, an escaped Chinese anchor, `#L3` still a line, `notes#1`, `x.html#a/b`, `x.html#` and web addresses left alone); the link's address and title; the tab's anchor set, kept through the server's copy and cleared; the frame address.
- Review found the first version did nothing on `agent.localhost:PORT` (previews there open on their own origin through a sign-in redirect, not at the file grant's address), lost a section asked for while the page loaded, left the loading bar on for a text view, sent Reload to the first section, and split Windows paths at `#`. Now the sign-in form's address carries the section, each load of the frame takes the latest one, a move needs a shown page, and `\` ends an anchor. Vitest adds the frame address in both modes and a Windows path.
- Isolated instance, a Claude Haiku reply with links to two sections of a scratch page outside the project and to `notes.md#intro`, in a headless browser, once at `127.0.0.1:PORT` (file grant) and once at `agent.localhost:PORT` (preview origin): the first link opened the page at `#compare` (section at the top); the second moved it to `#later` in the same document (a mark set in the page survived); Back returned to `#compare`; Reload after `#later` reloaded at `#later`; `notes.md#intro` opened twice showed the note with no loading bar left on. No API request failed. The session and files were removed.

## The preview's ⋯ menu, and Copy path (after v0.7.85)

- The preview toolbar now keeps Edit, page width, Back, Forward, Reload, Expand and Close; Copy path, Download, Open in a new tab and Full screen moved into a ⋯ menu. The Files tab's entry menu also gets Copy path. Both copy the absolute path (`absolutePath`: relative paths joined to the session's directory, with `\` for a Windows one). The menus share `PopupMenu` (taken out of the entry menu), which copies with the session menu's feedback and manual-copy fallback.
- Vitest: `absolutePath` (relative, trailing slash, the directory itself, a session at `/`, absolute, `~/`, Windows, a drive path, no directory); the entry menu shows Copy path; the ⋯ menu's items for a file and for a service.
- Isolated instance, headless browser with clipboard access: in the Files tab, right-click → Copy path on `page.html` and on the folder `sub` put `/dev/shm/…/proj/page.html` and `…/proj/sub` on the clipboard, the item read "Copied" and the menu closed. The open preview's toolbar showed Edit, Back, Forward, Reload, Expand, More actions and Close; ⋯ listed Copy path, Download, Open in a new tab and Full screen; a second press, Esc and a click outside each closed it; Copy path copied the absolute path; Download saved `page.html`; Open in a new tab opened the file's address; Full screen filled the screen with the preview. No API request failed. The session and files were removed. Not checked in a browser: the manual-copy dialog when the browser refuses.
- Review found the menu, drawn on the page's body, invisible in full screen (where only the full-screen element is drawn) while its first item still took focus, and the close timer after "Copied" closing a menu opened within 0.7 s. Now the menu and its manual-copy dialog are drawn in the full-screen element while there is one and close when full screen changes, and the timer goes with its menu. In a headless browser: ⋯ opened in full screen showed its menu on top, inside the full-screen element, and Copy path copied there; a menu reopened right after a copy stayed open.

## Antigravity questions answered only by the user (after v0.7.86)

- Reported: in an Antigravity session, a multiple-choice question came back with an option the user never picked. agy's own transcript of `agy:62807bec-…` shows the form sent, for a title question the user says they did not pick, option 2 joined with the text they typed in Other. Full access had answered nothing: the approval log has only commands and edits, and every question waited for a card. How option 2 got picked is not proven; the form let a choice and Other text go out together, drew a hovered option like a picked one, and sent with questions still open.
- Checked against a real agy (`agy acp`, with HOME in a temporary folder and the probe's conversations removed after), in Default and in Auto mode: questions always arrive as `elicitation/create`; a question left out reaches the model as "User Skipped", not as option 1; Other text with no choice (or `qN: ""`) reaches it alone; a choice with Other text arrives joined ("option, text").
- Now the form draws each question's Other box under its options, and text there replaces the choice. Every question needs an answer before Submit works, and the form says how many are left. Enter in a text box no longer sends the form. A picked option is marked apart from a hovered one. Approval cards are keyed by session as well as request id, since agy's ids repeat. The server refuses an accept that leaves an agy question open ("answer every question, or decline"). Full access answers only a request offering just allow and reject options, and no reply invents an option id agy did not offer (deny without one cancels).
- Vitest: agy fields fold Other into the question, all required; `content` counts what is left, sends Other alone instead of the choice; the form renders the count, the box and a disabled Submit. Go: a partial accept is refused and the request still waits, a full one goes through (`TestAgyQuestionsArriveAsElicitation`); in Full access a question and a request with another option kind wait (`TestAgyFullAccessAllowsToolsNotQuestions`); `TestAgyPermissionReplyUsesOfferedOptions`.
- Isolated instance (own data folder, port and HOME), a fake agy in Full access that asks two questions and echoes the reply, in a headless browser: Submit disabled with "2 answers left"; no separate "Other" field; picking option 1 then typing in its box unpicked it; Enter there sent nothing; after answering the second question Submit enabled and the agent received `{"q1_other": "My own title", "q2": "2"}`. The reply API with only `q1` answered was refused and nothing reached agy. No API request failed. Everything was removed.
- Review found architecture.md still saying Full access allows every request, the Plan with Auto rule now also limited to plain requests without saying so, the usage text wrong for multiple-choice questions, and an `_other` beside a non-choice field hidden. The docs and comment now say what the code does, and only a choice's Other folds into it. The card's Yes still shows for a request with no allow option and then reports that it can't allow it (ACP defines only allow and reject kinds, so this is a guard).

## Previews of Claude's question options (after v0.7.87)

- Reported: a question whose options held Linear comment drafts in their previews ("聚焦选项可看全文") showed only labels and descriptions; the drafts were visible only in the native request. `parseRequest` and `claudeQuestions` kept just `label` and `description`.
- Now options keep `preview` (blank counts as none); the approval card and the conversation's question card show it in one pane (`QuestionChoices` in `OptionPreview.tsx`): the option pointed at, else focused, else picked, else the first with a preview. Pointer and focus are followed over the options and the pane together, so moving into the pane to read and scroll keeps what it shows, and an option without a preview leaves it as it is. Markdown, at most `min(360px, 40vh)` tall with its own scroll; beside the options when the options area is at least 720 px wide (container query), below them otherwise. Options with a preview carry an eye mark. The picked single option's preview goes back in the annotations beside the note (`claudeAnswers`); the question inputs' styles no longer reach inputs inside a preview.
- Vitest (`preview.test.tsx`): previews kept by both parsers; which option shows; the card and the conversation card render the first preview and two marks; annotations carry `preview` and `notes`.
- Isolated instance (own data folder and port, this computer's Claude sign-in), a Claude Haiku session asked AskUserQuestion with a short preview, a long one ending in a fenced box mockup, and an option without one; in a headless browser: Short shown first, beside the options at 1500 px; hovering Long switched it; moving into the pane and scrolling kept Long and scrolled it 600 px; leaving the options and pane went back to Short; pointing at Wait after Long kept Long; Tab from a focused Long into the pane (its copy button) kept Long; with Long focused, pointing at Short showed Short and moving away showed Long again; at 900 px the pane sat below the options, and moving from Long down through Wait into it and scrolling kept Long. After Submit with Long picked, Claude's tool result carried `selected preview:` with the draft. No API request failed. The session, its transcript and the instance were removed.
- Review found that, in the first version, leaving the option list (to scroll the pane) switched the preview away, pointer and focus overwrote each other, the pane was announced on every hover (`aria-live`), its height outgrew the approvals area on short windows, the question inputs' styles reached inputs inside a preview, and a blank preview counted on the card. All fixed as described above.

## Jump to what a session waits for (after v0.7.88)

- Reported: in a Codex session marked "Has a question for you", the async question was asked hours earlier in the same running turn and sat thousands of rows up, with no way to find it but scrolling.
- Now the timeline finds the card the session waits for (`attentionSource` in `locate.ts`): for a question, the latest open Codex async question, else the latest one a finished turn left unanswered with no message from the user after it; for a plan, the plan prompt. The page leaves it out while cards under the timeline are pending (they are always in sight). While the card is out of view, a button at the top of the timeline names it; it scrolls there (stopping the follow of new output), flashes the card and focuses it: its first control, or the card itself when it takes its own keys (the plan prompt). With the question not in the loaded pages, it loads earlier ones until it shows; it says so when history ends or 20 pages came without it, and stops at a page that fails. Focus moves at the end of such a search only if it is still in the timeline or nowhere.
- Vitest (`locate.test.tsx`): open before unanswered, a question with a later user message skipped, plan and approval, a nested block's row, the button for a question in unloaded history and none without attention or more history.
- Isolated instance (own data folder and port, this computer's Codex sign-in), a real Codex session asked to call `request_user_input_async` and then run shell commands, in a headless browser at 1100×520 with the outputs panel open. With the view at the bottom after the turn ended, the button took it to the question card (flashed, focus on Answer) and hid while the card was in view; scrolling down brought it back. Answering through the card cleared it. In a second turn still running, with the new question out of view, it took the view to the open card with focus on its first option. With history split by the browser so the question sat in an earlier page, it loaded that page and landed on the card; with the question in no page it said "Not found in this session's history"; with the earlier page failing it made one request, the error showed and the button stayed usable. Sessions, thread files and instances were removed. Not checked: the phone layout, the 20-page cap.
- Review found the "not found" state outliving a question that showed up later, the button overlapping "Loading earlier messages…" during its own search, a failing page retried 20 times, the last allowed page loaded but never looked at, focus taken from wherever the user had moved during a search, Space on the plan prompt pressing its first option rather than the chosen one, and the visibility check off by the timeline's top padding. All fixed as described above.

## Served under a path prefix (after v0.7.89)

- Asked for: mount a workbench under a path (`https://example.com/aw1/`) so a reverse proxy can put several of them, or other services, on one host name, with the Cloudflare Tunnel to the root still working.
- Now the prefix is a setting of the data folder (`base_path`; Settings → Access → Path prefix, or `serve`/`start`/`install --base-path` while it is stopped) that applies at once. Requests under it are served with it taken off; at the root a page address answers 302 to the prefix while `/api/`, `/__files/` and `/assets/` still answer; after a change the previous prefix stays an alias until a restart. The server names the page's files under the prefix and puts it in a meta tag; every address the page builds goes through `lib/base.ts`, including the root-relative ones the server gives (uploads, file grants). The sign-in cookie's path is the prefix (carried over on a change), the password realm names the instance and prefix, and browser storage keys are prefixed (unchanged at the root).
- Go (`basepath_test.go`): prefix cleaning and refusals; page, files and API under the prefix; root page addresses (and a tunnel-like request) moved with their query and encoding, API and assets at the root not moved, a POST to a page address refused; the page's files and meta named under the prefix, and `web/index.html` holding what is filled in; the root as default; the cookie path and realm; a change from Settings with the old prefix as an alias, back to the root, and the sign-in carried to the new prefix. Vitest (`base.test.ts`): addresses at the root and under a prefix, routes, storage keys, the terminal socket, file-preview frames and the address after a change.
- Isolated setup (own data folders under `~/agent-tmp`, ports 18991/18992, the installed service and the real tunnel untouched): two workbenches as `/aw1/` and `/aw2/` behind a small proxy that forwards paths unchanged (no nginx or Caddy on this computer), in one headless Chromium profile. For each: signed in with its pairing code, a Claude Haiku session's reply shown live, an image attached and sent (its address under the prefix, loaded), reload on `/awN/session/<id>`, a file preview at `/awN/__files/…`, a terminal echoing through its WebSocket, storage keys only under prefixes. Two cookies with paths `/aw1/` and `/aw2/`; clearing one left the other signed in. Changing `/aw1/` to `/tools/aw3/` in Settings moved the page and kept it signed in; a tab left on `/aw1/` still reached the API and, reloaded, moved to `/tools/aw3/` signed in; `http://agent.localhost:18991/` moved to `/tools/aw3/`; clearing the prefix there brought the page back to the root. `start --base-path` on the running one was refused. The only failed requests were the deliberate signed-out ones. Everything was removed. Not checked: a real Cloudflare Tunnel, nginx and Caddy themselves (their examples in install.md are untested), password mode in a browser, Safari.
- The first browser run found the composer's attachment thumbnails still asking for `/api/uploads/…` at the root; they now go through the prefix too.
- Review found that `--base-path` on a running workbench opened its data (resetting what it tracks) and claimed a prefix it would not use; that pages open under a previous non-root prefix broke after a change (their API calls got the page back); that a `<base>` tag would move `#name` links and SVG `url(#id)` references; that the cloudflared and Caddy examples missed `/aw1` without its slash; a redirect losing encoded slashes; and a prefix segment `__files` confusing file previews. All fixed as described above; the browser run was repeated on the fixed build.

## SG-00 Magi Dock VI and `magi-dock` rename (after v0.7.91)

- Asked for: rebrand Agent Workbench as SG-00 Magi Dock under SlassGear with zero-breakage compatibility (`magi-dock` binary/service/archives, `~/.local/bin/agent-workbench -> magi-dock` symlink, dual `MAGI_DOCK_BIN`/`AGENT_WORKBENCH_BIN`, legacy `agent-workbench.service` migration, smooth `~/.local/state/agent-workbench` data-dir inheritance, `http://magi.localhost:17880` with `agent.localhost` compatibility, default catalog `SlassGear/magi-dock-assistants`), pure-SVG stepped pixel cartridge marks (`LogoLockup`, `favicon.svg`, `LogoMark`), 3-beat cartridge-dock `LogoConnecting` animation with half-ejected error state, `SG-00` unit nameplate in Settings → About, and optional `SlassGear` theme.
- Go (`env -i` + isolated HOME under `~/.cache`, `go test -race ./...`): `cmd/magi-dock` (`TestDefaultDataDirSmoothInheritance`, `TestInstallBinaryCreatesCompatLink`, `TestLoginStartsOfOtherInstances`, `TestInstanceNames`, `TestUpdate*`) and `internal/workbench` (`TestInstanceNamesUnitsAndCookie`, `TestEnginesLearnWhereTheWorkbenchIs`, `TestOnlyThisComputerIsLocal`, `TestSignInBelongsToThePrefix`, `TestCatalog*`); cross-OS `go vet` passed on Linux, Windows and macOS targets.
- Web (`npm test && npm run typecheck && npm run build`): 84 test files / 592 tests passed, including `themes.test.ts` (86 contrast/token checks covering `SlassGear` light & dark), `pixel.test.tsx` (cartridge dimensions, `magi dock.` glyph layout, `LogoConnecting` normal & error states), `settings.test.tsx` (`UnitNameplate`, `magi-dock` diagnostics), and `preview.test.ts` (`magi.localhost` and legacy `agent.localhost` preview origin mode).
- Isolated browser check (headless Chrome against `./bin/magi-dock serve --listen 127.0.0.1:17899 --data-dir <scratch>`, installed service untouched): inspected screenshots for Light Default sidebar lockup, Dark SlassGear theme, Settings → About `SG-00` nameplate card, pairing screen (`32×32` cartridge + `SG-00 · SLASSGEAR`), connecting 3-beat dock screen, and connection-error half-ejected state; refined the `g` pixel glyph after inspecting the lockup screenshot.
- Two-axis review (Standards + Spec) caught: `previewMode` rejecting legacy `agent.localhost:PORT` against `p-*.magi.localhost:PORT`, `.pair-card:hover .logo .px-cursor` overriding `.logo-connecting.is-error .px-cursor`, raw hex values in `.about-nameplate-art` / `.about-unit-tag`, duplicated legacy-default & preview-host helpers, and remaining `agent-workbench` / `agent.localhost` references in `docs/usage.md`, `docs/architecture.md`, `CONTRIBUTING.md`, `README.md`, and `cmd/magi-dock/moss.go`. All fixed and re-tested.

## `MAGI_DOCK_*` session variables (after v0.7.91)

- Asked for: finish the rename in what sessions see, so scripts and assistant rules can use `magi-dock` names only, without breaking anything written before.
- Now engines get `MAGI_DOCK_BIN`, `MAGI_DOCK_DATA_DIR`, `MAGI_DOCK_SESSION` and `MAGI_DOCK_MAILBOX`, each also under its deprecated `AGENT_WORKBENCH_*` name; the command reads the new name first and falls back to the old one; the built-in assistant rules and skills write `"$MAGI_DOCK_BIN"`.
- Go: `TestEnginesLearnWhereTheWorkbenchIs` checks every variable is set once under each name with the same value, replacing older values; `TestCommandReadsLegacyEnvNames` runs `routine add` with only the legacy names set and checks it reaches the workbench with the right caller.
- `env -i` (clean `PATH` and scratch `HOME`) `go test -race ./...` passed; `go vet` for Linux, Windows and macOS passed. Run with this computer's own `HOME` and `PATH`, `TestQuestionsGoBackToTheSessionThatAsked` fails on `main` as well.

## Agent Workbench moved over, no old names kept (after v0.7.91)

- Asked for: finish the rename everywhere a user sees it, and replace the compatibility layer with a one-time move: the data folder, the program and the login start go to the new name; `agent-workbench`, `AGENT_WORKBENCH_*` and `agent.localhost` stop working. Older sections of this file keep the names they were verified with.
- Now, before anything reads or makes the default data folder, `install` stops Agent Workbench under its old name and removes its login start and moves its folder to Magi Dock's when that does not exist yet (nothing where the login start cannot be set up; both there, it is still stopped but nothing moves; refused while a process still runs from it), so its saved address comes along; `start`, `serve` and `update` refuse until then. At install, an extra instance named `agent-workbench-<port>` takes `magi-dock-<port>`; other commands still find it by the old name, and Agent Workbench's own folder keeps `agent-workbench` until installed as an extra one, under `magi-dock-<port>`. Once no Agent Workbench login start is left, install removes `agent-workbench` and `agent-workbench.previous` (Windows: its `Programs\agent-workbench` folder); packages replace and conflict with `agent-workbench`. No compatibility link is made; sessions get only `MAGI_DOCK_*` and lose inherited `AGENT_WORKBENCH_*`; only `magi.localhost` is canonical. The global rules block, the secret-check hook and the exclude block from before the rename are found by their old markers once and rewritten. Notes and labels agents and the page see say Magi Dock; the page still reads the old `[Workbench: …]` and `(Workbench: …)` in older sessions. The Go module is `github.com/SlassGear/magi-dock`.
- Go: `TestInstallMovesAgentWorkbenchData` (no login start possible, running, start before the move, the saved address kept, both there, a folder of the user's own; the old install is stopped through a replaceable function, never a real service), `TestAnInstanceNamedBeforeTheRenameTakesTheNewName`, `TestLegacyAutostartsListsAgentWorkbenchUnits`, `TestAgentWorkbenchProgramsAreRemoved`, `TestOnlyThisComputerIsLocal` (`agent.localhost` refused from the internet), `TestEnginesLearnWhereTheWorkbenchIs` (no old variables, an old link removed), `TestGlobalRulesGrowWhileTheBlockFollowsVersions`, `TestTheExcludeBlockOfAnEarlierVersionIsReplaced` and `TestCredentialsAreRefusedAtCommit` (old markers), `TestWelcomeAndSetUpMessages` (old session titles).
- `env -i` (clean `PATH`, scratch `HOME`) `go test -race ./...`; `go vet` for Linux, Windows and macOS; `npm test` (592) and `npm run typecheck`; Moss's tools with pytest (16); `goreleaser check`.


## Wiki browser (after v0.8.0)

- Asked for: browse the shared wiki in Magi Dock the way a notes app does, pages and a graph together, without asking Moss each time; only `shared/wiki`, read only, and everything loaded on demand and released on leaving, with low memory and CPU.
- Go (`wiki_test.go`): pages listed by path with their text, size and time; dot folders, dot files, other extensions and non-UTF-8 pages left out; an unchanged wiki answers 304 to its ETag and a change gives a new one; PUT, POST and DELETE answer 405; no assistants is 404 and a missing wiki an empty one; a file link out of the wiki and a folder link are left out while a link inside is followed; media serves a wiki image with its sniffed type, sandboxing CSP and `nosniff`, and refuses a link out, a folder link out, `..` and an absolute path, answers 415 for a page and 404 for a missing file; a wiki folder leading out of the repository is 403; from another device without sign-in it is 401 and shows nothing. `env -i` (clean `PATH`, scratch `HOME`) `go test -race ./...`; `go vet` for Windows and macOS.
- Vitest (`wiki/model.test.ts`, `lib/route.test.ts`): links relative to the page, `../`, percent-encoding, `#section`, absolute and `file://` paths under the wiki, paths out of it, images and code left out, `[[name]]`; titles; links both ways once; groups from `index.md` then folders; search order and its text; the quoted backlink line; the neighbourhood without the index; GitHub anchors, Chinese included; `/wiki`, `/wiki/<folders>/<page>`, `/wiki-graph/<page>` both ways, `..`, empty segments and bad encoding refused. `npm test` (603), `npm run typecheck`, Prettier on the changed files.
- Isolated instance (loopback port, own data directory, scratch `HOME`, a demo repository of assistants without a remote whose Moss has no routines, so no welcome turn and no agent ran), Playwright at 1440×900 light and dark and 390×844 at 2×: the wiki's chunk is not loaded with the page and is when Wiki is opened; groups follow `index.md`; a wiki image shows; a link with `#section` opens the page at that heading; backlinks and the neighbours graph; a link out of the wiki is named with its path; Back and Forward and a page's own address; `/` focuses the wiki's search and finds text; the graph leaves the index out, zooms, picks a page, hides a group from the legend and opens a page on double-click; Ask Moss opens Moss's new-message card with the message started, not sent, and Back returns to the wiki; on the phone the drawer opens and closes on a pick. No console errors. Screenshots inspected.
- A copy of a real wiki (35 pages) in a scratch repository: every page opened, its 7 images loaded, and the counts of pages and links matched an independent count of the same files.
- Memory and CPU, through the Chrome DevTools Protocol after a forced collection, clicks run in the page (Playwright's own element handles keep detached nodes alive and were first mistaken for a leak): over 15 rounds of opening the wiki (reader, then graph) and going back to a session, and of moving between pages and the graph inside it, DOM nodes and event listeners came back to the same counts and the heap grew as much as going to the new-session page and back did. With the graph shown and idle, the page used no CPU time over 3 seconds. The conversation, kept hidden while the wiki shows, comes back with its draft and panels; its scroll position is not kept (it came back near the end).
- The Knowledge section (2026-12-22): the wiki moved out of Assistants into a section of its own that needs Moss. Go: setting up a repository that has another assistant and no Moss makes Moss and leaves the other's file as it was. Vitest (`sidebar/knowledge.test.tsx`): the row offers Moss's set-up until Moss is there, then opens the wiki, and shows nothing before that is known. Playwright on two isolated instances, one without Moss and one with the demo repository: the row and `/wiki` offer the set-up dialog without asking for the wiki, Knowledge comes first (moved above Assistants after v0.9.0), and the wiki opens from it; no console errors. The dialog was opened, not submitted.
- Folding the page list's groups (2026-12-22): Vitest (`wiki/groups.test.tsx`): five pages first, the open page kept past them, no buttons for a short group. Playwright on the isolated instance with 20 pages added to one group in the answer, at 1440×900 and 390×844: Show more and Show less, a group closed and still closed after a reload, and the open page listed past the limit; no console errors.

## Conversations without their details (after v0.9.1)

- Asked for: in the assistants' conversations, show what goes in and what comes out, and fold the thinking and the steps into a row that shows the progress and opens to what showed before; one switch for assistants (folded at first) and one for other sessions (shown at first), on the server, in Settings only.
- Go (`keepawake_test.go`): the defaults, changing one preference leaves the others, settings saved before keep the defaults. `go test ./...`, `go vet` for Windows and macOS.
- Vitest (`transcript/details.test.tsx`): the fold rules for finished, running and interrupted turns, and what never folds; the row's text; block times, a streamed reply's included. `npm test` (624), `npm run typecheck`, Prettier on the changed files.
- Isolated instance (loopback port, own data directory, scratch `HOME`, made-up records) with a script standing in for Claude Code that streams a turn of thinking, text, eight tool calls and an approval; no real agent ran. Playwright at 1440×900: an assistant's conversation folds and a project's does not; opening a row keeps it in place; Ctrl+O; each switch changes only its own kind, holds after a reload and reaches another browser when its page is shown again; the row follows the turn, says it waits for the approval, and the reply streams under it; the view follows the bottom and stays where the reader scrolled. Loading earlier messages moved the reader by 10 to 27 pixels folded, 16 to 52 unfolded. At 390×844 dark, a look at the folded conversation only.
- Load: a turn of 401 steps is 3 rows folded and 20 to 28 opened. Going between two conversations 8 times, DOM nodes and listeners stayed level. With no turn running, nothing in the timeline changed over 4 seconds.
- Not tried: a real agent's turn, and Codex and Antigravity in the browser (the same fold code; the end Codex records for a turn is in the unit tests).

## Engines started while a message is written (after v0.10.0)

- Why, measured on a computer in daily use (its recorded events, and the CLIs asked directly without running a model): from start to ready, Claude took 0.37 s (median) and Antigravity 3.0 s, of which 2.7 s are two requests to its service on the first session request of each process; Codex waited another 1.2 to 4.8 s for its MCP servers. An Antigravity conversation read for the first time took about 3 s whatever its size, and 0.02 s once kept.
- That an unused engine leaves nothing: Antigravity's `session/list` signs in (a `session/load` after it took 0.1 s) and adds no conversation; a Codex `thread/start` without a turn, in a scratch `CODEX_HOME`, wrote no record and no row.
- Go (`warm_test.go`, with the race detector): a new session takes the engine started for it, without a second handshake; another folder, permission, agent or a routine does not; one unused, exited, or whose message could not be sent ends; a sleeping session wakes without showing it, and not into an active goal; the servers waited for are named; another device needs a sign-in. `go test ./...`, `go vet` for Windows and macOS.
- Vitest (`lib/warm.test.tsx`): once a minute per engine, never for Claude; the words while starting. `npm test`, `npm run typecheck`, Prettier on the changed files.
- Playwright on an isolated instance with scripts standing in for `agy` and `codex` that take as long as the real ones: from Enter to the reply 3.2 s without and 0.4 s with warming for Antigravity, 3.4 s and 0.1 s for Codex; the MCP servers named as they start; the loading screen over an Antigravity conversation being replayed.
- Not tried: a message to the real Codex or Antigravity through a warmed engine.

## The wiki by touch, and its columns' widths (after v0.11.0)

- Asked for: the graph could not be zoomed on a phone, which made pages hard to tap, and the wiki's side columns had fixed widths. Reproduced first at 390×844 with 35 pages: a pinch left the zoom as it was and moved the graph 160 px sideways; dots were 3 to 8 px wide and only the dot itself could be tapped; at a 1000 px window the page had 260 px.
- Vitest (`wiki/layout.test.ts`, `wiki/columns.test.ts`): the point zoomed around stays, the limits, the dot under a press before a closer centre, the reach in screen pixels, titles that do not cover one another, Chinese ones included; the widths fitted at every room from 600 to 2000 px, what is kept after a drag, a reset and a key with no room to move, and unreadable stored values. `npm test` (646), `npm run typecheck`, Prettier on the changed files. No Go code changed.
- Playwright on the isolated instance, no agent running. A 390×844 touch screen: a pinch zooms by as much as the fingers spread around their middle, lifting one finger does not jump and the other pans on, no page is picked by a pinch, a tap 17 px from a dot picks it, the graph stays in place when the page opens below, the zoom buttons are 40 px, and a finger on the small graph scrolls the page. Dots are 6 to 15 px wide when the whole graph shows. 1440, 1000 and 860 px: each handle, the arrow keys, double-click, the widths after a reload; the page has 472 px at 1000; the panel over the page closes with Escape, a click outside, Back, and a wider window; the main sidebar at its widest; the wheel, dragging a node and double-click still work. Screenshots looked at, light and dark; no page errors.
- Load: over 15 rounds of opening the wiki and its graph and going back, DOM nodes and event listeners came back to the same counts.
- Review (`/code-review high`, the diff, repeated after the fixes), fixed: a scrim left over the page after rotating with the drawer open; the panel over the page outliving Back; Escape taken from an open menu; a click on a handle, a key or a reset in a narrow window replacing the width kept; a node's highlight lost while dragged, or left on after letting go outside the graph; a small page picked instead of the large dot under the pointer, or another than the one lit where dots overlap; titles cut at the edges of a narrow screen; a double-click in the small graph opening a page nobody chose.
- Not tried: a real phone (touch was emulated in Chromium), and Safari.

## Three levels of detail (after v0.11.1)

- Asked for: folding everything but the last reply hid too much. In an assistant's Antigravity conversation one turn held three long texts, each followed by a question, and all but what came last was folded. Now three levels, with everything the agent says shown at the default one.
- Go (`keepawake_test.go`): both kinds start at `messages`; one changes without the other; an unknown level is refused and changes nothing; settings saved with the switches there were before, or with a level this version does not know, give the default. `go test ./...`, `go vet` for Windows and macOS.
- Vitest (`transcript/details.test.tsx`): the cases of `replies` as before; with `messages`, texts and work in turn, a text before each question, Antigravity's questions, the one row at work, half a reply, a decided plan, an interruption, the time of each stretch without the user's time to answer, Codex's time for the turn, history that starts inside a turn, and the same blocks in order when opened. `npm test` (675), `npm run typecheck`, Prettier on the changed files.
- Playwright on an isolated instance with made-up records and scripts standing in for the CLIs: the three levels at 1440×900, light and dark, and 390×844; each setting changes only its own kind, holds after a reload and reaches another browser; a row opens in place; Ctrl+O; a running Claude turn with an approval keeps its texts, has one row at work and stays at the bottom; an Antigravity turn of three texts and two questions shows all five. No page errors.
- Load: a turn of 400 steps is 7 rows folded and 8 opened. Going between two conversations 8 times, DOM nodes and listeners stayed level. With no turn running nothing changed over 3 seconds.
- Review (`/code-review high`, the diff), fixed: an interrupted Codex turn showing its time twice and not saying so; a list of steps with an explanation taken for a proposed plan; a running row shown as done after two notices; Antigravity's question without its text when read from its log; an opened row folding by itself when its streamed thought got its record; a row at work shown as done after an error or a message sent into the turn; a stretch given the time of the whole Codex turn, or losing its own while the next text streams and when the turn's records replace it; Claude's decided plan folded, then the user's time to decide counted as work; notices after a reply shown as work; the time of the whole turn on a later stretch after a reload, or of its tools alone on an Antigravity turn; the files a Codex turn changed folded away; a subagent's report shown, then folded while read; other rows opening when a list of steps moved into them; the wait after an interruption counted as work; a side chat asking for the same earlier page twice. Kept on purpose: the switches' old values are not carried over.
- Seen, not new: loading an earlier page can move the reading position by some 40 to 100 px, with `everything` as with `messages` (row heights are estimates until drawn).
- Not tried: a real agent's turn.

## Whole Antigravity texts while a turn runs (after v0.11.1)

- Seen: long replies ended in `<truncated N bytes>` when a conversation was opened during a turn. agy itself cuts them in `transcript.jsonl`; the records are whole in `transcript_full.jsonl` beside it.
- Go (`TestAgyLogHistoryIsNotCut`): the whole text during a turn here, with another client's turn, and when the replay fails; the short log when there is no full one; the full log written after the short one is not missed, by the history's cache or by a page following the session. `go test ./...`, `go vet` for Windows and macOS.
- Read-only counts over 161 real conversations: the same events with the same keys from both logs, and no record of the full log cut by agy. What still ends early is the workbench's own limit of 32 KB for one text.
- Not tried: a real agent's turn.

## DeepSeek Harness as an agent (after v0.12.0)

- dsh 0.3.0-rc.4 itself, in a folder of its own (`DSH_HOME`), with a script standing in for the model: a loopback server that streams text and asks for the tools it is told to. No DeepSeek account and no real model.
- Go (`dsh_test.go`): a session recorded from that dsh, made anonymous, is replayed through the adapter: text and thinking as they stream, a command allowed and one refused, a question, a plan kept and approved, a steer, a subagent, a background command and an interrupt; the rows seen live are the rows read from the record. Also a record cut in the middle of a write, resuming, versions, other record formats, side chats kept off the list, deleting only what no dsh holds, and goals. `go test ./...`, `go vet` for Windows and macOS.
- Through the page's API on an isolated instance: approvals and a standing approval, questions, plan, steer and queue, model, effort and permissions, `/goal`, `/compact`, rename, fork, side chat (steer, stop, close), images, background commands (output, stop, keeping the engine awake), sleep and wake, a session held by another dsh, delete.
- Playwright at 1200×860, light and dark, and 390×844: the conversation, each request card, the goal bar, the background tray, a new session, the side chat, Moss, Settings → Agents, Usage and About. Stand-in Claude, Codex and Antigravity still start, stream and end turns. No page errors.
- Measured: a new session in about 1.2 s, 1.3 s from a message to a sleeping session to its first text, about 207 MB for an idle engine, nothing left after sleep.
- With a real DeepSeek account and model on Linux, through the page's API: streamed text and thinking, an approval in read-only, a question, a steer, a plan approved and carried out, a side chat, sleep and wake, a turn that went on after a restart as for an update, a subagent and its transcript, a goal pursued to its end, and an image. Fixed: the balance shown as it came (`0E-16`, 16 decimals).
- Not tried: Windows and macOS with dsh itself.

## Continuing sessions after an update (after v0.12.0)

- Go (`continue_test.go`, `TestAnnounceRestart`): off, nothing is noted; on, the sessions with a turn, a request, a question while asleep or work in the background are, and idle, interrupted, ended and read-only ones are not; a second install adds to the note; an old note is dropped; each session is told once; the command's token is needed; `install` goes on when the workbench is older or not running. A session that finishes or is stopped before the restart comes is taken off the note. A restart while sessions are being told keeps the rest noted and starts no more engines. A routine's run stays open, and in its lane, over the restart and ends with the turn that goes on, or fails when its session cannot go on or the restart does not come; that turn's last words are kept for the messages the cut one handled, and for no others. The related tests with `-race`, `go test ./...`, `go vet` for Windows and macOS.
- Vitest: the switch, and what the restart's confirmation says with it on and off. `npm test` (687), Prettier.
- On an isolated instance, with scripts standing in for Claude, Codex and Antigravity, and dsh 0.3.0-rc.4 with a stand-in model: noted, stopped, started; each of the four got the message once and an idle session none, also after another restart.
- Playwright: the switch in Settings → About at desktop width, light and dark, and on a phone. No page errors.
- Review (`/code-review high`, three times), fixed: runs, agents' messages and their limits not carried over to the turn that goes on; sessions not told yet forgotten by a second restart; engines started while the workbench stops; an ended session with an open plan woken; a session told although the user wrote to it first; a reply sent twice when it came while others were being told; the message taken for one the user typed.
- Not tried: `magi-dock install` itself against a running service, and real agents' turns.

## Deleting Claude sessions (after v0.13.0)

- Go (`claude_delete_test.go`, `archive_test.go`), on made-up records in a temporary home: everything of the session goes and nothing else does (another session of the project, its memory, plans, the typed history, what a link points at); a session under two projects; ids that are no session's, subagents, a session at work, in the background too, or open elsewhere, and one a fork still needs are refused; a delete that fails leaves the transcript and can be repeated; after `/clear`, deleting the first conversation leaves the running one alone; background jobs, but not one with a worktree. A folder's sessions, hidden ones included. `go test ./...`, the related tests with `-race`, `go vet` for Windows and macOS.
- Playwright on an isolated instance with made-up sessions, checked on disk: Delete, Hide from the confirmation, and Delete all sessions of a folder; the dialogs at desktop width, light and dark, and on a phone. No page errors.
- Review (`/code-review high`, twice), fixed: after `/clear`, deleting the old conversation deleted the running one; a fork's source, background work and a copy in another folder deleted; a deleted session still known to the workbench; jobs left behind; a preview left running.
- Real sessions of the four CLIs, made for the test, deleted through the workbench: no file named after them was left in the CLIs' folders.

## Settings on a narrow composer, and DSH agent teams (after v0.13.0)

- Go (`team_test.go`): the board as dsh sends it, kept while asleep and dropped with the session, `/team` for DSH only, and dsh told only of a change. Vitest (`team.test.tsx`): the board's rows, plain todos as before, `/team` in the new session box.
- dsh 0.3.0-rc.4 with a stand-in model, on an isolated instance: a session started with a team; tasks created, claimed, completed and given to a subagent; two tasks that write the same folder; off and on again from the page.
- Playwright: the composer of a session and of a new one, four agents, at 360, 390 (light and dark), 768 and 1360 px. The settings take one line below 560 px and nothing leaves the box, also during a turn; DSH's composer at 390 px went from 185 to 100 px. At 768 and 1360 px DSH's is pixel for pixel as before.
- dsh 0.3.0-rc.4 with DeepSeek-V4.1-Flash, `/team <task>` on the page: three tasks, one waiting for the other two, two done by a subagent and one by the lead; the board followed each step and the code was right; off again from the page. The composer took one line at 390 px with the four real CLIs.

## Later features of the CLIs (after v0.13.0)

- `/diff` for Codex. Go (`git_diff_test.go`), on repositories of its own: staged, unstaged, deleted and untracked files, a name with spaces and "ü", a binary, an empty file, one without a last line end, large files, a repository inside, a file that became a link, no commit yet, no repository, an external diff program that must not run. Vitest (`changes.test.ts`). In a real Codex session: a staged, an unstaged and an untracked file on one card.
- Claude and another account. Go (`claude_start_test.go`), with a script standing in for a Claude that refuses: said once, the flag never given unasked, given for one start, asked for again after sleep; an answer that only speaks of the flag is no refusal. Not tried: a real refusal, which needs a second account; copies of a session edited to name another account, with made-up keys and a local stand-in model, were not refused by Claude Code 2.1.355.
- Claude's auto-compact window. Claude Code 2.1.355: `apply_flag_settings` answers success but changes nothing in a running engine; `--autocompact 200000` gives a window of 200K, and `auto` the model's own. On the page's API with Haiku: a session given 200K compacts at 167K. Go: given at the start, only when the CLI lists the flag and the value is a number of tokens. Vitest (`compact.test.tsx`).
- DSH's scheduled tasks. dsh 0.3.0-rc.4 with a stand-in model, on an isolated instance: a one-time task of a sleeping session woke it and ran once, while another session's engine stayed idle; pause, resume, run now and delete, each from sleep; a task that starts a new conversation, which then went on in its own engine. Go (`dsh_schedules_test.go`): a folder per session, waking (due, missed, later, paused, archived, closing), an engine that does not start, changes refused for another session's task and in a read-only session, the old table split and kept. Playwright at 360, 390, 1000 and 1200 px: the tray's rows, the question before Delete. With DeepSeek-V4.1-Flash: a repeating task the agent made ran on the second, awake and from sleep, after which the engine slept again. This showed that Run now within a minute of the last run did nothing and said nothing; the tray now gives dsh's reason (`TestDshScheduleRefusal`).
- Fork from a reply. Go (`fork_at_test.go`): Claude's reply on the newest branch, not a user's message, one on a branch given up, one before a compaction or a made-up id; the cut kept until the fork's first message; dsh's turn to its event; Antigravity's message ids. Vitest (`forks.test.tsx`): which replies offer it and what names them. Each CLI by its own protocol, with a few short real turns: Claude Code 2.1.355 (also that a live reply has its record's uuid), Codex 0.180.0 and Antigravity 1.6.3 forked at the first of two replies and knew only that. DSH on the page with a stand-in model: forked at the second of three replies and went on. On the page with real models of all four CLIs: each fork knew what came before the chosen reply and nothing after it. This showed that a Claude fork was an empty page until its first message; it now shows its source up to that reply (`TestPendingForkShowsItsSource`).
- Allowing what Codex's auto-review denied. Go (`codex_denials_test.go`): Codex's own names for a command, a network access and permissions; a made-up id, a second time, a read-only session and a session that went on are refused. Vitest (`attention.test.tsx`). Codex 0.180.0 itself took a rebuilt record of a command and wrote its "manually approved" note into the thread. Playwright at 390 and 1200 px with a stand-in Codex: the button goes on both pages once used, and with the next turn. Not tried: a denial by the real auto-review; in the one short turn meant to get one it approved the command.
- What a DSH turn changed. Go (`dsh_changes_test.go`): changed, new, deleted, binary and too large files as one diff, a file name that would forge a line of it, no card without files, a bridge that cannot answer is not asked, the card kept and found again for the record. dsh 0.3.0-rc.4 with a stand-in model in a git repository: one turn with all of these gave one card, the next, which changed nothing, none, and the card is there after a reload. Playwright at 390 and 1300 px, and `/diff` in a Codex session of the same repository. The real team's turn gave one card with the subagent's changes too.
- After a review of all of these: a steer in DSH's record no longer offers a fork in the middle of its turn; an action of a kind the page does not know is shown whole before it can be allowed; Stop reaches a conversation that a scheduled task started (tried with dsh, a long reply), and a finished one is not taken for running at the task's next run; an engine that could not open its session is started again for the next task; the folder of a session's tasks is remembered while another home is in use; denials keep a sleeping session in memory; a Claude fork looks for its reply again before its first start; `/diff` reads names and diffs with one git command.

## Later, in Other (after v0.15.4)

- Go (`sidebar_test.go`, `archive_test.go`): preferences saved before it existed; Later, Pinned and Hidden exclude each other; more than 200 sessions kept; a deleted session, and one hidden with its folder, leaves it; a fork moved there before its first message stays there under its new id, as pinned, hidden and renamed ones now do; a session whose engine failed is still listed as failed when the page reads the list again. Vitest (`tree.test.ts`): the same rules on the page, the order, no second listing in Chats, Automated runs or Temporary, search, archived sessions, and which states bring one to Active.
- Playwright on an isolated instance with made-up sessions: moved there from Pinned and from Chats, kept after a reload, followed by a second page, searched, pinned again, removed; with a stand-in Claude, a session of Later was under Active while its turn ran and not once idle. Light and dark at 1440 px, and the menu by touch at 390 px. No page errors.

## The sidebar's order, and folding Pinned and the assistants (after v0.15.4)

- Vitest (`waitingFor.test.ts`, `tree.test.ts`, `limit.test.tsx`): Moss, pins, then activity; what needs the user and what is at work first in projects, Other, Later, Pinned and at an assistant; five rows at first, with the open one and those that need the user kept; assistants turned off last; everything listed while searching. Go (`sidebar_test.go`, `assistant_test.go`): assistants pinned and unpinned; without pins the server lists them by folder.
- Playwright on an isolated instance with made-up assistants and sessions: pin and unpin an assistant, kept after a reload; Show more and Show less for the assistants and for Pinned; a drag moves nothing; a session at work moves up in its project. Light and dark at 1440 px, and by touch at 390 px. No page errors.

## 36 assistant icons (after v0.15.4)

- Vitest (`AssistantIcon.test.tsx`): the 24 new drawings at both sizes, in the palette and inside the 14×14 middle at 16. Go (`assistant_icon_test.go`): the names the server accepts are the page's drawings, and the template and the create-assistant skill name them all.
- By eye: every drawing at 16 and 32 pixels, enlarged and at its own size, on light and dark. Playwright on an isolated instance: the choice in an assistant's settings at 1440 px, light and dark, and at 390 px; one chosen, saved and shown in the sidebar after a reload. No page errors.

## An assistant's sessions at work stay listed (after v0.16.0)

- Vitest (`limit.test.tsx`): of an assistant's eleven sessions, those past the fifth that run, have background work, failed, need the user or have a subsession at work stay listed; an idle one waits behind Show more. Show more adds as many rows as it says, also when those kept lead the list.
- Playwright on an isolated instance with a stand-in Claude and an assistant of thirty sessions: seven of them at work, none among the newest five, were all listed while folded and not under Active; Show 15 more added fifteen; opening a row's menu changed no other row; five again once they were done. Light and dark at 1440 px, and at 390 px. No page errors.

## GPT-6.3 Astra check after compaction (after v0.16.1)

- Go (`model_check_test.go`, with `-race`): one check per compaction, on Sol at low effort and then on Astra at the session's own; a message sent meanwhile is queued and goes to Astra; nothing with the switch off or another model chosen; it waits for an active goal and a question. The model comes back when the Sol turn is refused, fails, is stopped, or the switch is turned off, and after a restart in between. Both marks, and a reroute with the switch off as before. Vitest: the switch and the marks' wording.
- Real Codex CLI 0.180.0 on an isolated instance (own port, data directory and home), one short session at medium effort: after `/compact`, Codex's record shows a turn on `gpt-6.2-sol` at low and one on `gpt-6.3-astra` at medium, each after its `The current model is …` line, and no more turns.
- Playwright on an isolated instance, with made-up marks: the marks and the switch in Settings → Experimental, light and dark at 1440 px, and at 390 px. No page errors.
- Not seen for real: `model/rerouted` from the server, a check in a long conversation, and any effect on the quality of answers.

## The sidebar stays as you left it, and Pinned by activity (after v0.17.0)

- Vitest (`folding.test.tsx`, `tree.test.ts`): what is unfolded is kept for each list on its own, dropped at its default, bounded at 200 entries, read from another tab, and ignored when damaged or without storage; Pinned by urgency, then activity, while Later keeps its order.
- Playwright on an isolated instance with made-up sessions and assistants: a folder, its related sessions, a session's subsessions, an assistant, Pinned, the assistants and Other, all taken past five with Show more, were the same after a reload, after folding the folder, and after a search with clicks on what it had opened; Show less was kept; opening a subsession kept nothing; a pinned session with new activity moved to the top. Light and dark at 1440 px, and at 390 px. No page errors.
